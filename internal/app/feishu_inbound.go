package app

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"lever/internal/model"
	"lever/internal/plugin"
	larkbot "lever/internal/plugin/builtin/lark-bot"
	"lever/internal/store"
)

type feishuTurn struct {
	botID        string
	agentID      string
	chatTitle    string
	sessionTitle string
	scopeKey     string
	routeKey     string
	fallbackChat string
	preferMain   bool
	prompt       string
	context      string
	origin       *model.ChannelOrigin
	meta         feishuDeliveryMeta
}

type feishuDestination struct {
	chat         model.Chat
	operation    string
	sessionID    string
	chatTitle    string
	sessionTitle string
}

func feishuChatScopeKey(botID string, s model.FeishuBotSettings, remoteChatID string) string {
	if s.Advanced.SessionMapping == "per_feishu_chat" && remoteChatID != "" {
		return "chat:" + remoteChatID
	}
	return "bot:" + botID
}

func upsertFeishuRoute(ctx context.Context, tx *sql.Tx, botID, routeKind, routeKey, chatID, sessionID, updatedAt string) error {
	if botID == "" || routeKey == "" || chatID == "" {
		return nil
	}
	if updatedAt == "" {
		updatedAt = now()
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO channel_routes(channel,bot_id,route_kind,route_key,chat_id,session_id,updated_at)
VALUES(?,?,?,?,?,?,?)
ON CONFLICT(channel,bot_id,route_kind,route_key) DO UPDATE SET
  chat_id=excluded.chat_id,
  session_id=excluded.session_id,
  updated_at=excluded.updated_at`,
		larkbot.ChannelID, botID, routeKind, routeKey, chatID, sessionID, updatedAt)
	return err
}

func hasFeishuSessionRoute(ctx context.Context, q store.Queryer, botID, routeKey string) bool {
	if botID == "" || routeKey == "" {
		return false
	}
	var exists bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(
SELECT 1 FROM channel_routes r JOIN sessions s ON s.id=r.session_id
WHERE r.channel=? AND r.bot_id=? AND r.route_kind='session' AND r.route_key=?)`,
		larkbot.ChannelID, botID, routeKey).Scan(&exists)
	return err == nil && exists
}

func lookupFeishuChatRoute(ctx context.Context, q store.Queryer, botID, scopeKey, agentID string) string {
	if botID == "" || scopeKey == "" {
		return ""
	}
	var chatID string
	err := q.QueryRowContext(ctx, `SELECT r.chat_id FROM channel_routes r JOIN chats c ON c.id=r.chat_id
WHERE r.channel=? AND r.bot_id=? AND r.route_kind='chat' AND r.route_key=? AND (?='' OR c.agent_id=?)`,
		larkbot.ChannelID, botID, scopeKey, agentID, agentID).Scan(&chatID)
	if err != nil {
		return ""
	}
	return chatID
}

func lookupFeishuPrimaryChatID(ctx context.Context, q store.Queryer, botID string) string {
	var chatID string
	_ = q.QueryRowContext(ctx, `SELECT r.chat_id FROM channel_routes r JOIN chats c ON c.id=r.chat_id
WHERE r.channel=? AND r.bot_id=? AND r.route_kind='chat'
ORDER BY CASE WHEN r.route_key=? THEN 0 ELSE 1 END, r.route_key LIMIT 1`,
		larkbot.ChannelID, botID, "bot:"+botID).Scan(&chatID)
	return chatID
}

func lookupFeishuLastMessageAt(ctx context.Context, q store.Queryer, botID string) string {
	var at string
	_ = q.QueryRowContext(ctx, `SELECT COALESCE(MAX(updated_at),'') FROM channel_routes
WHERE channel=? AND bot_id=? AND route_kind='session'`, larkbot.ChannelID, botID).Scan(&at)
	return at
}

