import {
  useEffect,
  useId,
  useRef,
  useState,
  type ChangeEvent,
  type KeyboardEvent,
} from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Plus, Trash2 } from "lucide-react";
import { AnimatePresence, motion } from "motion/react";
import { QRCodeSVG } from "qrcode.react";
import { useTranslation } from "react-i18next";
import { api, queryClient } from "@/api/client";
import type {
  Agent,
  PersonalChannelArchiveSettings,
  PersonalChannelArchiveStats,
  PersonalChannelChatMode,
  PersonalChannelReceipt,
  PersonalChannelRoute,
  PersonalChannelSettings,
  PersonalChannelView,
  Plugin,
  Selection,
} from "@/api/types.gen";
import { ErrorNotice, Loading } from "@/components/common";
import { Button } from "@/components/ui/button";
import { FieldError, FieldGroup } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { SearchableSelect } from "@/components/ui/searchable-select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { AgentAvatar } from "@/features/agents/AgentAvatar";
import { ModelPicker } from "@/features/chat/ModelPicker";
import { connectionName } from "@/features/runtime/connections";
import { useModels, useProviders } from "@/features/runtime/queries";
import {
  SettingsChoiceRow,
  SettingsGroup,
  SettingsRow,
} from "@/features/settings/SettingsControls";
import { useAutoSave } from "@/hooks/useAutoSave";
import { usePrefersReducedMotion } from "@/hooks/usePrefersReducedMotion";
import type { AutoSaveMode } from "@/lib/autoSave";
import {
  CUSTOM_REACTION_OPTION as customReactionOption,
  FEISHU_REACTION_ICONS as reactionIcons,
  FEISHU_REACTION_PATTERN as reactionPattern,
  feishuReactionOption as reactionOption,
} from "./feishuReactions";
import { LarkxArchiveSection } from "./LarkxArchiveSection";

const commandPattern = /^\/[\p{L}\p{N}_-]{1,48}$/u;
const chatIdPattern = /^[1-9][0-9]{0,30}$/;
const maxPersonalRoutes = 64;
const personalChatModes: readonly PersonalChannelChatMode[] = [
  "single",
  "byChat",
];

function words(value: string) {
  return value.split(/[\s,，]+/u).filter(Boolean);
}

let nextRouteDraftKey = 0;
function newRouteDraftKey() {
  nextRouteDraftKey += 1;
  return `route-${nextRouteDraftKey}`;
}

type RouteDraft = PersonalChannelRoute & { key: string; input: string };

type RouteIssue =
  | { kind: "syntax" }
  | { kind: "duplicate"; commands: string[] };

type PersonalChannelPayload = Omit<
  PersonalChannelSettings,
  "prompt" | "chatMode"
> & {
  prompt?: string;
  chatMode?: PersonalChannelChatMode;
};

type PersonalDraft = {
  settings: PersonalChannelSettings;
  routes: RouteDraft[];
  restricted: boolean;
  chats: string;
  contextLimit: string;
  customReaction: boolean;
  archiveWatched: string;
  archiveExcluded: string;
};

function defaultArchiveSettings(): PersonalChannelArchiveSettings {
  return {
    enabled: false,
    mentions: true,
    includeAll: false,
    directMessages: true,
    myReplies: true,
    watchedChats: [],
    excludedChats: [],
    retentionDays: 30,
    contextBefore: 12,
    contextAfter: 6,
  };
}

function normalizeArchivePayload(
  archive?: PersonalChannelArchiveSettings,
): PersonalChannelArchiveSettings | undefined {
  if (!archive) return undefined;
  return {
    enabled: !!archive.enabled,
    mentions: !!archive.mentions,
    includeAll: !!archive.includeAll,
    directMessages: !!archive.directMessages,
    myReplies: !!archive.myReplies,
    watchedChats: archive.watchedChats ?? [],
    excludedChats: archive.excludedChats ?? [],
    retentionDays: archive.retentionDays || 30,
    contextBefore: archive.contextBefore ?? 12,
    contextAfter: archive.contextAfter ?? 6,
  };
}

function draftFromSettings(initial: PersonalChannelSettings): PersonalDraft {
  return {
    settings: initial,
    routes: (initial.routes ?? []).map((route) => ({
      ...route,
      key: newRouteDraftKey(),
      input: route.commands.join(" "),
    })),
    restricted: !!initial.chatIds?.length,
    chats: initial.chatIds?.join(" ") ?? "",
    contextLimit: String(initial.contextLimit || 20),
    customReaction: !!initial.reaction && !reactionIcons.has(initial.reaction),
    archiveWatched: initial.archive?.watchedChats?.join(" ") ?? "",
    archiveExcluded: initial.archive?.excludedChats?.join(" ") ?? "",
  };
}

