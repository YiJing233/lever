import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft,
  ArrowUp,
  Check,
  CheckCircle2,
  ChevronDown,
  Clock,
  FileDiff,
  Hash,
  History,
  ListPlus,
  Lock,
  MessageCircle,
  MessageSquarePlus,
  MessagesCircle,
  ShieldAlert,
  Square,
  X,
} from "lucide-react";
import { fetchArchive, savedArchive } from "./archive";
import type {
  Answer,
  Device,
  InboxItem,
  Intent,
  Record as Shared,
} from "@/api/hub.gen";
import { Badge } from "@/components/ui/badge";
import { Bubble, BubbleContent } from "@/components/ui/bubble";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Message, MessageContent } from "@/components/ui/message";
import { Textarea } from "@/components/ui/textarea";
import { usePreferences } from "@/features/settings/Preferences";
import { cn } from "@/lib/utils";
import { label, submit, type Workspace } from "./HubApp";
import { readLocal, saveLocal } from "./client";
import { createTaskFromChat } from "./Tasks";
import { formatChatTime, HubAgentAvatar } from "./ui";
import {
  formatQuestionCountdown,
  optionDisplayLabel,
  optionHasRecommendationText,
  remainingQuestionTimeoutSeconds,
  resolveQuestionSummary,
  type ResolvedQuestionItem,
  type ResolvedQuestionOutcome,
} from "@/features/chat/questionState";
import "@/features/nodes/node-workspace.css";

export type Command = Omit<Intent, "id">;

function hubOutcomeLabel(outcome: ResolvedQuestionOutcome): string {
  switch (outcome) {
    case "auto_answered":
      return "已超时按推荐继续";
    case "dismissed":
      return "已忽略";
    case "expired":
      return "已过期";
    default:
      return "已回答";
  }
}

function hubResolvedItemValue(
  item: ResolvedQuestionItem,
  outcome: ResolvedQuestionOutcome,
): string {
  if (outcome === "dismissed") return "已忽略";
  if (outcome === "expired") return "已过期";
  if (item.maskedSecret) return "••••••";
  const parts = [...item.selectedOptionLabels, ...item.customValues];
  if (item.usedRecommendationFallback) {
    parts.push("由 Agent 按推荐方案继续");
  }
  return parts.length ? parts.join(" · ") : "已跳过";
}