// resolve runs atomically inside sendLocked's write transaction so concurrent
// inbound bursts in the same Feishu chat/thread never race into duplicate Topics.
func (turn *feishuTurn) resolve(ctx context.Context, tx *sql.Tx) (feishuDestination, error) {
	var chat model.Chat
	if turn.scopeKey != "" {
		c, err := store.Get[model.Chat](ctx, tx, `SELECT c.data FROM channel_routes r
JOIN chats c ON c.id=r.chat_id
WHERE r.channel=? AND r.bot_id=? AND r.route_kind='chat' AND r.route_key=?`,
			larkbot.ChannelID, turn.botID, turn.scopeKey)
		if err == nil && c.AgentID == turn.agentID {
			chat = c
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return feishuDestination{}, err
		}
	}
	if chat.ID == "" && turn.fallbackChat != "" {
		c, err := store.Get[model.Chat](ctx, tx, "SELECT data FROM chats WHERE id=?", turn.fallbackChat)
		if err == nil && c.AgentID == turn.agentID {
			chat = c
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return feishuDestination{}, err
		}
	}

	if chat.ID != "" && turn.routeKey != "" {
		var sessionID, sessionKind string
		err := tx.QueryRowContext(ctx, `SELECT s.id, s.kind FROM channel_routes r
JOIN sessions s ON s.id=r.session_id
WHERE r.channel=? AND r.bot_id=? AND r.route_kind='session' AND r.route_key=? AND s.chat_id=?`,
			larkbot.ChannelID, turn.botID, turn.routeKey, chat.ID).Scan(&sessionID, &sessionKind)
		if err == nil {
			if sessionKind == "main" {
				return feishuDestination{chat: chat, operation: "main", chatTitle: turn.chatTitle}, nil
			}
			return feishuDestination{chat: chat, operation: "reply", sessionID: sessionID, chatTitle: turn.chatTitle}, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return feishuDestination{}, err
		}
	}

	if turn.preferMain {
		hasMain := false
		if chat.ID != "" {
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sessions WHERE chat_id=? AND kind='main')", chat.ID).Scan(&hasMain); err != nil {
				return feishuDestination{}, err
			}
		}
		if !hasMain {
			return feishuDestination{chat: chat, operation: "main", chatTitle: turn.chatTitle}, nil
		}
	}
	return feishuDestination{
		chat:         chat,
		operation:    "topic",
		chatTitle:    turn.chatTitle,
		sessionTitle: turn.sessionTitle,
	}, nil
}