function normalizePayload(
  settings: PersonalChannelPayload,
  supportsChannelModel: boolean,
  supportsChatMode: boolean,
  supportsArchive: boolean,
): PersonalChannelPayload {
  const { prompt, chatMode, archive, ...rest } = settings;
  return {
    threadReply: !!rest.threadReply,
    signature: rest.signature ?? "",
    contextLimit: rest.contextLimit || 0,
    reaction: (rest.reaction ?? "").trim(),
    chatIds: rest.chatIds ?? [],
    routes: (rest.routes ?? []).map(
      ({ agentId, enabled, commands, selection }) => ({
        agentId,
        enabled,
        commands,
        ...(supportsChannelModel && selection ? { selection } : {}),
      }),
    ),
    ...(supportsChannelModel ? { prompt: (prompt ?? "").trim() } : {}),
    ...(supportsChatMode ? { chatMode: chatMode || "single" } : {}),
    ...(supportsArchive && archive
      ? { archive: normalizeArchivePayload(archive) }
      : {}),
  };
}

function settingsSignature(
  settings: PersonalChannelPayload,
  supportsChannelModel: boolean,
  supportsChatMode: boolean,
  supportsArchive: boolean,
) {
  return JSON.stringify(
    normalizePayload(
      settings,
      supportsChannelModel,
      supportsChatMode,
      supportsArchive,
    ),
  );
}

function validateDraft(draft: PersonalDraft) {
  const routeIssues = new Map<string, RouteIssue>();
  const seenCommands = new Map<string, { routeKey: string; command: string }>();
  const markDuplicate = (routeKey: string, command: string) => {
    const existing = routeIssues.get(routeKey);
    if (existing?.kind === "syntax") return;
    if (existing?.kind === "duplicate") {
      if (
        !existing.commands.some(
          (item) => item.toLowerCase() === command.toLowerCase(),
        )
      ) {
        existing.commands.push(command);
      }
      return;
    }
    routeIssues.set(routeKey, { kind: "duplicate", commands: [command] });
  };
  for (const route of draft.routes) {
    const commands = words(route.input);
    if (
      commands.length === 0 ||
      commands.length > 24 ||
      commands.some((cmd) => !commandPattern.test(cmd))
    ) {
      routeIssues.set(route.key, { kind: "syntax" });
      continue;
    }
    for (const cmd of commands) {
      const lower = cmd.toLowerCase();
      const existingOwner = seenCommands.get(lower);
      if (existingOwner !== undefined) {
        markDuplicate(existingOwner.routeKey, existingOwner.command);
        markDuplicate(route.key, cmd);
      } else {
        seenCommands.set(lower, { routeKey: route.key, command: cmd });
      }
    }
  }
  const reaction = draft.settings.reaction.trim();
  const emojiEmpty = draft.customReaction && !reaction;
  const emojiInvalid = draft.customReaction && !reactionPattern.test(reaction);
  const chatIds = words(draft.chats);
  const chatsEmpty = draft.restricted && chatIds.length === 0;
  const chatsInvalid =
    draft.restricted &&
    (chatIds.length === 0 ||
      chatIds.length > 256 ||
      chatIds.some((id) => !chatIdPattern.test(id)));
  const limitText = draft.contextLimit.trim();
  const limitNum = Number(limitText);
  const limitInvalid =
    !!draft.settings.contextLimit &&
    (!/^\d+$/.test(limitText) || limitNum < 1 || limitNum > 50);
  const watchedIds = words(draft.archiveWatched);
  const archiveWatchedInvalid =
    watchedIds.length > 256 || watchedIds.some((id) => !chatIdPattern.test(id));
  const excludedIds = words(draft.archiveExcluded);
  const archiveExcludedInvalid =
    excludedIds.length > 256 ||
    excludedIds.some((id) => !chatIdPattern.test(id));
  const valid =
    routeIssues.size === 0 &&
    !emojiInvalid &&
    !chatsInvalid &&
    !limitInvalid &&
    !archiveWatchedInvalid &&
    !archiveExcludedInvalid;
  return {
    valid,
    routeIssues,
    emojiEmpty,
    emojiInvalid,
    chatsEmpty,
    chatsInvalid,
    limitInvalid,
    archiveWatchedInvalid,
    archiveExcludedInvalid,
  };
}

function buildPayload(
  draft: PersonalDraft,
  supportsChannelModel: boolean,
  supportsChatMode: boolean,
  supportsArchive: boolean,
): PersonalChannelPayload {
  const { prompt, chatMode, archive, ...replySettings } = draft.settings;
  return normalizePayload(
    {
      ...replySettings,
      ...(supportsChannelModel ? { prompt } : {}),
      ...(supportsChatMode ? { chatMode } : {}),
      ...(supportsArchive
        ? {
            archive: {
              ...(archive ?? defaultArchiveSettings()),
              watchedChats: words(draft.archiveWatched),
              excludedChats: words(draft.archiveExcluded),
            },
          }
        : {}),
      chatIds: draft.restricted ? words(draft.chats) : [],
      contextLimit: draft.settings.contextLimit
        ? Number(draft.contextLimit.trim())
        : 0,
      reaction: draft.settings.reaction.trim(),
      routes: draft.routes.map(({ agentId, enabled, input, selection }) => ({
        agentId,
        enabled,
        ...(supportsChannelModel && selection ? { selection } : {}),
        commands: words(input),
      })),
    },
    supportsChannelModel,
    supportsChatMode,
    supportsArchive,
  );
}