function Card({
  q,
  onAnswer,
  onCancelTimeout,
  disabled,
}: {
  q: Shared;
  onAnswer: (a: Answer | "allow_run") => void;
  onCancelTimeout?: () => void;
  disabled: boolean;
}) {
  const [selected, setSelected] = useState<Record<string, string[]>>({});
  const [custom, setCustom] = useState<Record<string, string>>(() =>
    Object.fromEntries(
      (q.questions ?? [])
        .filter((v) => v.initialAnswer)
        .map((v) => [v.id, v.initialAnswer!]),
    ),
  );
  const [expanded, setExpanded] = useState(false);
  const timeoutPausedRef = useRef(false);
  const isPending = q.status === "pending";
  const [remainingSeconds, setRemainingSeconds] = useState<number | null>(() =>
    isPending ? remainingQuestionTimeoutSeconds(q.expiresAt) : null,
  );
  useEffect(() => {
    timeoutPausedRef.current = false;
  }, [q.id]);
  useEffect(() => {
    if (!isPending || !q.expiresAt || timeoutPausedRef.current) {
      setRemainingSeconds(null);
      return;
    }
    const sync = () =>
      setRemainingSeconds(remainingQuestionTimeoutSeconds(q.expiresAt));
    sync();
    const timer = window.setInterval(sync, 1000);
    return () => window.clearInterval(timer);
  }, [isPending, q.expiresAt]);
  const pauseTimeout = () => {
    if (
      !isPending ||
      !q.expiresAt ||
      !onCancelTimeout ||
      disabled ||
      timeoutPausedRef.current
    ) {
      return;
    }
    timeoutPausedRef.current = true;
    setRemainingSeconds(null);
    onCancelTimeout();
  };
  const resolvedAnswers = (): Record<string, string[]> | null => {
    const out: Record<string, string[]> = {};
    for (const v of q.questions ?? []) {
      const allowCustom = v.allowCustom !== false;
      const text = allowCustom ? (custom[v.id] ?? "").trim() : "";
      if (text) {
        out[v.id] = [text];
        continue;
      }
      const choices = selected[v.id] ?? [];
      if (choices.length) {
        out[v.id] = choices;
        continue;
      }
      if (v.required === false) {
        if (v.multiple) out[v.id] = [];
        continue;
      }
      return null;
    }
    return out;
  };
  const submitAnswers = q.type === "question" ? resolvedAnswers() : null;

  if (!isPending && q.type === "question" && (q.questions?.length ?? 0) > 0) {
    const summary = resolveQuestionSummary(q);
    const { outcome, items } = summary;
    const compactItems = items.slice(0, 3);
    const hiddenCount = Math.max(0, items.length - compactItems.length);
    return (
      <section
        className="overflow-hidden rounded-xl border border-(--surface-border) bg-(--panel-background)"
        id={"hub-record-" + q.id}
      >
        <button
          type="button"
          aria-expanded={expanded}
          onClick={() => setExpanded((prev) => !prev)}
          className="flex w-full flex-col gap-1.5 px-3 py-2 text-left transition-colors outline-none hover:bg-control-hover focus-visible:bg-control-focus"
        >
          <div className="flex min-w-0 items-center justify-between gap-2">
            <div className="flex min-w-0 items-center gap-1.5 text-xs font-medium">
              {outcome === "auto_answered" ? (
                <Clock className="size-3.5 shrink-0 text-[var(--status-attention)]" />
              ) : outcome === "answered" ? (
                <Check className="size-3.5 shrink-0 text-muted-foreground" />
              ) : (
                <X className="size-3.5 shrink-0 text-muted-foreground" />
              )}
              <span
                className={
                  outcome === "auto_answered"
                    ? "truncate text-foreground"
                    : "truncate text-muted-foreground"
                }
              >
                {hubOutcomeLabel(outcome)}
              </span>
              {q.answeredByUserId && (
                <span className="truncate font-normal text-muted-foreground">
                  · {q.answeredByUserId}
                </span>
              )}
            </div>
            <div className="flex shrink-0 items-center gap-1.5 text-muted-foreground">
              {items.length > 1 && (
                <span className="text-xs tabular-nums">
                  {items.length} 个问题
                </span>
              )}
              <ChevronDown
                className={`size-3.5 transition-transform ${expanded ? "rotate-180" : ""}`}
              />
            </div>
          </div>
          {!expanded && (
            <div className="flex min-w-0 flex-col gap-0.5 pl-5 text-xs">
              {outcome === "dismissed" || outcome === "expired" ? (
                <p className="truncate text-muted-foreground">
                  {items[0]?.question.text}
                  {items.length > 1 ? ` (+${items.length - 1})` : ""}
                </p>
              ) : (
                <>
                  {compactItems.map((item) => (
                    <div
                      key={item.question.id}
                      className="flex min-w-0 items-baseline gap-1.5 leading-5"
                    >
                      <span className="max-w-[48%] shrink-0 truncate text-muted-foreground">
                        {item.label}
                      </span>
                      <span className="shrink-0 text-muted-foreground/60">
                        ·
                      </span>
                      <span
                        className={`min-w-0 flex-1 truncate ${item.skipped ? "text-muted-foreground" : "font-medium text-foreground"}`}
                      >
                        {hubResolvedItemValue(item, outcome)}
                      </span>
                    </div>
                  ))}
                  {hiddenCount > 0 && (
                    <span className="text-muted-foreground tabular-nums">
                      +{hiddenCount}
                    </span>
                  )}
                </>
              )}
            </div>
          )}
        </button>
        {expanded && (
          <div className="flex flex-col gap-3 border-t border-(--surface-border) px-3 py-2.5 text-xs">
            {items.map((item) => {
              const { question } = item;
              const options = question.options ?? [];
              const showHeader =
                Boolean(question.header?.trim()) &&
                question.header?.trim() !== question.text.trim();
              const hasCustomOrNote =
                item.maskedSecret ||
                item.customValues.length > 0 ||
                item.usedRecommendationFallback ||
                (outcome !== "dismissed" &&
                  outcome !== "expired" &&
                  item.skipped) ||
                (options.length === 0 &&
                  (outcome === "dismissed" || outcome === "expired"));
              return (
                <div key={question.id} className="flex flex-col gap-1.5">
                  {showHeader && (
                    <span className="font-medium text-muted-foreground">
                      {question.header}
                    </span>
                  )}
                  <p className="text-[13px] leading-relaxed text-foreground">
                    {question.text}
                  </p>
                  {options.length > 0 && (
                    <ul className="flex flex-col gap-1">
                      {options.map((option) => {
                        const isSelected = item.selectedOptionIds.includes(
                          option.id,
                        );
                        const optLabel = optionDisplayLabel(option);
                        return (
                          <li
                            key={`${question.id}:${option.id}`}
                            className={`flex items-start gap-2 rounded-lg px-2.5 py-1.5 ${
                              isSelected
                                ? "bg-control-selected text-foreground"
                                : "text-muted-foreground"
                            }`}
                          >
                            <span className="flex h-4 w-3.5 shrink-0 items-center justify-center">
                              {isSelected ? (
                                <Check className="size-3.5 text-foreground" />
                              ) : (
                                <span className="size-1.5 rounded-full bg-border" />
                              )}
                            </span>
                            <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                              <span className="flex flex-wrap items-center gap-1.5">
                                <span
                                  className={isSelected ? "font-medium" : ""}
                                >
                                  {optLabel}
                                </span>
                                {option.recommended &&
                                  !optionHasRecommendationText(optLabel) && (
                                    <span className="rounded bg-muted px-1.5 py-0.5 text-[10px] leading-none font-medium text-muted-foreground">
                                      推荐
                                    </span>
                                  )}
                              </span>
                              {option.description &&
                                option.description !== optLabel && (
                                  <span className="text-muted-foreground">
                                    {option.description}
                                  </span>
                                )}
                            </span>
                          </li>
                        );
                      })}
                    </ul>
                  )}
                  {hasCustomOrNote && (
                    <div className="rounded-lg bg-muted/60 px-2.5 py-1.5 text-foreground">
                      {item.maskedSecret
                        ? "••••••"
                        : item.usedRecommendationFallback
                          ? "由 Agent 按推荐方案继续"
                          : item.customValues.length > 0
                            ? item.customValues.join("\n")
                            : hubResolvedItemValue(item, outcome)}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </section>
    );
  }

  return (
    <section
      className={`hub-approval-card ${isPending ? "hub-approval-pending" : "hub-approval-done"}`}
      id={"hub-record-" + q.id}
    >
      <div className="flex items-start justify-between gap-2">
        <div className="flex items-center gap-1.5 text-[13px] font-semibold">
          {isPending ? (
            <ShieldAlert className="size-4 shrink-0 text-[var(--status-attention)]" />
          ) : (
            <CheckCircle2 className="size-4 shrink-0 text-[var(--status-positive)]" />
          )}
          <span>
            {q.title || (q.type === "question" ? "需要回答" : "请求审批")}
          </span>
        </div>
        <span className="flex shrink-0 items-center gap-1.5 text-[11px] font-medium text-muted-foreground">
          {isPending &&
            remainingSeconds !== null &&
            (onCancelTimeout ? (
              <button
                type="button"
                disabled={disabled}
                title="点击暂停本次自动继续倒计时"
                onClick={pauseTimeout}
                className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 tabular-nums transition-colors outline-none hover:bg-control-hover focus-visible:bg-control-focus"
              >
                <Clock className="size-3 shrink-0" />
                {formatQuestionCountdown(remainingSeconds)}
              </button>
            ) : (
              <span className="inline-flex items-center gap-1 tabular-nums">
                <Clock className="size-3 shrink-0" />
                {formatQuestionCountdown(remainingSeconds)}
              </span>
            ))}
          <span>{label(q.status)}</span>
        </span>
      </div>
      {q.text && (
        <p className="mt-1.5 text-[13px] leading-relaxed whitespace-pre-wrap text-muted-foreground">
          {q.text}
        </p>
      )}
      {!isPending ? (
        <div className="mt-2 rounded-lg bg-muted/60 px-2.5 py-1.5 text-xs text-muted-foreground">
          <span className="font-medium text-foreground">
            {q.autoAnswered ? "已超时按推荐继续" : label(q.status)}
          </span>
          {q.answeredByUserId && <span> · {q.answeredByUserId}</span>}
          {" · "}
          {q.answer?.optionId ??
            (q.answer?.allow ? "已允许" : q.answer ? "已拒绝" : "")}
        </div>
      ) : (
        <div className="mt-3 flex flex-col gap-3">
          {q.questions?.map((v) => {
            const allowCustom = v.allowCustom !== false;
            const customVal = custom[v.id] ?? "";
            const choices = customVal.trim() ? [] : (selected[v.id] ?? []);
            return (
              <fieldset key={v.id} className="flex flex-col gap-1.5">
                <legend className="mb-1 text-[13px] font-medium text-foreground">
                  {v.header && v.header !== v.text ? `${v.header} · ` : ""}
                  {v.text}
                  {v.required === false && (
                    <span className="ml-1 text-xs font-normal text-muted-foreground">
                      (可选)
                    </span>
                  )}
                </legend>
                {v.options?.map((o) => (
                  <label
                    className="flex cursor-pointer items-start gap-2 rounded-lg border border-(--surface-border) bg-background px-2.5 py-2 text-[13px] hover:bg-control-hover"
                    key={o.id}
                  >
                    <input
                      type={v.multiple ? "checkbox" : "radio"}
                      name={v.id}
                      className="mt-0.5"
                      checked={choices.includes(o.id)}
                      onChange={(e) => {
                        pauseTimeout();
                        setCustom((prev) => ({ ...prev, [v.id]: "" }));
                        setSelected((prev) => ({
                          ...prev,
                          [v.id]: e.target.checked
                            ? [
                                ...(v.multiple ? (prev[v.id] ?? []) : []),
                                o.id,
                              ]
                            : (prev[v.id] ?? []).filter((id) => id !== o.id),
                        }));
                      }}
                    />
                    <span className="flex flex-col gap-0.5">
                      <span className="flex flex-wrap items-center gap-1.5">
                        <span>{o.name}</span>
                        {o.recommended &&
                          !optionHasRecommendationText(o.name) && (
                            <span className="rounded bg-muted px-1.5 py-0.5 text-[10.5px] leading-none font-medium text-muted-foreground">
                              推荐
                            </span>
                          )}
                      </span>
                      {o.description && o.description !== o.name && (
                        <span className="text-xs text-muted-foreground">
                          {o.description}
                        </span>
                      )}
                    </span>
                  </label>
                ))}
                {allowCustom && (
                  <Input
                    type={v.secret ? "password" : "text"}
                    className="bg-background"
                    value={customVal}
                    placeholder={
                      v.placeholder ||
                      (v.options?.length ? "或输入其他回答…" : "输入回答…")
                    }
                    onChange={(e) => {
                      pauseTimeout();
                      const val = e.target.value;
                      setCustom((prev) => ({ ...prev, [v.id]: val }));
                      if (val.trim()) {
                        setSelected((prev) => ({ ...prev, [v.id]: [] }));
                      }
                    }}
                  />
                )}
              </fieldset>
            );
          })}
          <div className="flex flex-wrap items-center gap-2">
            {q.type === "question" ? (
              <>
                <Button
                  size="sm"
                  disabled={disabled || !submitAnswers}
                  onClick={() =>
                    submitAnswers &&
                    onAnswer({ allow: true, answers: submitAnswers })
                  }
                >
                  提交回答
                </Button>
                <Button
                  size="sm"
                  variant="outline"
                  disabled={disabled}
                  onClick={() => onAnswer({ allow: false, answers: {} })}
                >
                  忽略
                </Button>
              </>
            ) : (
              <>
                {q.options?.length ? (
                  q.options.map((v) => (
                    <Button
                      key={v.id}
                      size="sm"
                      disabled={disabled}
                      variant={v.allow ? "default" : "outline"}
                      onClick={() =>
                        onAnswer({ allow: !!v.allow, optionId: v.id })
                      }
                    >
                      {v.name}
                    </Button>
                  ))
                ) : (
                  <>
                    <Button
                      size="sm"
                      disabled={disabled}
                      onClick={() => onAnswer({ allow: true })}
                    >
                      允许一次
                    </Button>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={disabled}
                      onClick={() => onAnswer({ allow: false })}
                    >
                      拒绝
                    </Button>
                  </>
                )}
                {q.allowOnce && (
                  <Button
                    size="sm"
                    disabled={disabled}
                    variant="ghost"
                    onClick={() => onAnswer("allow_run")}
                  >
                    允许本轮
                  </Button>
                )}
              </>
            )}
          </div>
        </div>
      )}
    </section>
  );
}

export function Conversation({
  ws,
  device,
  chat,
  privateChat,
  agent,
  session,
  target,
  index,
  otherUnreadCount = 0,
}: {
  ws: Workspace;
  device: Device;
  chat?: string;
  privateChat: boolean;
  agent?: string;
  session?: string;
  target?: string;
  index: Shared[];
  otherUnreadCount?: number;
}) {
  const { preferences } = usePreferences();
  const base =
    "devices/" + device.id + (privateChat ? "/private/" : "/chats/") + chat;
  const cached =
    ws.key + (privateChat ? ":private:" : ":archive:") + device.id + ":" + chat;
  const qc = useQueryClient();
  const native = ws.transport.kind !== "web";
  const [historyOpen, setHistoryOpen] = useState(false);
  const [historySearch, setHistorySearch] = useState("");
  const threadRef = useRef<HTMLDivElement>(null);

  const query = useQuery({
    queryKey: [ws.key, "chat", device.id, chat, privateChat],
    enabled: !!chat,
    refetchOnMount: target ? "always" : true,
    queryFn: async ({ signal }) => {
      if (!privateChat)
        return fetchArchive(
          qc,
          ws.transport,
          ws.key,
          ws.path,
          device.id,
          chat,
          signal,
        );
      const result = await ws.transport.request<Shared[]>(
        ws.path +
          "/private-archive/" +
          device.id +
          "?chat=" +
          encodeURIComponent(chat!),
      );
      return { records: result, at: Date.now(), cursor: undefined };
    },
  });

  const saved =
    !query.data && native && !privateChat
      ? savedArchive(ws.key, device.id, chat)
      : undefined;
  const lastSync = query.data?.at ?? saved?.at;
  const records =
    (privateChat && query.error ? undefined : query.data?.records) ??
    (native && !privateChat
      ? (saved?.records ?? readLocal<Shared[]>(cached, []))
      : []);

  const viewed = useRef("");
  const awaitingNotice =
    !!target && (!query.isFetchedAfterMount || query.isError);
  useEffect(() => {
    if (!target || query.isFetching || viewed.current === target) return;
    const element = document.getElementById("hub-record-" + target);
    if (element) {
      element.scrollIntoView({ block: "center" });
      viewed.current = target;
    }
  }, [target, query.dataUpdatedAt, query.isFetching]);

  const chatRecord =
    records.find((v) => v.kind === "chat") ??
    (chat ? index.find((v) => v.kind === "chat" && v.id === chat) : undefined);

  const resolvedAgentId = agent ?? chatRecord?.agentId ?? "";
  const agentRecord = index.find(
    (v) => v.kind === "agent" && v.id === resolvedAgentId,
  );
  const agentName = agentRecord?.title || "Agent";

  const agentChats = useMemo(() => {
    const list = index.filter(
      (v) =>
        v.kind === "chat" &&
        (!resolvedAgentId || v.agentId === resolvedAgentId),
    );
    return [...list].sort((x, y) => {
      const tx = Date.parse(x.updatedAt || x.createdAt || "") || 0;
      const ty = Date.parse(y.updatedAt || y.createdAt || "") || 0;
      return ty - tx;
    });
  }, [index, resolvedAgentId]);

  const sessionsByChat = useMemo(() => {
    const map = new Map<string, Shared[]>();
    for (const s of index) {
      if (s.kind !== "session" || !s.chatId) continue;
      const arr = map.get(s.chatId) ?? [];
      arr.push(s);
      map.set(s.chatId, arr);
    }
    return map;
  }, [index]);

  const sessions = records.filter((v) => v.kind === "session");
  const current = sessions.find((v) =>
    session ? v.id === session : v.type === "main",
  );
  const runs = records
    .filter(
      (v) => v.kind === "run" && v.sessionId === current?.id && !v.superseded,
    )
    .sort((a, b) => (a.sequence ?? 0) - (b.sequence ?? 0));
  const canSteer = runs.some((v) => v.canSteer && v.status === "running");

  const draftKey =
    ws.key +
    ":draft:" +
    device.id +
    ":" +
    (chat ?? agent) +
    ":" +
    (session ?? "main");
  const [draft, setDraft] = useState(() => readLocal(draftKey, ""));
  const [topic, setTopic] = useState(false);
  const receiptKey = draftKey + ":receipt";
  const [submitted, setSubmitted] = useState<InboxItem | undefined>(() =>
    readLocal(receiptKey, undefined),
  );
  const receipt = useQuery({
    queryKey: [ws.key, "receipt", device.id, submitted?.intent.id],
    enabled: !!submitted,
    queryFn: () =>
      ws.transport.request<InboxItem>(
        ws.path +
          (privateChat ? "/private-commands/" : "/commands/") +
          device.id +
          "/" +
          submitted!.intent.id,
      ),
    refetchInterval: (q) =>
      ["pending", "reviewing"].includes(
        (q.state.data ?? submitted)?.receipt.status ?? "",
      )
        ? 2000
        : false,
    initialData: submitted,
    initialDataUpdatedAt: 0,
  });
  const known = receipt.data ?? submitted;
  const remember = (item: InboxItem) => {
    setSubmitted(item);
    saveLocal(receiptKey, item);
  };
  useEffect(() => {
    if (
      known?.receipt.status !== "accepted" ||
      known.intent.kind !== "send" ||
      !known.receipt.chatId
    )
      return;
    if (
      !chat ||
      (known.intent.operation === "topic" &&
        known.receipt.sessionId !== session)
    ) {
      const next =
        "devices/" +
        device.id +
        (privateChat ? "/private/" : "/chats/") +
        known.receipt.chatId +
        (known.intent.operation === "topic" && known.receipt.sessionId
          ? "/topics/" + known.receipt.sessionId
          : "");
      localStorage.removeItem(receiptKey);
      ws.go(next);
    }
  }, [known, chat, session, device.id, privateChat, receiptKey, ws]);

  const [delivery, setDelivery] = useState("queue");
  const [group, setGroup] = useState("");

  const canSend =
    (!!agentRecord || privateChat) &&
    (device.online || ws.transport.kind !== "web") &&
    !device.revoked &&
    (!device.draining || !!chat);

  useEffect(() => {
    if (!current?.unreadSequence) return;
    const prev = Math.max(
      current.readSequence ?? 0,
      readLocal(ws.key + device.id + current.id, 0),
    );
    if (current.unreadSequence <= prev) return;
    saveLocal(ws.key + device.id + current.id, current.unreadSequence);
    void ws.transport
      .request(ws.path + "/read", "POST", {
        deviceId: device.id,
        items: [{ sessionId: current.id, sequence: current.unreadSequence }],
      })
      .catch(() => {});
  }, [
    current?.id,
    current?.readSequence,
    current?.unreadSequence,
    device.id,
    ws.key,
    ws.path,
    ws.transport,
  ]);

  const enqueue = (cmd: Command) =>
    ws.act(async () => {
      remember(
        await submit(ws, { ...cmd, private: privateChat || undefined }),
      );
    });

  const routeLabel = privateChat
    ? "仅设备 · 局域网"
    : query.isError
      ? "离线缓存"
      : query.data?.cursor?.stream === "lan"
        ? "局域网直连"
        : "Hub 共享";

  const chatTitle = chat ? chatRecord?.title || "共享对话" : "新对话";

  const sendDraft = () => {
    if (!draft.trim() || !canSend) return;
    void ws.act(async () => {
      remember(
        await submit(ws, {
          private: privateChat || undefined,
          kind: "send",
          deviceId: device.id,
          chatId: chat,
          agentId: agent,
          sessionId: topic ? undefined : session,
          workingCopyId: group || undefined,
          operation: topic ? "topic" : session ? "reply" : "main",
          delivery: runs.some((v) =>
            ["starting", "running", "waiting_user"].includes(v.status ?? ""),
          )
            ? canSteer
              ? delivery
              : "queue"
            : undefined,
          text: draft,
        }),
      );
      setDraft("");
      localStorage.removeItem(draftKey);
    });
  };

  const filteredHistoryChats = useMemo(() => {
    const q = historySearch.trim().toLowerCase();
    if (!q) return agentChats;
    return agentChats.filter((c) => {
      if ((c.title ?? "").toLowerCase().includes(q)) return true;
      const ts = sessionsByChat.get(c.id) ?? [];
      return ts.some((s) => (s.title ?? "").toLowerCase().includes(q));
    });
  }, [agentChats, historySearch, sessionsByChat]);

  const showSecondaryStrip = sessions.length > 1 || !!chatRecord?.taskId;

  return (
    <div className="hub-chat-view">
      {/* Desktop-aligned 36px Top Strip */}
      <header className="node-ws-strip">
        <div className="tab-leading" aria-hidden="true" />
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="hub-mobile-only h-7 gap-1 px-1.5"
          onClick={() => ws.go("agents")}
          aria-label="返回对话列表"
        >
          <ArrowLeft className="size-4" />
          {otherUnreadCount > 0 && (
            <span className="rounded-full bg-muted px-1.5 py-0.5 text-[11px] font-medium tabular-nums">
              {otherUnreadCount > 99 ? "99+" : otherUnreadCount}
            </span>
          )}
        </Button>

        <div className="node-ws-identity min-w-0 flex-1">
          <HubAgentAvatar
            id={resolvedAgentId || device.id}
            name={agentName}
            avatar={agentRecord?.avatar}
            avatarSpec={agentRecord?.avatarSpec}
            size="sm"
          />
          <strong className="truncate text-[13px] font-semibold tracking-[-0.01em] text-foreground">
            {agentName}
          </strong>
          <span className="hidden truncate text-[11.5px] text-muted-foreground sm:inline">
            · {chatTitle} · {device.name} · {routeLabel}
          </span>
        </div>

        <div className="tab-shortcuts ml-auto">
          {chat && resolvedAgentId && agentRecord && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="h-7 gap-1 px-2 text-xs text-muted-foreground hover:text-foreground"
              onClick={() =>
                ws.go("devices/" + device.id + "/agents/" + resolvedAgentId)
              }
            >
              <MessageSquarePlus className="size-3.5" />
              <span className="hidden md:inline">新对话</span>
            </Button>
          )}
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="h-7 gap-1 px-2 text-xs text-muted-foreground hover:text-foreground"
            onClick={() => setHistoryOpen(true)}
            aria-label="历史对话与话题"
            title="历史对话与话题"
          >
            <History className="size-3.5" />
            <span className="hidden sm:inline">历史</span>
            {agentChats.length > 0 && (
              <span className="tabular-nums opacity-75">
                {agentChats.length}
              </span>
            )}
          </Button>
          {chat && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="h-7 gap-1 px-2 text-xs text-muted-foreground hover:text-foreground"
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => {
                createTaskFromChat(
                  ws,
                  privateChat
                    ? undefined
                    : { deviceId: device.id, chatId: chat, sessionId: session },
                  privateChat ? "" : (chatRecord?.title ?? ""),
                );
              }}
            >
              <ListPlus className="size-3.5" />
              <span className="hidden lg:inline">从对话创建任务</span>
              <span className="sr-only lg:hidden">从对话创建任务</span>
            </Button>
          )}
        </div>
      </header>

      {showSecondaryStrip && (
        <div className="hub-topic-bar">
          {sessions.map((s) => {
            const active = s.id === current?.id;
            return (
              <button
                type="button"
                key={s.id}
                data-active={active || undefined}
                className="node-ws-tab h-6 px-2 text-xs"
                onClick={() =>
                  ws.go(base + (s.type === "main" ? "" : "/topics/" + s.id))
                }
              >
                {s.type === "topic" ? (
                  <Hash className="size-3 opacity-70" />
                ) : (
                  <MessageCircle className="size-3 opacity-70" />
                )}
                <span className="max-w-36 truncate">
                  {s.type === "main" ? "主会话" : s.title || "Topic"}
                </span>
              </button>
            );
          })}
          {chatRecord?.taskId && (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              className="ml-auto text-xs text-muted-foreground"
              onClick={() => ws.go("tasks/" + chatRecord.taskId)}
            >
              打开关联任务
            </Button>
          )}
        </div>
      )}

      {/* Desktop-aligned Scrollable Message Thread */}
      <div className="chat-scroll hub-chat-thread" ref={threadRef}>
        <div className="conversation flex flex-col gap-6">
          {query.error && (
            <div
              role="alert"
              className="rounded-xl border border-destructive/30 bg-destructive/10 px-3 py-2 text-xs text-destructive"
            >
              {String(query.error)}
              {records.length > 0 &&
                lastSync &&
                " · 上次同步 " + new Date(lastSync).toLocaleString()}
            </div>
          )}

          {target &&
            !awaitingNotice &&
            !records.some((r) => r.id === target) && (
              <div
                role="status"
                className="rounded-xl border border-(--surface-border) bg-(--panel-background) px-3 py-2 text-center text-xs text-muted-foreground"
              >
                这条提醒对应的记录已移除。
              </div>
            )}

          {runs.length === 0 && !query.isLoading && (
            <div className="mx-auto my-12 flex w-full max-w-[36rem] flex-col gap-3">
              <div className="flex items-center gap-3">
                <HubAgentAvatar
                  id={resolvedAgentId || device.id}
                  name={agentName}
                  avatar={agentRecord?.avatar}
                  avatarSpec={agentRecord?.avatarSpec}
                  size="default"
                />
                <div className="min-w-0">
                  <h2 className="truncate text-lg leading-tight font-semibold tracking-tight">
                    {agentName}
                  </h2>
                  <p className="text-xs text-muted-foreground">
                    {chat
                      ? "该会话暂无消息记录，在下方输入指令即可开始。"
                      : `在 ${device.name} 上开启新对话${agentRecord?.model ? ` · ${agentRecord.model}` : ""}`}
                  </p>
                </div>
              </div>
              {agentChats.length > 0 && !chat && (
                <div>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => setHistoryOpen(true)}
                  >
                    <History data-icon="inline-start" />
                    查看 {agentChats.length} 个历史对话
                  </Button>
                </div>
              )}
            </div>
          )}

          {runs.map((r) => {
            const requests = records.filter(
              (q) => q.kind === "request" && q.runId === r.id,
            );
            const requestById = new Map(requests.map((q) => [q.id, q]));
            const anchoredRequestIds = new Set<string>();
            type Segment =
              | {
                  type: "items";
                  items: NonNullable<typeof r.items>;
                }
              | {
                  type: "request";
                  request: (typeof requests)[number];
                };
            const segments: Segment[] = [];
            let pendingItems: NonNullable<typeof r.items> = [];
            const flushItems = () => {
              if (pendingItems.length > 0) {
                segments.push({ type: "items", items: pendingItems });
                pendingItems = [];
              }
            };
            for (const item of r.items ?? []) {
              if (item.kind === "question") {
                const req = requestById.get(item.id);
                if (req) {
                  anchoredRequestIds.add(req.id);
                  flushItems();
                  segments.push({ type: "request", request: req });
                }
                continue;
              }
              pendingItems.push(item);
            }
            flushItems();
            const unanchoredRequests = requests.filter(
              (q) => !anchoredRequestIds.has(q.id),
            );
            const isResolvedQuestion = (q: (typeof requests)[number]) =>
              q.status !== "pending" &&
              q.type === "question" &&
              (q.questions?.length ?? 0) > 0;
            const unanchoredResolvedQuestions =
              unanchoredRequests.filter(isResolvedQuestion);
            const unanchoredTrailingRequests = unanchoredRequests.filter(
              (q) => !isResolvedQuestion(q),
            );
            const renderRequestCard = (q: (typeof requests)[number]) => (
              <Card
                key={q.id}
                q={q}
                disabled={
                  !canSend ||
                  awaitingNotice ||
                  (q.id === target && query.isFetching)
                }
                onAnswer={(answer) =>
                  void enqueue({
                    kind: answer === "allow_run" ? "allow_run" : "answer",
                    deviceId: device.id,
                    chatId: chat,
                    runId: r.id,
                    requestId: q.id,
                    answer: answer === "allow_run" ? undefined : answer,
                  })
                }
                onCancelTimeout={() =>
                  void enqueue({
                    kind: "cancel_request_timeout",
                    deviceId: device.id,
                    chatId: chat,
                    runId: r.id,
                    requestId: q.id,
                  })
                }
              />
            );
            const isActive = [
              "starting",
              "running",
              "waiting_user",
              "unknown",
            ].includes(r.status ?? "");
            return (
              <section
                className="run-content"
                key={r.id}
                id={"hub-record-" + r.id}
              >
                {/* User Message (Lever Desktop muted neutral bubble) */}
                {r.text && (
                  <Message align="end" className="user-message">
                    <MessageContent>
                      <Bubble align="end" variant="muted">
                        <BubbleContent className="whitespace-pre-wrap">
                          {r.text}
                        </BubbleContent>
                      </Bubble>
                    </MessageContent>
                  </Message>
                )}

                {/* Agent Response (Lever Desktop borderless prose + author header) */}
                {(segments.length > 0 ||
                  r.error ||
                  r.files?.length ||
                  requests.length > 0 ||
                  isActive) && (
                  <div className="flex min-w-0 flex-col gap-2.5">
                    <div className="agent-author flex items-center gap-2 text-xs text-muted-foreground">
                      <HubAgentAvatar
                        id={resolvedAgentId || device.id}
                        name={agentName}
                        avatar={agentRecord?.avatar}
                        avatarSpec={agentRecord?.avatarSpec}
                        size="xs"
                      />
                      <span className="font-medium text-foreground">
                        {agentName}
                      </span>
                      {r.status && (
                        <Badge
                          variant={
                            r.status === "waiting_user" ||
                            r.status === "running"
                              ? "secondary"
                              : "outline"
                          }
                          className="h-4 px-1.5 text-[10px]"
                        >
                          {label(r.status)}
                        </Badge>
                      )}
                    </div>

                    <div className="message-body">
                      {unanchoredResolvedQuestions.map(renderRequestCard)}

                      {segments.map((seg, segIndex) =>
                        seg.type === "request" ? (
                          renderRequestCard(seg.request)
                        ) : (
                          <div
                            key={`seg-${segIndex}`}
                            className="flex flex-col gap-2.5"
                          >
                            {seg.items.map((v, j) => (
                              <div
                                key={v.id + ":" + j}
                                className={
                                  v.kind === "text"
                                    ? "leading-[1.8] whitespace-pre-wrap"
                                    : "rounded-xl border border-(--surface-border) bg-(--panel-background) px-3 py-2 text-xs"
                                }
                              >
                                {v.title && (
                                  <div className="mb-0.5 font-medium text-foreground">
                                    {v.title}
                                  </div>
                                )}
                                {v.text && (
                                  <div className="whitespace-pre-wrap break-words">
                                    {v.text}
                                  </div>
                                )}
                                {v.truncated && (
                                  <span className="mt-1 inline-block text-[11px] text-muted-foreground">
                                    输出已截断
                                  </span>
                                )}
                              </div>
                            ))}
                          </div>
                        ),
                      )}

                      {r.error && (
                        <p
                          role="alert"
                          className="rounded-lg border border-destructive/25 bg-destructive/10 px-3 py-2 text-xs text-destructive"
                        >
                          {r.error}
                        </p>
                      )}

                      {!!r.files?.length && (
                        <div className="flex flex-wrap gap-1.5">
                          {r.files.map((f, i) => (
                            <span
                              key={i}
                              className="inline-flex items-center gap-1.5 rounded-md border border-(--surface-border) bg-(--panel-background) px-2 py-0.5 font-mono text-[11px]"
                            >
                              <FileDiff className="size-3 text-muted-foreground" />
                              <span>{f.name}</span>
                              <span className="text-[var(--diff-added)] tabular-nums">
                                +{f.additions}
                              </span>
                              <span className="text-[var(--diff-removed)] tabular-nums">
                                −{f.deletions}
                              </span>
                            </span>
                          ))}
                        </div>
                      )}

                      {unanchoredTrailingRequests.map(renderRequestCard)}
                    </div>

                    {isActive && (
                      <div>
                        <Button
                          type="button"
                          size="sm"
                          variant="outline"
                          disabled={
                            device.revoked ||
                            (!device.online && ws.transport.kind === "web")
                          }
                          onClick={() => {
                            if (
                              r.status !== "unknown" ||
                              confirm("已核实原执行停止？")
                            )
                              void enqueue({
                                kind:
                                  r.status === "unknown"
                                    ? "resolve_unknown"
                                    : "stop",
                                deviceId: device.id,
                                chatId: chat,
                                runId: r.id,
                              });
                          }}
                        >
                          <Square data-icon="inline-start" />
                          {r.status === "unknown"
                            ? "确认执行已停止"
                            : "停止执行"}
                        </Button>
                      </div>
                    )}
                  </div>
                )}
              </section>
            );
          })}

          {current?.queuePaused && (
            <div className="flex justify-center">
              <Button
                type="button"
                size="sm"
                onClick={() =>
                  void enqueue({
                    kind: "resume_queue",
                    deviceId: device.id,
                    chatId: chat,
                    sessionId: current.id,
                  })
                }
              >
                恢复队列
              </Button>
            </div>
          )}
        </div>
      </div>

      {/* Desktop-aligned Composer */}
      <form
        className="hub-composer-dock"
        onSubmit={(e) => {
          e.preventDefault();
          sendDraft();
        }}
      >
        <div className="hub-composer-box">
          <Textarea
            aria-label="消息"
            placeholder={
              canSend
                ? topic
                  ? `在 ${agentName} 开启新话题…`
                  : `给 ${agentName} 发消息…`
                : "当前设备离线或不可发送"
            }
            rows={1}
            className="hub-composer-input"
            value={draft}
            onChange={(e) => {
              setDraft(e.target.value);
              saveLocal(draftKey, e.target.value);
            }}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing || e.key !== "Enter") return;
              const wantMod = preferences.sendShortcut === "mod-enter";
              if (wantMod ? e.metaKey || e.ctrlKey : !e.shiftKey && !e.altKey) {
                e.preventDefault();
                sendDraft();
              }
            }}
          />

          <div className="hub-composer-bar">
            <div className="hub-composer-tools">
              {chat && (
                <Button
                  type="button"
                  size="sm"
                  variant={topic ? "secondary" : "ghost"}
                  aria-pressed={topic}
                  className="h-7 gap-1 px-2 text-xs font-normal"
                  onClick={() => {
                    setTopic((v) => !v);
                    setGroup("");
                  }}
                >
                  <MessagesCircle className="size-3.5" />
                  新建 Topic
                </Button>
              )}
              {(!chat || topic) && !!agentRecord?.groups?.length && (
                <select
                  aria-label="目录组"
                  className="hub-mini-select"
                  value={group}
                  onChange={(e) => setGroup(e.target.value)}
                >
                  <option value="">默认目录组</option>
                  {agentRecord.groups.map((g) => (
                    <option key={g.id} value={g.id}>
                      {g.name}
                    </option>
                  ))}
                </select>
              )}
              {canSteer && (
                <select
                  aria-label="发送方式"
                  className="hub-mini-select"
                  value={delivery}
                  onChange={(e) => setDelivery(e.target.value)}
                >
                  <option value="queue">加入队列</option>
                  <option value="steer">引导当前回复</option>
                </select>
              )}
              {known && (
                <span
                  role="status"
                  className="px-1 text-xs text-muted-foreground"
                >
                  {label(known.receipt.status)} {known.receipt.detail}
                </span>
              )}
            </div>

            <Button
              type="submit"
              size="icon-sm"
              className="hub-composer-send"
              aria-label="发送"
              title="发送"
              disabled={!draft.trim() || !canSend}
            >
              <ArrowUp className="size-4" />
            </Button>
          </div>
        </div>
      </form>

      {/* History Chats & Topics Dialog (shadcn Dialog aligned with Desktop) */}
      <Dialog open={historyOpen} onOpenChange={setHistoryOpen}>
        <DialogContent className="dialog-surface flex max-h-[82dvh] flex-col sm:max-w-lg">
          <DialogHeader>
            <div className="flex items-center justify-between gap-3 pr-6">
              <div className="flex min-w-0 items-center gap-2.5">
                <HubAgentAvatar
                  id={resolvedAgentId || device.id}
                  name={agentName}
                  avatar={agentRecord?.avatar}
                  avatarSpec={agentRecord?.avatarSpec}
                  size="sm"
                />
                <div className="min-w-0">
                  <DialogTitle className="truncate text-base">
                    {agentName}
                  </DialogTitle>
                  <DialogDescription className="text-xs">
                    历史对话与话题 · {device.name}
                  </DialogDescription>
                </div>
              </div>
              {resolvedAgentId && agentRecord && (
                <Button
                  type="button"
                  size="sm"
                  onClick={() => {
                    setHistoryOpen(false);
                    ws.go(
                      "devices/" + device.id + "/agents/" + resolvedAgentId,
                    );
                  }}
                >
                  <MessageSquarePlus data-icon="inline-start" />
                  新对话
                </Button>
              )}
            </div>
          </DialogHeader>

          {agentChats.length > 4 && (
            <Input
              aria-label="筛选历史对话"
              placeholder="搜索历史对话或话题…"
              value={historySearch}
              onChange={(e) => setHistorySearch(e.target.value)}
            />
          )}

          <div className="-mx-1 flex-1 overflow-y-auto px-1">
            {filteredHistoryChats.length === 0 ? (
              <div className="py-10 text-center text-xs text-muted-foreground">
                暂无历史对话记录
              </div>
            ) : (
              <div className="flex flex-col gap-2">
                {filteredHistoryChats.map((c) => {
                  const topics = (sessionsByChat.get(c.id) ?? []).filter(
                    (s) => s.type === "topic",
                  );
                  const isCurrentChat = c.id === chat;
                  return (
                    <div
                      key={c.id}
                      className={cn(
                        "rounded-xl border transition-colors",
                        isCurrentChat
                          ? "border-foreground/25 bg-(--panel-background)"
                          : "border-(--surface-border) bg-background",
                      )}
                    >
                      <button
                        type="button"
                        className="flex w-full items-center justify-between gap-2 rounded-xl px-3 py-2.5 text-left outline-none hover:bg-control-hover focus-visible:bg-control-focus"
                        onClick={() => {
                          setHistoryOpen(false);
                          ws.go(
                            "devices/" +
                              device.id +
                              (c.private ? "/private/" : "/chats/") +
                              c.id,
                          );
                        }}
                      >
                        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                          <div className="flex items-center gap-1.5">
                            <span className="truncate text-[13.5px] font-medium">
                              {c.title || "未命名对话"}
                            </span>
                            {c.private && (
                              <Badge
                                variant="outline"
                                className="h-4 px-1.5 text-[10px]"
                              >
                                <Lock className="size-2.5" />
                                仅局域网
                              </Badge>
                            )}
                            {isCurrentChat && !session && (
                              <Badge
                                variant="secondary"
                                className="h-4 px-1.5 text-[10px]"
                              >
                                当前
                              </Badge>
                            )}
                          </div>
                          <span className="text-[11.5px] text-muted-foreground">
                            主会话
                            {topics.length > 0
                              ? ` · ${topics.length} 个话题`
                              : ""}
                          </span>
                        </div>
                        <span className="shrink-0 text-[11px] text-muted-foreground tabular-nums">
                          {formatChatTime(c.updatedAt || c.createdAt)}
                        </span>
                      </button>

                      {topics.length > 0 && (
                        <div className="flex flex-wrap gap-1.5 border-t border-(--surface-border) px-3 py-2">
                          {topics.map((t) => {
                            const isCurrentTopic =
                              isCurrentChat && session === t.id;
                            const isTopicUnread =
                              (t.unreadSequence ?? 0) >
                              Math.max(
                                t.readSequence ?? 0,
                                readLocal(ws.key + device.id + t.id, 0),
                              );
                            return (
                              <button
                                type="button"
                                key={t.id}
                                className={cn(
                                  "inline-flex max-w-full items-center gap-1 rounded-md border px-2 py-1 text-xs transition-colors outline-none",
                                  isCurrentTopic
                                    ? "border-foreground/30 bg-control-selected font-medium text-foreground"
                                    : "border-(--surface-border) bg-background text-muted-foreground hover:bg-control-hover hover:text-foreground",
                                )}
                                onClick={() => {
                                  setHistoryOpen(false);
                                  ws.go(
                                    "devices/" +
                                      device.id +
                                      (c.private ? "/private/" : "/chats/") +
                                      c.id +
                                      "/topics/" +
                                      t.id,
                                  );
                                }}
                              >
                                <Hash className="size-3 shrink-0 opacity-70" />
                                <span className="truncate">
                                  {t.title || "Topic"}
                                </span>
                                {isTopicUnread && !isCurrentTopic && (
                                  <span className="agent-unread" />
                                )}
                              </button>
                            );
                          })}
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