func (turn *feishuTurn) record(ctx context.Context, tx *sql.Tx, run model.Run) error {
	if turn.scopeKey != "" && run.ChatID != "" {
		if err := upsertFeishuRoute(ctx, tx, turn.botID, "chat", turn.scopeKey, run.ChatID, "", run.CreatedAt); err != nil {
			return err
		}
	}
	if turn.routeKey != "" && run.ChatID != "" && run.SessionID != "" {
		if err := upsertFeishuRoute(ctx, tx, turn.botID, "session", turn.routeKey, run.ChatID, run.SessionID, run.CreatedAt); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO feishu_delivery_meta(run_id,data) VALUES(?,?) ON CONFLICT(run_id) DO UPDATE SET data=excluded.data", run.ID, store.JSON(turn.meta))
	return err
}

func (a *App) receiveChannelMessage(ctx context.Context, r *channelRuntime, m plugin.ChannelMessage) error {
	a.mu.Lock()
	f := &a.feishu
	if a.closed || f.runtimes[r.botID] != r || ctx.Err() != nil {
		a.mu.Unlock()
		return ctx.Err()
	}
	idx, existing := a.findFeishuBotLocked(r.botID)
	if idx < 0 {
		a.mu.Unlock()
		return nil
	}
	cfg := *existing
	b := cfg.Binding
	s := cfg.Settings
	normalizeFeishuSettings(&s)

	// 1. Handle /pair command strictly on p2p + user messages when not yet paired.
	if b.ID == "" && strings.HasPrefix(m.Text, "/pair ") {
		if m.ChatType == "p2p" && m.SenderType == "user" {
			if f.pairs == nil {
				f.pairs = make(map[string]channelPair)
			}
			p := f.pairs[cfg.ID]
			if code, ok := strings.CutPrefix(m.Text, "/pair "); ok && p.code != "" && len(p.rejected) < 5 && p.candidate.UserID == "" && time.Now().Before(p.expires) {
				if subtle.ConstantTimeCompare([]byte(p.code), []byte(strings.TrimSpace(code))) == 1 {
					p.candidate = m
				} else {
					p.rejected[m.ID] = true
				}
				f.pairs[cfg.ID] = p
			}
		}
		a.mu.Unlock()
		return nil
	}

	// 2. Bot must be enabled and not a redundant /pair command.
	if !cfg.Enabled || b.Paused || strings.HasPrefix(m.Text, "/pair ") {
		slog.Info("ignored Feishu message", "bot", cfg.ID, "chatType", m.ChatType, "reason", "paused_or_pair")
		a.mu.Unlock()
		return nil
	}

	// 3. Sender validation (blocklist & bot-to-bot trust).
	if m.SenderType != "user" {
		if !s.Advanced.TrustSameOwnerBots || !a.isSameOwnerBotLocked(cfg.ID, m.UserID) {
			a.mu.Unlock()
			return nil
		}
	}
	if slices.Contains(s.Advanced.BlockedUsers, m.UserID) {
		slog.Info("ignored Feishu message", "bot", cfg.ID, "chatType", m.ChatType, "reason", "blocked_user")
		a.mu.Unlock()
		return nil
	}

	// Remember observed users & mention display names for contact search and chips.
	if m.SenderType == "user" && m.UserID != "" {
		a.rememberFeishuUserLocked(cfg.ID, model.FeishuContact{
			OpenID: m.UserID,
			Source: "recent",
		})
		a.scheduleFeishuUserHydrationLocked(r, []string{m.UserID}, false)
	}
	for _, mention := range m.Mentions {
		if mention.OpenID != "" && mention.OpenID != cfg.BotOpenID && mention.Name != "" {
			a.rememberFeishuUserLocked(cfg.ID, model.FeishuContact{
				OpenID: mention.OpenID,
				Name:   strings.TrimSpace(mention.Name),
				Source: "recent",
			})
		}
	}

	isGroup := m.ChatType == "group"
	mentioned := isGroup && isFeishuBotMentioned(cfg, m)
	agentID := cfg.effectiveAgentID()
	hasActivePair := false
	if p, ok := f.pairs[cfg.ID]; ok && p.code != "" && time.Now().Before(p.expires) {
		hasActivePair = true
	}

	// 3b. Direct message auto-binding: when no admin/owner is bound yet under default
	// admin-only DM policy (and no explicit /pair session is active), the first human
	// DM directly binds the sender as admin & owner without manual /pair.
	justAutoBound := false
	if !isGroup && m.SenderType == "user" && !hasActivePair && cfg.Binding.ID == "" && len(s.Admins) == 0 && s.DMAccess == "admin" {
		updated := cfg
		updated.Settings.Admins = append(slices.Clone(updated.Settings.Admins), m.UserID)
		normalizeFeishuSettings(&updated.Settings)
		ownerName := a.cachedFeishuUserNameLocked(cfg.ID, m.UserID)
		if ownerName == "" {
			ownerName = "DM"
		}
		updated.Binding = channelBinding{
			ID:     ID(),
			Name:   ownerName,
			UserID: m.UserID,
			ChatID: m.ChatID,
			Tenant: m.Tenant,
			Paused: !updated.Enabled,
		}
		bots := append([]feishuBotConfig(nil), f.bots...)
		err := a.Store.Write(ctx, func(tx *sql.Tx) error {
			if agentID != "" {
				if err := bindFeishuDMTarget(ctx, tx, &updated, agentID); err != nil {
					return err
				}
			}
			bots[idx] = updated
			return saveFeishuBots(ctx, tx, bots)
		})
		if err != nil {
			slog.Warn("could not auto-bind Feishu DM admin", "bot", cfg.ID, "error", err)
			a.mu.Unlock()
			return nil
		}
		f.bots = bots
		cfg = updated
		b = updated.Binding
		s = updated.Settings
		justAutoBound = true
		a.pruneFeishuAccessRequestsLocked(cfg.ID, m.UserID)
		a.scheduleFeishuUserHydrationLocked(r, []string{m.UserID}, true)
		slog.Info("auto-bound Feishu bot admin from direct DM", "bot", cfg.ID, "user", m.UserID)
	}

	// 4. Bot must be bound to an Agent.
	if agentID == "" {
		a.mu.Unlock()
		slog.Warn("rejected Feishu message: no agent bound", "bot", cfg.ID, "chatType", m.ChatType)
		if m.SenderType == "user" && (!isGroup || mentioned) {
			if justAutoBound {
				a.replyFeishuNotice(r, m.ID, "no-agent",
					"已自动将你绑定为管理员，但此机器人尚未绑定接收消息的 Agent，请在 Lever 中选择对应 Agent 后即可开始对话。\nYou have been bound as admin automatically, but no Agent is selected yet. Choose an Agent in Lever to start chatting.")
			} else {
				a.replyFeishuNotice(r, m.ID, "no-agent",
					"此机器人尚未绑定接收消息的 Agent，请在 Lever 中选择对应 Agent 后重试。\nNo Agent is bound to this bot yet. Select a target Agent in Lever and try again.")
			}
		}
		return nil
	}

	// 5. Determine DM vs Group admission, override, trigger, and effective settings.
	var override *model.FeishuChatOverride
	if !isGroup {
		if !canAccessFeishuDM(cfg, s, m) {
			if m.SenderType == "user" {
				a.recordFeishuAccessRequestLocked(cfg.ID, m)
				a.scheduleFeishuUserHydrationLocked(r, []string{m.UserID}, false)
			}
			noAdminConfigured := cfg.Binding.ID == "" && len(s.Admins) == 0 && (s.DMAccess == "admin" || (s.DMAccess == "whitelist" && len(s.DMWhitelist) == 0))
			a.mu.Unlock()
			slog.Info("rejected Feishu DM: unauthorized sender", "bot", cfg.ID, "dmAccess", s.DMAccess, "hasAdmins", len(s.Admins) > 0, "paired", cfg.Binding.ID != "")
			if m.SenderType == "user" {
				if noAdminConfigured {
					a.replyFeishuNotice(r, m.ID, "dm-denied",
						"暂无私聊权限：白名单为空，请在 Lever 中搜索联系人授权或调整「私聊调用权限」（你的 Open ID: "+m.UserID+"）。\nNo DM access: allowlist is empty. Authorize a contact or update DM access in Lever (your Open ID: "+m.UserID+").")
				} else {
					a.replyFeishuNotice(r, m.ID, "dm-denied",
						"你暂无使用此机器人的私聊权限，已向管理员提交访问提示，请在 Lever 中一键通过授权（你的 Open ID: "+m.UserID+"）。\nYou don't have permission to DM this bot. Ask an admin to approve your request in Lever (your Open ID: "+m.UserID+").")
				}
			}
			return nil
		}
		// Automatically capture the primary admin's DM binding on their first DM
		// so "Open chat" and "Test" work without a separate /pair step.
		if m.SenderType == "user" && cfg.Binding.ID == "" && isFeishuAdmin(cfg, s, m.UserID) {
			updated := cfg
			ownerName := a.cachedFeishuUserNameLocked(cfg.ID, m.UserID)
			if ownerName == "" {
				ownerName = "DM"
			}
			updated.Binding = channelBinding{
				ID:     ID(),
				Name:   ownerName,
				UserID: m.UserID,
				ChatID: m.ChatID,
				Tenant: m.Tenant,
				Paused: !updated.Enabled,
			}
			bots := append([]feishuBotConfig(nil), f.bots...)
			err := a.Store.Write(ctx, func(tx *sql.Tx) error {
				if err := bindFeishuDMTarget(ctx, tx, &updated, agentID); err != nil {
					return err
				}
				bots[idx] = updated
				return saveFeishuBots(ctx, tx, bots)
			})
			if err == nil {
				f.bots = bots
				cfg = updated
				b = updated.Binding
				a.scheduleFeishuUserHydrationLocked(r, []string{m.UserID}, true)
			}
		}
	} else {
		if !s.GroupEnabled {
			a.mu.Unlock()
			if mentioned && m.SenderType == "user" {
				slog.Info("rejected Feishu group mention: group disabled", "bot", cfg.ID, "chat", m.ChatID)
				a.replyFeishuNotice(r, m.ID, "group-disabled",
					"此机器人暂未开启群聊功能，请在 Lever 中开启「允许在群聊中使用」。\nGroup chat is disabled for this bot. Enable \"Allow in group chats\" in Lever.")
			}
			return nil
		}
		override = findFeishuChatOverride(s, m.ChatID)
		if s.GroupAccess == "whitelist" && override == nil {
			a.mu.Unlock()
			if mentioned && m.SenderType == "user" {
				slog.Info("rejected Feishu group mention: chat not in allowlist", "bot", cfg.ID, "chat", m.ChatID)
				a.replyFeishuNotice(r, m.ID, "group-denied",
					"此群尚未加入机器人的允许列表，请在 Lever 中添加该群规则或开启「允许任意群聊」（群 ID: "+m.ChatID+"）。\nThis group is not in the bot's allowlist. Add a group rule or allow any group in Lever (Chat ID: "+m.ChatID+").")
			}
			return nil
		}
		mentionMode := s.GroupMention
		if override != nil && override.GroupMention != "" {
			mentionMode = override.GroupMention
		}
		if !a.matchesGroupMention(ctx, cfg, mentionMode, m) {
			a.mu.Unlock()
			return nil
		}
	}

	// 6. Clean text (strip @mention placeholders in group chats).
	cleanText := strings.TrimSpace(m.Text)
	if isGroup {
		cleanText = stripFeishuMentions(cleanText, m.Mentions)
	}
	if cleanText == "" {
		a.mu.Unlock()
		return nil
	}

	// 7. Admin /reset command clears the active session route in SQLite.
	if cleanText == "/reset" && isFeishuAdmin(cfg, s, m.UserID) {
		resetKeys := []string{threadMapKey(m)}
		if !isGroup {
			resetKeys = append(resetKeys, m.ChatID+":dm")
		} else {
			resetKeys = append(resetKeys, m.ChatID+":main")
		}
		err := a.Store.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `DELETE FROM channel_routes
WHERE channel=? AND bot_id=? AND route_kind='session' AND route_key IN (?,?)`,
				larkbot.ChannelID, cfg.ID, resetKeys[0], resetKeys[1])
			return err
		})
		a.mu.Unlock()
		if err != nil {
			slog.Warn("could not persist Feishu /reset state", "bot", cfg.ID, "error", err)
			return err
		}
		a.replyFeishuNotice(r, m.ID, "reset", "已重置当前会话上下文。")
		return nil
	}

	// 8. Fetch group history outside lock if this looks like a fresh group route.
	initialSpec := resolveFeishuRouteSpec(cfg, s, override, m, isGroup)
	historyLimit := 0
	if isGroup && s.Advanced.HistoryLimit > 0 && !hasFeishuSessionRoute(ctx, a.Store.ReadDB(), cfg.ID, initialSpec.routeKey) {
		historyLimit = s.Advanced.HistoryLimit
	}

	var historyContext string
	if historyLimit > 0 && r.bot != nil {
		botClient := r.bot
		a.mu.Unlock()
		hctx, hcancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		hist, err := botClient.FetchHistory(hctx, m.ChatID, historyLimit)
		hcancel()
		if err == nil {
			historyContext = hist
		}
		a.mu.Lock()
		if a.closed || a.feishu.runtimes[r.botID] != r || ctx.Err() != nil {
			a.mu.Unlock()
			return ctx.Err()
		}
		idx, existing = a.findFeishuBotLocked(r.botID)
		if idx < 0 {
			a.mu.Unlock()
			return nil
		}
		cfg = *existing
		s = cfg.Settings
		normalizeFeishuSettings(&s)
		if !cfg.Enabled || cfg.Binding.Paused {
			a.mu.Unlock()
			return nil
		}
		agentID = cfg.effectiveAgentID()
		if agentID == "" {
			a.mu.Unlock()
			return nil
		}
		override = nil
		if isGroup {
			override = findFeishuChatOverride(s, m.ChatID)
			if !s.GroupEnabled || (s.GroupAccess == "whitelist" && override == nil) {
				a.mu.Unlock()
				return nil
			}
		}
	}
	defer a.mu.Unlock()

	// 9. Recompute effective settings, prompt, reply style/target, and route spec from current cfg.
	var sel *model.Selection
	if s.Selection != nil {
		cp := *s.Selection
		sel = &cp
	}
	if override != nil && override.Selection != nil {
		cp := *override.Selection
		sel = &cp
	}

	replyStyle := s.ReplyStyle
	if override != nil && override.ReplyStyle != "" {
		replyStyle = override.ReplyStyle
	}
	replyTarget := "quote"
	if !isGroup {
		if s.DMMode == "topic" {
			replyTarget = "topic"
		}
	} else {
		replyTarget = s.GroupReplyTarget
		if override != nil && override.GroupReplyTarget != "" {
			replyTarget = override.GroupReplyTarget
		}
	}

	prompt := composeFeishuPrompt(s, override)
	spec := resolveFeishuRouteSpec(cfg, s, override, m, isGroup)
	reactionEmoji := s.Reaction
	reactionDone := s.ReactionDone
	senderTag := isGroup && s.Advanced.SenderTag
	chatLabel := m.ChatID
	if override != nil && override.ChatName != "" {
		chatLabel = override.ChatName
	}

	var contextParts []string
	if senderTag {
		if name := a.cachedFeishuUserNameLocked(cfg.ID, m.UserID); name != "" {
			contextParts = append(contextParts, "[发言人: "+name+" ("+m.UserID+")]")
		} else {
			contextParts = append(contextParts, "[发言人 OpenID: "+m.UserID+"]")
		}
	}
	if historyContext != "" {
		contextParts = append(contextParts, historyContext)
	}

	turn := feishuTurn{
		botID:        cfg.ID,
		agentID:      agentID,
		chatTitle:    spec.chatTitle,
		sessionTitle: spec.sessionTitle,
		scopeKey:     spec.scopeKey,
		routeKey:     spec.routeKey,
		fallbackChat: spec.fallbackChat,
		preferMain:   spec.preferMain,
		prompt:       prompt,
		context:      strings.Join(contextParts, "\n"),
		origin: &model.ChannelOrigin{
			Channel:  larkbot.ChannelID,
			ChatID:   m.ChatID,
			ChatName: chatLabel,
			Kind:     m.ChatType,
		},
		meta: feishuDeliveryMeta{
			BotID:         cfg.ID,
			RemoteChatID:  m.ChatID,
			RemoteUserID:  m.UserID,
			ChatType:      m.ChatType,
			ReplyStyle:    replyStyle,
			ReplyTarget:   replyTarget,
			ReplyMention:  s.ReplyMention,
			HideLocal:     s.Advanced.HideLocalAddresses,
			ApprovalMode:  s.Advanced.ApprovalMode,
			ReactionAck:   reactionEmoji != "",
			ReactionEmoji: reactionEmoji,
			ReactionDone:  reactionDone,
		},
	}

	origin := channelInput{cfg.ID, m.ID, cleanText}
	input := model.SendInput{
		CommandID: cfg.brand() + ":" + hash([3]string{cfg.AppID, m.Tenant, m.ID}),
		AgentID:   agentID,
		Operation: "main",
		Text:      cleanText,
		Delivery:  "queue",
		Selection: sel,
	}

	run, err := a.sendLocked(ctx, input, sendOrigin{channel: &origin, feishu: &turn})
	if err == nil {
		if reactionEmoji != "" && r.bot != nil {
			runID := run.ID
			msgID := m.ID
			emoji := reactionEmoji
			botClient := r.bot
			a.wg.Add(1)
			go func() {
				defer a.wg.Done()
				rctx, cancel := context.WithTimeout(r.ctx, 6*time.Second)
				defer cancel()
				reactionID, rerr := botClient.AddReaction(rctx, msgID, emoji)
				if rerr != nil {
					slog.Warn("add Feishu ack reaction failed", "bot", cfg.ID, "emoji", emoji, "error", rerr)
					return
				}
				if reactionID != "" {
					_ = a.Store.Write(a.ctx, func(tx *sql.Tx) error {
						_, err := tx.ExecContext(a.ctx, "UPDATE feishu_delivery_meta SET data=json_set(data,'$.reactionId',?) WHERE run_id=?", reactionID, runID)
						return err
					})
				}
			}()
		}
		return nil
	}

	var userError *Error
	if errors.As(err, &userError) {
		if errors.Is(err, errCommandConflict) {
			return nil
		}
		slog.Warn("Feishu message rejected by Lever", "bot", cfg.ID, "error", err)
		a.replyFeishuNotice(r, m.ID, hash(origin)[:16],
			"请在 Lever 检查 Agent 或恢复对话后重试。\nCheck the Agent or resume the conversation in Lever.")
		return nil
	}
	slog.Error("accept Feishu channel message", "bot", cfg.ID, "error", err)
	return err
}