function uniqueRouteCommand(name: string, routes: RouteDraft[]) {
  const base =
    name
      .trim()
      .replace(/[^\p{L}\p{N}_-]+/gu, "-")
      .replace(/^-+|-+$/g, "")
      .slice(0, 48) || "agent";
  const taken = new Set(
    routes.flatMap((route) =>
      words(route.input).map((cmd) => cmd.toLowerCase()),
    ),
  );
  if (!taken.has(`/${base.toLowerCase()}`)) return `/${base}`;
  for (let i = 2; i < 1000; i++) {
    const suffix = `-${i}`;
    const candidate = `/${base.slice(0, 48 - suffix.length)}${suffix}`;
    if (!taken.has(candidate.toLowerCase())) return candidate;
  }
  return `/${base}`;
}

function RouteModel({
  agent,
  choice,
  change,
}: {
  agent: Agent;
  choice?: Selection;
  change: (choice?: Selection) => void;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const providers = useProviders();
  const profile = agent.profile;
  const base: Selection = {
    provider: profile.provider,
    model: profile.model,
    effort: profile.effort ?? "",
    fast: Boolean(profile.fast),
    ...(profile.speed ? { speed: profile.speed } : {}),
  };
  const selected = choice ?? base;
  const cwd =
    profile.roots.find(({ id }) => id === profile.primaryRootId)?.path ?? "";
  const catalog = useModels(
    selected.provider,
    cwd,
    !!choice && !!selected.provider,
  );
  const runtime = providers.data?.find(({ id }) => id === selected.provider);
  const name = runtime
    ? connectionName(runtime, providers.data ?? [], t)
    : selected.provider;
  return (
    <>
      <SettingsChoiceRow
        title={t("personal.routeModel")}
        description={
          choice
            ? undefined
            : [name, profile.model || t("profile.defaultModel")]
                .filter(Boolean)
                .join(" · ")
        }
        value={choice ? "override" : "inherit"}
        onChange={(value) => change(value === "override" ? base : undefined)}
        options={[
          { value: "inherit", label: t("personal.inheritModel") },
          { value: "override", label: t("personal.overrideModel") },
        ]}
      />
      {choice && (
        <SettingsRow title={t("profile.model")} description={name}>
          <ModelPicker
            providers={providers.data}
            catalog={catalog}
            value={choice}
            cwd={cwd}
            open={open}
            onOpenChange={setOpen}
            onChange={change}
            selectionForProvider={(provider, previous) =>
              previous ?? {
                provider,
                model: provider === base.provider ? base.model : "",
                effort: "",
                fast: false,
              }
            }
          />
        </SettingsRow>
      )}
    </>
  );
}

export function PersonalChannel({
  plugin,
  agents,
  onOpenChat,
  onOpenReceipt,
}: {
  plugin: Plugin;
  agents: Agent[];
  onOpenChat: (chat: string, agent: string, title: string) => void;
  onOpenReceipt?: (receipt: PersonalChannelReceipt, title: string) => void;
}) {
  const { t } = useTranslation();
  const path = `/plugins/${plugin.id}/channel`;
  const providers = useProviders();
  const query = useQuery({
    queryKey: ["channel", plugin.id],
    queryFn: ({ signal }) =>
      api<PersonalChannelView>(path, undefined, "GET", signal),
    refetchInterval: plugin.enabled ? 1500 : false,
  });
  const [region, setRegion] = useState("feishu");
  const action = useMutation({
    mutationFn: (name: string) => api(path + "/" + name, { region }),
    onSuccess: () => query.refetch(),
  });
  const view = query.data;
  if (!view)
    return query.error ? <ErrorNotice error={query.error} /> : <Loading />;
  const builtinLarkx = plugin.builtin && plugin.manifest.id === "lever.larkx";
  const unsupported = builtinLarkx && view.state === "unsupported";
  const busy = action.isPending || !plugin.enabled || unsupported;
  const connecting = view.state === "preparing" || view.state === "connecting";
  const pairing = !view.account && (view.state === "pairing" || connecting);
  const last = view.last;
  const lastReaction = last?.reaction && reactionOption(last.reaction, t);
  const lastRuntime = providers.data?.find(
    ({ id }) => id === last?.selection?.provider,
  );
  return (
    <div className="flex min-w-0 flex-col gap-6">
      <SettingsGroup title={t("personal.account")}>
        <SettingsRow
          title={
            view.account
              ? `${view.region === "lark" ? "Lark" : t("channels.platformFeishu")} · ${view.account}`
              : t("personal.ownerOnly")
          }
          description={t(
            builtinLarkx ? "personal.larkxConsent" : "personal.consent",
          )}
        >
          <span role="status" className="text-control text-muted-foreground">
            {t(`personal.state.${plugin.enabled ? view.state : "disabled"}`)}
          </span>
        </SettingsRow>
        {!view.account && !pairing && !unsupported && (
          <SettingsChoiceRow
            title={t("channels.platform")}
            value={region}
            onChange={setRegion}
            options={[
              { value: "feishu", label: t("channels.platformFeishu") },
              { value: "lark", label: "Lark" },
            ]}
          />
        )}
        <div className="flex flex-wrap items-center gap-2 p-3">
          {view.qr && plugin.enabled && (
            <QRCodeSVG
              value={view.qr}
              size={176}
              marginSize={4}
              title={t("personal.scan")}
            />
          )}
          {!view.account ? (
            <Button
              variant="outline"
              disabled={busy}
              onClick={() => action.mutate(pairing ? "logout" : "login")}
            >
              {t(pairing ? "common.cancel" : "personal.scan")}
            </Button>
          ) : (
            <>
              <Button
                variant="outline"
                disabled={busy}
                onClick={() =>
                  action.mutate(
                    view.state === "online" || connecting ? "pause" : "connect",
                  )
                }
              >
                {t(
                  view.state === "online" || connecting
                    ? "channels.pause"
                    : "channels.reconnect",
                )}
              </Button>
              <Button
                variant="ghost"
                disabled={action.isPending}
                onClick={() => action.mutate("logout")}
              >
                {t("personal.logout")}
              </Button>
            </>
          )}
          {action.error && <ErrorNotice error={action.error} />}
        </div>
      </SettingsGroup>
      {last && (
        <SettingsGroup title={t("personal.last")}>
          <SettingsRow
            title={
              <>
                <code>{last.command}</code> →{" "}
                {agents.find((agent) => agent.id === last.agentId)?.name ??
                  t("channels.targetAgent")}
              </>
            }
            description={[
              last.chatName,
              last.contextReady === false && last.runStatus === "queued"
                ? t("personal.preparing")
                : last.runStatus && t(`status.${last.runStatus}`),
              lastRuntime
                ? connectionName(lastRuntime, providers.data ?? [], t)
                : last.selection?.provider,
              last.selection &&
                (last.selection.model || t("profile.defaultModel")),
            ]
              .filter(Boolean)
              .join(" · ")}
          >
            <Button
              variant="outline"
              onClick={() => {
                const title = last.chatName
                  ? `${plugin.manifest.name} · ${last.chatName}`
                  : plugin.manifest.name;
                if (onOpenReceipt) onOpenReceipt(last, title);
                else onOpenChat(last.chatId, last.agentId, title);
              }}
            >
              {t("channels.openChat")}
            </Button>
          </SettingsRow>
          <SettingsRow title={t("personal.ack")}>
            <span role="status" className="text-control">
              {lastReaction && (
                <>
                  {lastReaction.icon} {lastReaction.label} ·{" "}
                </>
              )}
              {t(`personal.receipt.${last.reactionStatus || "unrecorded"}`)}
            </span>
          </SettingsRow>
          <SettingsRow title={t("personal.delivery")}>
            <span className="text-control">
              {t(
                last.runStatus === "failed" && last.status === "sent"
                  ? "personal.failureDelivered"
                  : `channels.reply.${last.status}`,
              )}
            </span>
          </SettingsRow>
        </SettingsGroup>
      )}
      <PersonalSettings
        key={plugin.id}
        pluginId={plugin.id}
        builtinLarkx={builtinLarkx}
        initial={view.settings}
        archiveStats={view.archiveStats}
        path={path}
        agents={agents}
        refresh={() => query.refetch()}
      />
    </div>
  );
}

function PersonalSettings({
  pluginId,
  builtinLarkx,
  initial,
  archiveStats,
  path,
  agents,
  refresh,
}: {
  pluginId: string;
  builtinLarkx: boolean;
  initial: PersonalChannelSettings;
  archiveStats?: PersonalChannelArchiveStats;
  path: string;
  agents: Agent[];
  refresh: () => Promise<unknown>;
}) {
  const { t } = useTranslation();
  const key = useId();
  const routesHeadingId = useId();
  const reducedMotion = usePrefersReducedMotion();
  const pendingFocusRouteKey = useRef<string | null>(null);
  // A new desktop window can reattach to an older backend that owns active runs.
  const supportsChannelModel = typeof initial.prompt === "string";
  const supportsChatMode =
    typeof initial.chatMode === "string" && initial.chatMode !== "";
  const supportsArchive = builtinLarkx && initial.archive !== undefined;
  const [draft, setDraft] = useState<PersonalDraft>(() =>
    draftFromSettings(initial),
  );
  const [touchedEmoji, setTouchedEmoji] = useState(false);
  const [touchedChats, setTouchedChats] = useState(false);
  const initialSig = settingsSignature(
    initial,
    supportsChannelModel,
    supportsChatMode,
    supportsArchive,
  );
  const prevInitialSig = useRef(initialSig);
  const pendingOwnEchoes = useRef<string[]>([]);

  const autoSave = useAutoSave<PersonalChannelPayload, unknown>({
    initialSignature: initialSig,
    save: (payload) => api(path, payload, "PUT"),
    onSaved: (_result, sent, sentSig) => {
      if (sentSig !== prevInitialSig.current)
        pendingOwnEchoes.current.push(sentSig);
      queryClient.setQueryData<PersonalChannelView>(
        ["channel", pluginId],
        (current) =>
          current
            ? { ...current, settings: { ...current.settings, ...sent } }
            : current,
      );
      void refresh();
    },
  });

  useEffect(() => {
    if (initialSig === prevInitialSig.current) return;
    prevInitialSig.current = initialSig;
    const echoIndex = pendingOwnEchoes.current.indexOf(initialSig);
    if (echoIndex !== -1) {
      pendingOwnEchoes.current.splice(0, echoIndex + 1);
      return;
    }
    pendingOwnEchoes.current = [];
    autoSave.syncSaved(initialSig);
    if (
      !autoSave.saving &&
      !autoSave.pending &&
      !autoSave.error &&
      validateDraft(draft).valid
    ) {
      setDraft(draftFromSettings(initial));
    }
  }, [
    initial,
    initialSig,
    draft,
    autoSave.saving,
    autoSave.pending,
    autoSave.error,
    autoSave.syncSaved,
  ]);

  function updateDraft(next: PersonalDraft, mode: AutoSaveMode) {
    setDraft(next);
    const check = validateDraft(next);
    if (!check.valid) {
      autoSave.cancelPending();
      return;
    }
    const payload = buildPayload(
      next,
      supportsChannelModel,
      supportsChatMode,
      supportsArchive,
    );
    autoSave.schedule(payload, JSON.stringify(payload), mode);
  }

  const set = (change: Partial<PersonalChannelSettings>, mode: AutoSaveMode) =>
    updateDraft({ ...draft, settings: { ...draft.settings, ...change } }, mode);

  const routeChange = (
    routeKey: string,
    patch: Partial<RouteDraft>,
    mode: AutoSaveMode,
  ) =>
    updateDraft(
      {
        ...draft,
        routes: draft.routes.map((route) =>
          route.key === routeKey ? { ...route, ...patch } : route,
        ),
      },
      mode,
    );

  function focusRouteInput(routeKey: string) {
    const input = document.getElementById(
      key + routeKey,
    ) as HTMLInputElement | null;
    if (!input) return false;
    input.focus();
    input.select();
    return true;
  }

  function flushOnEnter(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key === "Enter") {
      event.preventDefault();
      autoSave.flush();
    }
  }

  const { settings, routes, restricted, chats, contextLimit, customReaction } =
    draft;
  const signatureField = {
    id: key + "sign",
    value: settings.signature,
    onChange: (event: ChangeEvent<HTMLInputElement | HTMLTextAreaElement>) =>
      set({ signature: event.target.value }, "debounced"),
    onBlur: () => autoSave.flush(),
  };
  const validation = validateDraft(draft);
  const showEmojiError =
    validation.emojiInvalid && (!validation.emojiEmpty || touchedEmoji);
  const showChatsError =
    validation.chatsInvalid && (!validation.chatsEmpty || touchedChats);

  const available = agents.filter((agent) => !agent.archived);
  const canAddRoute = available.length > 0 && routes.length < maxPersonalRoutes;
  const routeCommandsByAgent = new Map<string, string[]>();
  for (const route of routes) {
    const commands = words(route.input);
    if (commands.length === 0) continue;
    const existing = routeCommandsByAgent.get(route.agentId);
    if (existing) existing.push(...commands);
    else routeCommandsByAgent.set(route.agentId, [...commands]);
  }

  return (
    <div className="flex min-w-0 flex-col gap-6">
      {(!supportsChannelModel || !supportsChatMode) && (
        <p role="status" className="text-control text-muted-foreground">
          {t("personal.restartForModel")}
        </p>
      )}
      <section className="settings-section" aria-labelledby={routesHeadingId}>
        <div className="flex min-w-0 flex-col gap-1">
          <div className="settings-section-heading">
            <h3 id={routesHeadingId}>{t("personal.routes")}</h3>
            <SearchableSelect
              label={t("personal.add")}
              searchLabel={t("skills.agentFilter")}
              emptyLabel={t("personal.noAgents")}
              disabled={!canAddRoute}
              trigger={
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  className="shrink-0"
                  disabled={!canAddRoute}
                >
                  <Plus data-icon="inline-start" />
                  {t("personal.add")}
                </Button>
              }
              options={available.map((agent) => {
                const bound = routeCommandsByAgent.get(agent.id);
                return {
                  id: agent.id,
                  label: agent.name,
                  icon: <AgentAvatar agent={agent} size="xs" />,
                  description: bound?.length
                    ? t("personal.boundCommands", {
                        commands:
                          bound.length > 3
                            ? `${bound.slice(0, 3).join(" ")} …`
                            : bound.join(" "),
                      })
                    : agent.profile.model || t("profile.defaultModel"),
                  keywords: bound,
                };
              })}
              onCloseAutoFocus={(event) => {
                const targetKey = pendingFocusRouteKey.current;
                if (!targetKey) return;
                pendingFocusRouteKey.current = null;
                event.preventDefault();
                if (!focusRouteInput(targetKey)) {
                  requestAnimationFrame(() => focusRouteInput(targetKey));
                }
              }}
              onChange={(agentId) => {
                const agent = available.find((item) => item.id === agentId);
                if (!agent) return;
                const routeKey = newRouteDraftKey();
                const command = uniqueRouteCommand(agent.name, routes);
                pendingFocusRouteKey.current = routeKey;
                updateDraft(
                  {
                    ...draft,
                    routes: [
                      ...routes,
                      {
                        key: routeKey,
                        agentId,
                        commands: [],
                        input: command,
                        enabled: true,
                      },
                    ],
                  },
                  "immediate",
                );
              }}
            />
          </div>
          <p className="text-xs leading-relaxed text-muted-foreground">
            {t("personal.commandsHint")}
          </p>
        </div>
        {routes.length === 0 ? (
          <div className="settings-group panel-surface flex min-h-16 items-center py-4 text-xs text-muted-foreground">
            {available.length > 0
              ? t("personal.emptyRoutes")
              : t("personal.noAgents")}
          </div>
        ) : (
          <div className="flex min-w-0 flex-col gap-3">
            <AnimatePresence initial={false}>
              {routes.map((route) => {
                const agent = agents.find((item) => item.id === route.agentId);
                const name = agent?.name ?? t("channels.unavailableAgent");
                const primaryCommand = words(route.input)[0];
                const routeTarget = primaryCommand
                  ? `${name} ${primaryCommand}`
                  : name;
                const routeIssue = validation.routeIssues.get(route.key);
                const routeInvalid = !!routeIssue;
                const routeErrorMessage =
                  routeIssue?.kind === "duplicate"
                    ? t("personal.duplicateCommands", {
                        commands: routeIssue.commands.join(" "),
                      })
                    : t("personal.invalidCommands");
                return (
                  <motion.div
                    key={route.key}
                    initial={reducedMotion ? false : { opacity: 0, y: -4 }}
                    animate={{ opacity: 1, y: 0 }}
                    exit={reducedMotion ? undefined : { opacity: 0, y: -4 }}
                    transition={{ duration: reducedMotion ? 0 : 0.15 }}
                  >
                    <FieldGroup
                      role="group"
                      aria-label={routeTarget}
                      className="settings-group panel-surface"
                    >
                      <SettingsRow
                        id={key + route.key}
                        title={
                          agent ? (
                            <span className="flex min-w-0 max-w-full items-center gap-2">
                              <AgentAvatar agent={agent} size="xs" />
                              <span className="truncate" title={name}>
                                {name}
                              </span>
                            </span>
                          ) : (
                            name
                          )
                        }
                        description={
                          agent?.archived
                            ? t("channels.unavailableAgent")
                            : undefined
                        }
                      >
                        <div className="flex min-w-0 flex-1 flex-col gap-1">
                          <div className="flex min-w-0 items-center gap-2">
                            <Input
                              id={key + route.key}
                              className="min-w-0 font-mono"
                              required
                              placeholder="/agent /ai"
                              value={route.input}
                              aria-invalid={routeInvalid || undefined}
                              aria-describedby={
                                routeInvalid
                                  ? `${key}${route.key}-error`
                                  : undefined
                              }
                              onChange={(event) =>
                                routeChange(
                                  route.key,
                                  { input: event.target.value },
                                  "debounced",
                                )
                              }
                              onBlur={() => autoSave.flush()}
                              onKeyDown={flushOnEnter}
                            />
                            <Switch
                              aria-label={t("plugins.enabled", {
                                name: routeTarget,
                              })}
                              checked={route.enabled}
                              onCheckedChange={(enabled) =>
                                routeChange(
                                  route.key,
                                  { enabled },
                                  "immediate",
                                )
                              }
                            />
                            <Button
                              type="button"
                              size="icon-sm"
                              variant="ghost"
                              aria-label={t("personal.remove", {
                                name: routeTarget,
                              })}
                              onClick={() =>
                                updateDraft(
                                  {
                                    ...draft,
                                    routes: routes.filter(
                                      (item) => item.key !== route.key,
                                    ),
                                  },
                                  "immediate",
                                )
                              }
                            >
                              <Trash2 />
                            </Button>
                          </div>
                          {routeInvalid && (
                            <FieldError
                              id={`${key}${route.key}-error`}
                              className="text-xs"
                            >
                              {routeErrorMessage}
                            </FieldError>
                          )}
                        </div>
                      </SettingsRow>
                      {agent && supportsChannelModel && (
                        <RouteModel
                          agent={agent}
                          choice={route.selection}
                          change={(selection) =>
                            routeChange(route.key, { selection }, "immediate")
                          }
                        />
                      )}
                    </FieldGroup>
                  </motion.div>
                );
              })}
            </AnimatePresence>
          </div>
        )}
      </section>
      <SettingsGroup title={t("personal.receipts")}>
        <SettingsRow
          id={key + "reaction"}
          title={t("personal.ack")}
          description={t("personal.ackHint")}
        >
          <SearchableSelect
            id={key + "reaction"}
            label={t("personal.ack")}
            placeholder={t("personal.receipt.off")}
            searchLabel={t("personal.searchReactions")}
            emptyLabel={t("personal.noReactions")}
            className="w-44 max-w-full"
            value={customReaction ? customReactionOption : settings.reaction}
            options={[
              { id: "", label: t("personal.receipt.off") },
              ...Array.from(reactionIcons.keys(), (id) =>
                reactionOption(id, t),
              ),
              {
                id: customReactionOption,
                label: t("personal.customReaction"),
              },
            ]}
            onChange={(choice) => {
              const custom = choice === customReactionOption;
              setTouchedEmoji(false);
              updateDraft(
                {
                  ...draft,
                  customReaction: custom,
                  settings: { ...settings, reaction: custom ? "" : choice },
                },
                "immediate",
              );
            }}
          />
        </SettingsRow>
        {customReaction && (
          <SettingsRow
            title={t("personal.emoji")}
            description={t("personal.emojiHint")}
            id={key + "emoji"}
          >
            <div className="flex w-full flex-col gap-1">
              <Input
                id={key + "emoji"}
                required
                maxLength={64}
                pattern="[A-Za-z0-9_+\-]{1,64}"
                placeholder="FINGERHEART"
                value={settings.reaction}
                aria-invalid={showEmojiError || undefined}
                aria-describedby={
                  showEmojiError
                    ? `${key}emoji-description ${key}emoji-error`
                    : `${key}emoji-description`
                }
                onChange={(event) =>
                  set({ reaction: event.target.value }, "debounced")
                }
                onBlur={() => {
                  setTouchedEmoji(true);
                  autoSave.flush();
                }}
                onKeyDown={flushOnEnter}
              />
              {showEmojiError && (
                <FieldError id={key + "emoji-error"} className="text-xs">
                  {t("personal.invalidEmoji")}
                </FieldError>
              )}
            </div>
          </SettingsRow>
        )}
      </SettingsGroup>
      <SettingsGroup title={t("personal.scope")}>
        <SettingsChoiceRow
          title={t("personal.chats")}
          value={restricted ? "some" : "all"}
          options={[
            { value: "all", label: t("personal.all") },
            { value: "some", label: t("personal.selected") },
          ]}
          onChange={(value) => {
            const nextRestricted = value === "some";
            setTouchedChats(false);
            updateDraft({ ...draft, restricted: nextRestricted }, "immediate");
          }}
        />
        {restricted && (
          <SettingsRow title={t("personal.chatIds")} id={key + "chats"}>
            <div className="flex w-full flex-col gap-1">
              <Input
                id={key + "chats"}
                required
                value={chats}
                aria-invalid={showChatsError || undefined}
                aria-describedby={
                  showChatsError ? `${key}chats-error` : undefined
                }
                onChange={(event) =>
                  updateDraft(
                    { ...draft, chats: event.target.value },
                    "debounced",
                  )
                }
                onBlur={() => {
                  setTouchedChats(true);
                  autoSave.flush();
                }}
                onKeyDown={flushOnEnter}
              />
              {showChatsError && (
                <FieldError id={key + "chats-error"} className="text-xs">
                  {t("personal.invalidChatIds")}
                </FieldError>
              )}
            </div>
          </SettingsRow>
        )}
      </SettingsGroup>
      <SettingsGroup title={t("personal.reply")}>
        {supportsChatMode && (
          <SettingsChoiceRow
            title={t("personal.chatMode")}
            description={t(
              settings.chatMode === "byChat"
                ? "personal.chatModeHint.byChat"
                : "personal.chatModeHint.single",
            )}
            value={settings.chatMode === "byChat" ? "byChat" : "single"}
            options={personalChatModes.map((value) => ({
              value,
              label: t(`personal.chatMode.${value}`),
            }))}
            onChange={(value) => set({ chatMode: value }, "immediate")}
          />
        )}
        <SettingsChoiceRow
          title={t("personal.where")}
          description={t("personal.threadHint")}
          value={settings.threadReply ? "thread" : "direct"}
          options={[
            { value: "thread", label: t("personal.thread") },
            { value: "direct", label: t("personal.direct") },
          ]}
          onChange={(value) =>
            set({ threadReply: value === "thread" }, "immediate")
          }
        />
        <SettingsRow
          title={t(
            builtinLarkx ? "personal.replySuffix" : "personal.signature",
          )}
          description={builtinLarkx ? t("personal.replySuffixHint") : undefined}
          id={signatureField.id}
        >
          {builtinLarkx ? (
            <Textarea
              {...signatureField}
              aria-describedby={signatureField.id + "-description"}
              rows={2}
              maxLength={4000}
              className="w-full sm:w-72"
            />
          ) : (
            <Input
              {...signatureField}
              placeholder="AI · {agent}"
              maxLength={120}
              onKeyDown={flushOnEnter}
            />
          )}
        </SettingsRow>
        {supportsChannelModel && (
          <SettingsRow
            title={t("personal.prompt")}
            description={t("personal.promptHint")}
            id={key + "prompt"}
          >
            <Textarea
              id={key + "prompt"}
              rows={3}
              maxLength={4000}
              className="w-full sm:w-72"
              placeholder={t("personal.promptExample")}
              value={settings.prompt ?? ""}
              onChange={(event) =>
                set({ prompt: event.target.value }, "debounced")
              }
              onBlur={() => autoSave.flush()}
            />
          </SettingsRow>
        )}
        <SettingsChoiceRow
          title={t("personal.context")}
          value={settings.contextLimit ? "recent" : "quoted"}
          options={[
            { value: "quoted", label: t("personal.quoted") },
            { value: "recent", label: t("personal.recent") },
          ]}
          onChange={(value) => {
            const limit = value === "recent" ? 20 : 0;
            const nextLimitText =
              limit && validation.limitInvalid ? "20" : contextLimit;
            updateDraft(
              {
                ...draft,
                contextLimit: nextLimitText,
                settings: { ...settings, contextLimit: limit },
              },
              "immediate",
            );
          }}
        />
        {!!settings.contextLimit && (
          <SettingsRow title={t("personal.limit")} id={key + "limit"}>
            <div className="flex flex-col gap-1">
              <Input
                id={key + "limit"}
                type="number"
                className="w-20"
                min={1}
                max={50}
                required
                value={contextLimit}
                aria-invalid={validation.limitInvalid || undefined}
                aria-describedby={
                  validation.limitInvalid ? `${key}limit-error` : undefined
                }
                onChange={(event) =>
                  updateDraft(
                    { ...draft, contextLimit: event.target.value },
                    "debounced",
                  )
                }
                onBlur={() => autoSave.flush()}
                onKeyDown={flushOnEnter}
              />
              {validation.limitInvalid && (
                <FieldError id={key + "limit-error"} className="text-xs">
                  {t("personal.invalidContextLimit")}
                </FieldError>
              )}
            </div>
          </SettingsRow>
        )}
      </SettingsGroup>
      {supportsArchive && (
        <LarkxArchiveSection
          pluginId={pluginId}
          archive={settings.archive ?? defaultArchiveSettings()}
          stats={archiveStats}
          watchedText={draft.archiveWatched}
          excludedText={draft.archiveExcluded}
          watchedInvalid={validation.archiveWatchedInvalid}
          excludedInvalid={validation.archiveExcludedInvalid}
          agents={agents}
          onChangeArchive={(patch, mode) =>
            set(
              {
                archive: {
                  ...(settings.archive ?? defaultArchiveSettings()),
                  ...patch,
                },
              },
              mode,
            )
          }
          onChangeWatched={(archiveWatched) =>
            updateDraft({ ...draft, archiveWatched }, "debounced")
          }
          onChangeExcluded={(archiveExcluded) =>
            updateDraft({ ...draft, archiveExcluded }, "debounced")
          }
          onFlush={() => autoSave.flush()}
          onKeyDown={flushOnEnter}
          onCleared={refresh}
        />
      )}
      {autoSave.saving && (
        <p role="status" className="text-xs text-muted-foreground">
          {t("common.saving")}
        </p>
      )}
      {!!autoSave.error && (
        <ErrorNotice error={autoSave.error} retry={autoSave.retry} />
      )}
    </div>
  );
}