func bindFeishuDMTarget(ctx context.Context, tx *sql.Tx, bot *feishuBotConfig, agentID string) error {
	scopeKey := feishuChatScopeKey(bot.ID, bot.Settings, bot.Binding.ChatID)
	if existingChat := lookupFeishuChatRoute(ctx, tx, bot.ID, scopeKey, agentID); existingChat != "" {
		bot.Binding.AgentID = agentID
		bot.Binding.LeverChatID = existingChat
		return nil
	}
	return writeFeishuBotTarget(ctx, tx, bot, agentID)
}

func findFeishuChatOverride(s model.FeishuBotSettings, chatID string) *model.FeishuChatOverride {
	for i := range s.ChatOverrides {
		o := s.ChatOverrides[i]
		if o.ChatID == chatID && o.Enabled {
			return &o
		}
	}
	return nil
}

func (a *App) replyFeishuNotice(r *channelRuntime, messageID, key, text string) {
	if r == nil || r.bot == nil || messageID == "" || text == "" {
		return
	}
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		rctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
		defer cancel()
		a.mu.Lock()
		_, cur := a.findFeishuBotLocked(r.botID)
		current := a.feishu.runtimes[r.botID] == r && cur != nil
		a.mu.Unlock()
		if !current {
			return
		}
		if err := r.bot.Reply(rctx, messageID, hash(messageID+"-"+key)[:40], text); err != nil {
			slog.Warn("send Feishu notice reply failed", "bot", r.botID, "kind", key, "error", err)
		}
	}()
}

func isFeishuBotMentioned(cfg feishuBotConfig, m plugin.ChannelMessage) bool {
	for _, mention := range m.Mentions {
		if cfg.BotOpenID != "" && mention.OpenID == cfg.BotOpenID {
			return true
		}
		if cfg.BotName != "" && strings.EqualFold(mention.Name, cfg.BotName) {
			return true
		}
	}
	return false
}

func (a *App) isSameOwnerBotLocked(selfBotID, senderOpenID string) bool {
	for _, b := range a.feishu.bots {
		if b.ID != selfBotID && b.BotOpenID != "" && b.BotOpenID == senderOpenID {
			return true
		}
	}
	return false
}

func isFeishuAdmin(cfg feishuBotConfig, s model.FeishuBotSettings, userID string) bool {
	if cfg.Binding.UserID != "" && cfg.Binding.UserID == userID {
		return true
	}
	return slices.Contains(s.Admins, userID)
}

func canAccessFeishuDM(cfg feishuBotConfig, s model.FeishuBotSettings, m plugin.ChannelMessage) bool {
	// Paired DM enforces exact tenant + chat match when dmAccess == "admin" and no extra admins configured.
	if cfg.Binding.ID != "" && s.DMAccess == "admin" && len(s.Admins) == 0 {
		return cfg.Binding.UserID == m.UserID && cfg.Binding.ChatID == m.ChatID && cfg.Binding.Tenant == m.Tenant
	}
	if isFeishuAdmin(cfg, s, m.UserID) {
		return true
	}
	switch s.DMAccess {
	case "all":
		return true
	case "whitelist":
		return slices.Contains(s.DMWhitelist, m.UserID)
	default:
		return false
	}
}

func (a *App) matchesGroupMention(ctx context.Context, cfg feishuBotConfig, mode string, m plugin.ChannelMessage) bool {
	botMentioned := isFeishuBotMentioned(cfg, m)
	switch mode {
	case "free":
		return true
	case "yield":
		return botMentioned || len(m.Mentions) == 0
	case "thread_free":
		if botMentioned {
			return true
		}
		return m.RootID != "" && hasFeishuSessionRoute(ctx, a.Store.ReadDB(), cfg.ID, m.ChatID+":"+m.RootID)
	default: // "at_only"
		return botMentioned
	}
}

func stripFeishuMentions(text string, mentions []plugin.ChannelMention) string {
	out := text
	for _, m := range mentions {
		if m.Key != "" {
			out = strings.ReplaceAll(out, m.Key, "")
		}
	}
	return strings.TrimSpace(out)
}

func composeFeishuPrompt(s model.FeishuBotSettings, override *model.FeishuChatOverride) string {
	var parts []string
	defaultP := strings.TrimSpace(s.DefaultPrompt)
	groupP := ""
	if override != nil {
		groupP = strings.TrimSpace(override.Prompt)
	}
	if groupP != "" && override.PromptMode == "replace" {
		parts = append(parts, groupP)
	} else {
		if defaultP != "" {
			parts = append(parts, defaultP)
		}
		if groupP != "" {
			parts = append(parts, groupP)
		}
	}
	if s.Advanced.HideLocalAddresses {
		parts = append(parts, "不要在回复中暴露本机绝对文件路径、localhost 或内网地址。")
	}
	return strings.Join(parts, "\n\n")
}

func threadMapKey(m plugin.ChannelMessage) string {
	if m.RootID != "" {
		return m.ChatID + ":" + m.RootID
	}
	return m.ChatID + ":" + m.ID
}

type feishuRouteSpec struct {
	scopeKey     string
	chatTitle    string
	routeKey     string
	sessionTitle string
	fallbackChat string
	preferMain   bool
}

func resolveFeishuRouteSpec(cfg feishuBotConfig, s model.FeishuBotSettings, override *model.FeishuChatOverride, m plugin.ChannelMessage, isGroup bool) feishuRouteSpec {
	platform := "Feishu"
	if cfg.brand() == larkbot.Lark {
		platform = "Lark"
	}
	groupLabel := m.ChatID
	if override != nil && override.ChatName != "" {
		groupLabel = override.ChatName
	}

	pairedDM := !isGroup && cfg.Binding.ID != "" && cfg.Binding.ChatID == m.ChatID
	spec := feishuRouteSpec{
		scopeKey: feishuChatScopeKey(cfg.ID, s, m.ChatID),
	}
	if pairedDM {
		spec.fallbackChat = cfg.Binding.LeverChatID
	}
	if s.Advanced.SessionMapping == "per_feishu_chat" {
		if isGroup {
			spec.chatTitle = platform + " · " + groupLabel
		} else {
			spec.chatTitle = platform + " · " + cfg.displayTitle() + " DM"
		}
	} else {
		spec.chatTitle = platform + " · " + cfg.displayTitle()
	}

	if !isGroup {
		spec.sessionTitle = cfg.displayTitle() + " DM"
		if s.DMMode == "topic" {
			spec.routeKey = threadMapKey(m)
			spec.preferMain = false
		} else {
			spec.routeKey = m.ChatID + ":dm"
			spec.preferMain = pairedDM || s.Advanced.SessionMapping != "single_chat_topics"
		}
		return spec
	}

	spec.sessionTitle = groupLabel
	replyTarget := s.GroupReplyTarget
	if override != nil && override.GroupReplyTarget != "" {
		replyTarget = override.GroupReplyTarget
	}
	useTopic := replyTarget == "topic" || s.Advanced.SessionMapping == "single_chat_topics" || m.RootID != ""
	if m.RootID != "" {
		spec.routeKey = m.ChatID + ":" + m.RootID
	} else if replyTarget == "main" || !useTopic {
		spec.routeKey = m.ChatID + ":main"
	} else {
		spec.routeKey = m.ChatID + ":" + m.ID
	}
	spec.preferMain = !useTopic
	return spec
}
