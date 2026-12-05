import { useMemo, useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import {
  ArrowUpRight,
  BookmarkPlus,
  Check,
  Clock,
  FileCode2,
  Link2,
  LoaderCircle,
  Plus,
  RefreshCw,
  Trash2,
  Wrench,
  X,
} from "lucide-react";
import { toast } from "sonner";
import { api, isPeerMode, queryClient } from "@/api/client";
import type { SessionEvidence, SessionEvidenceInput } from "@/api/types.gen";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import { Textarea } from "@/components/ui/textarea";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { cn } from "@/lib/utils";

type EvidenceStatus = NonNullable<SessionEvidence["status"]>;
type EvidenceKind = NonNullable<SessionEvidence["kind"]>;

const STATUS_RANK: Record<string, number> = {
  failed: 0,
  running: 1,
  pending: 2,
  passed: 3,
  info: 4,
};

export function sortSessionEvidences(
  items: readonly SessionEvidence[] | undefined,
): SessionEvidence[] {
  if (!items?.length) return [];
  return [...items].sort((a, b) => {
    const ra = STATUS_RANK[a.status ?? "info"] ?? 4;
    const rb = STATUS_RANK[b.status ?? "info"] ?? 4;
    if (ra !== rb) return ra - rb;
    return (b.updatedAt ?? "").localeCompare(a.updatedAt ?? "");
  });
}

export function isHttpEvidenceUrl(raw?: string): boolean {
  if (!raw) return false;
  return /^https?:\/\/.+/i.test(raw.trim());
}

export function isLocalhostEvidenceUrl(raw?: string): boolean {
  if (!isHttpEvidenceUrl(raw)) return false;
  try {
    const host = new URL(raw!.trim()).hostname.toLowerCase();
    return host === "localhost" || host === "127.0.0.1" || host === "::1" || host === "[::1]";
  } catch {
    return false;
  }
}

async function invalidateSessionEvidenceQueries(
  sessionId: string,
  chatId?: string,
) {
  const tasks: Promise<unknown>[] = [
    queryClient.invalidateQueries({ queryKey: ["overview"] }),
    queryClient.invalidateQueries({ queryKey: ["agent-topics"] }),
    queryClient.invalidateQueries({ queryKey: ["session", sessionId] }),
  ];
  if (chatId) {
    tasks.push(queryClient.invalidateQueries({ queryKey: ["chat", chatId] }));
  }
  await Promise.all(tasks);
}

export async function upsertSessionEvidence(
  sessionId: string,
  chatId: string | undefined,
  input: SessionEvidenceInput,
): Promise<SessionEvidence[]> {
  const result = await api<SessionEvidence[]>(
    `/sessions/${encodeURIComponent(sessionId)}/evidences`,
    input,
    "PUT",
  );
  await invalidateSessionEvidenceQueries(sessionId, chatId);
  return result;
}

export async function removeSessionEvidence(
  sessionId: string,
  chatId: string | undefined,
  key: string,
): Promise<SessionEvidence[]> {
  const result = await api<SessionEvidence[]>(
    `/sessions/${encodeURIComponent(sessionId)}/evidences?key=${encodeURIComponent(key)}`,
    undefined,
    "DELETE",
  );
  await invalidateSessionEvidenceQueries(sessionId, chatId);
  return result;
}

function statusClass(status?: string): string {
  switch (status) {
    case "failed":
      return "is-danger";
    case "running":
    case "pending":
      return "is-attention";
    case "passed":
      return "is-positive";
    default:
      return "";
  }
}

function EvidenceIcon({
  status,
  kind,
}: {
  status?: string;
  kind?: string;
}) {
  if (status === "failed") {
    return <X className="size-2.5 shrink-0" aria-hidden="true" />;
  }
  if (status === "running") {
    return (
      <LoaderCircle
        className="size-2.5 shrink-0 animate-spin motion-reduce:animate-none"
        aria-hidden="true"
      />
    );
  }
  if (status === "pending") {
    return <Clock className="size-2.5 shrink-0" aria-hidden="true" />;
  }
  if (status === "passed" && kind === "preview") {
    return <ArrowUpRight className="size-2.5 shrink-0" aria-hidden="true" />;
  }
  if (status === "passed") {
    return <Check className="size-2.5 shrink-0" aria-hidden="true" />;
  }
  if (kind === "artifact") {
    return <FileCode2 className="size-2.5 shrink-0" aria-hidden="true" />;
  }
  if (kind === "preview" || kind === "link") {
    return <ArrowUpRight className="size-2.5 shrink-0" aria-hidden="true" />;
  }
  return <Link2 className="size-2.5 shrink-0" aria-hidden="true" />;
}

function formatUpdatedAt(raw: string | undefined, justNow: string): string {
  if (!raw) return "";
  const ms = Date.parse(raw);
  if (!Number.isFinite(ms)) return "";
  const diffSec = Math.max(0, Math.round((Date.now() - ms) / 1000));
  if (diffSec < 60) return justNow;
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}m`;
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}h`;
  return `${Math.floor(diffSec / 86400)}d`;
}

function EvidenceDetailBody({
  item,
  sessionId,
  chatId,
  readOnly,
  onFillPrompt,
  onOpenPath,
  onClose,
}: {
  item: SessionEvidence;
  sessionId: string;
  chatId?: string;
  readOnly?: boolean;
  onFillPrompt?: (text: string) => void;
  onOpenPath?: (path: string) => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const [removing, setRemoving] = useState(false);
  const status = item.status ?? "info";
  const httpUrl = isHttpEvidenceUrl(item.url);
  const remoteLocalhost = isPeerMode() && isLocalhostEvidenceUrl(item.url);
  const age = formatUpdatedAt(item.updatedAt, t("chat.evidence.justNow"));

  const handleRemove = async () => {
    setRemoving(true);
    try {
      await removeSessionEvidence(sessionId, chatId, item.key);
      onClose();
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
    } finally {
      setRemoving(false);
    }
  };

  const handleFix = () => {
    const lines = [
      t("chat.evidence.fixPromptHead", { label: item.label }),
      ...(item.summary ? [`- ${item.summary}`] : []),
      ...(item.url ? [`- ${item.url}`] : []),
    ];
    onFillPrompt?.(lines.join("\n"));
    onClose();
  };

  const handleRecheck = () => {
    const lines = [
      t("chat.evidence.recheckPrompt", { label: item.label, key: item.key }),
      ...(item.url ? [`- ${item.url}`] : []),
    ];
    onFillPrompt?.(lines.join("\n"));
    onClose();
  };

  return (
    <div className="flex flex-col gap-2.5 text-xs">
      <div className="flex items-center justify-between gap-2">
        <span
          className={cn(
            "topic-meta-tag max-w-48 font-medium",
            statusClass(status),
          )}
        >
          <EvidenceIcon status={status} kind={item.kind} />
          <span className="truncate">{item.label}</span>
        </span>
        <span className="shrink-0 text-[11px] text-muted-foreground tabular-nums">
          {t(`chat.evidence.status.${status}`, { defaultValue: status })}
          {age ? ` · ${age}` : ""}
        </span>
      </div>

      {item.summary && (
        <div className="max-h-36 overflow-y-auto whitespace-pre-wrap break-words rounded-md border border-border bg-muted/50 px-2.5 py-2 text-[11.5px] leading-relaxed text-foreground">
          {item.summary}
        </div>
      )}

      {remoteLocalhost && (
        <div className="rounded-md border border-(--status-attention)/30 bg-(--status-attention)/10 px-2.5 py-1.5 text-[11px] leading-snug text-(--status-attention)">
          {t("chat.evidence.remoteLocalhostNotice")}
        </div>
      )}

      <div className="flex items-center justify-between gap-2 text-[11px] text-muted-foreground">
        <span className="min-w-0 truncate">
          {item.source ? (
            <span className="mr-1.5 rounded bg-muted px-1 py-0.5 font-mono text-[10px]">
              {item.source}
            </span>
          ) : null}
          <span className="font-mono text-[10.5px] opacity-80">{item.key}</span>
        </span>
        {!readOnly && (
          <Button
            type="button"
            variant="ghost"
            size="xs"
            disabled={removing}
            className="h-5 px-1.5 text-[11px] text-muted-foreground hover:text-destructive"
            onClick={() => void handleRemove()}
          >
            <Trash2 className="size-3" />
            <span>{t("chat.evidence.unpin")}</span>
          </Button>
        )}
      </div>

      {(item.url || (!readOnly && onFillPrompt)) && (
        <div className="flex flex-wrap items-center gap-1.5 border-t border-border pt-2">
          {status === "failed" && !readOnly && onFillPrompt && (
            <Button
              type="button"
              size="xs"
              className="h-6 px-2 text-[11px]"
              onClick={handleFix}
            >
              <Wrench className="size-3" />
              <span>{t("chat.evidence.sendFix")}</span>
            </Button>
          )}
          {httpUrl && item.url && (
            <Button
              asChild
              variant="outline"
              size="xs"
              className="h-6 px-2 text-[11px]"
            >
              <a
                href={item.url}
                target="_blank"
                rel="noopener noreferrer"
                onClick={onClose}
              >
                <ArrowUpRight className="size-3" />
                <span>{t("chat.evidence.openLink")}</span>
              </a>
            </Button>
          )}
          {!httpUrl && item.url && onOpenPath && (
            <Button
              type="button"
              variant="outline"
              size="xs"
              className="h-6 px-2 text-[11px]"
              onClick={() => {
                onOpenPath(item.url!);
                onClose();
              }}
            >
              <FileCode2 className="size-3" />
              <span>{t("chat.evidence.openFile")}</span>
            </Button>
          )}
          {!readOnly && onFillPrompt && (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              className="h-6 px-2 text-[11px] text-muted-foreground"
              onClick={handleRecheck}
            >
              <RefreshCw className="size-3" />
              <span>{t("chat.evidence.recheck")}</span>
            </Button>
          )}
        </div>
      )}
    </div>
  );
}

function EvidencePill({
  item,
  sessionId,
  chatId,
  readOnly,
  onFillPrompt,
  onOpenPath,
}: {
  item: SessionEvidence;
  sessionId: string;
  chatId?: string;
  readOnly?: boolean;
  onFillPrompt?: (text: string) => void;
  onOpenPath?: (path: string) => void;
}) {
  const [open, setOpen] = useState(false);
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button
          type="button"
          className={cn(
            "topic-meta-tag is-interactive",
            statusClass(item.status),
          )}
          title={item.summary ? `${item.label} · ${item.summary}` : item.label}
          onClick={(e) => e.stopPropagation()}
        >
          <EvidenceIcon status={item.status} kind={item.kind} />
          <span className="max-w-36 truncate">{item.label}</span>
        </button>
      </PopoverTrigger>
      <PopoverContent
        align="start"
        sideOffset={6}
        className="w-76 p-3"
        onClick={(e) => e.stopPropagation()}
      >
        <EvidenceDetailBody
          item={item}
          sessionId={sessionId}
          chatId={chatId}
          readOnly={readOnly}
          onFillPrompt={onFillPrompt}
          onOpenPath={onOpenPath}
          onClose={() => setOpen(false)}
        />
      </PopoverContent>
    </Popover>
  );
}

export function SessionEvidencePills({
  evidences,
  sessionId,
  chatId,
  maxVisible = 3,
  readOnly,
  onFillPrompt,
  onOpenPath,
}: {
  evidences?: readonly SessionEvidence[];
  sessionId: string;
  chatId?: string;
  maxVisible?: number;
  readOnly?: boolean;
  onFillPrompt?: (text: string) => void;
  onOpenPath?: (path: string) => void;
}) {
  const { t } = useTranslation();
  const [overflowOpen, setOverflowOpen] = useState(false);
  const [selectedKey, setSelectedKey] = useState<string>();
  const sorted = useMemo(() => sortSessionEvidences(evidences), [evidences]);
  if (sorted.length === 0) return null;

  const visible =
    maxVisible > 0 ? sorted.slice(0, maxVisible) : sorted;
  const hiddenCount = sorted.length - visible.length;
  const selectedItem =
    sorted.find((item) => item.key === selectedKey) ?? sorted[visible.length];

  return (
    <>
      {visible.map((item) => (
        <EvidencePill
          key={item.key}
          item={item}
          sessionId={sessionId}
          chatId={chatId}
          readOnly={readOnly}
          onFillPrompt={onFillPrompt}
          onOpenPath={onOpenPath}
        />
      ))}
      {hiddenCount > 0 && (
        <Popover
          open={overflowOpen}
          onOpenChange={(next) => {
            setOverflowOpen(next);
            if (!next) setSelectedKey(undefined);
          }}
        >
          <PopoverTrigger asChild>
            <button
              type="button"
              className="topic-meta-tag is-interactive tabular-nums"
              title={t("chat.evidence.more", { count: hiddenCount })}
              onClick={(e) => e.stopPropagation()}
            >
              +{hiddenCount}
            </button>
          </PopoverTrigger>
          <PopoverContent
            align="start"
            sideOffset={6}
            className="w-80 p-3"
            onClick={(e) => e.stopPropagation()}
          >
            <div className="mb-2.5 flex flex-wrap gap-1.5 border-b border-border pb-2">
              {sorted.map((item) => (
                <button
                  key={item.key}
                  type="button"
                  className={cn(
                    "topic-meta-tag is-interactive",
                    statusClass(item.status),
                    selectedItem?.key === item.key && "border-foreground/45",
                  )}
                  onClick={() => setSelectedKey(item.key)}
                >
                  <EvidenceIcon status={item.status} kind={item.kind} />
                  <span className="max-w-32 truncate">{item.label}</span>
                </button>
              ))}
            </div>
            {selectedItem && (
              <EvidenceDetailBody
                item={selectedItem}
                sessionId={sessionId}
                chatId={chatId}
                readOnly={readOnly}
                onFillPrompt={onFillPrompt}
                onOpenPath={onOpenPath}
                onClose={() => setOverflowOpen(false)}
              />
            )}
          </PopoverContent>
        </Popover>
      )}
    </>
  );
}

export function PinEvidencePopover({
  sessionId,
  chatId,
  trigger,
  align = "end",
}: {
  sessionId: string;
  chatId?: string;
  trigger?: ReactNode;
  align?: "start" | "center" | "end";
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [label, setLabel] = useState("");
  const [url, setUrl] = useState("");
  const [kind, setKind] = useState<EvidenceKind>("link");
  const [status, setStatus] = useState<EvidenceStatus>("info");
  const [summary, setSummary] = useState("");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  const reset = () => {
    setLabel("");
    setUrl("");
    setKind("link");
    setStatus("info");
    setSummary("");
    setError("");
  };

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault();
    const trimmedLabel = label.trim();
    if (!trimmedLabel) {
      setError(t("chat.evidence.labelRequired"));
      return;
    }
    setSaving(true);
    setError("");
    try {
      await upsertSessionEvidence(sessionId, chatId, {
        label: trimmedLabel,
        url: url.trim() || undefined,
        kind,
        status,
        summary: summary.trim() || undefined,
      });
      reset();
      setOpen(false);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) setError("");
      }}
    >
      <PopoverTrigger asChild>
        {trigger ?? (
          <button
            type="button"
            className="topic-meta-tag is-interactive"
            title={t("chat.evidence.pinTitle")}
            aria-label={t("chat.evidence.pinTitle")}
          >
            <Plus className="size-2.5 shrink-0" aria-hidden="true" />
            <span>{t("chat.evidence.pinButton")}</span>
          </button>
        )}
      </PopoverTrigger>
      <PopoverContent align={align} sideOffset={6} className="w-80 p-3">
        <form onSubmit={(e) => void handleSubmit(e)} className="flex flex-col gap-2.5">
          <div className="flex items-center gap-1.5 text-xs font-medium text-foreground">
            <BookmarkPlus className="size-3.5 text-muted-foreground" />
            <span>{t("chat.evidence.pinTitle")}</span>
          </div>

          <Input
            value={label}
            onChange={(e) => setLabel(e.target.value)}
            placeholder={t("chat.evidence.labelPlaceholder")}
            maxLength={80}
            autoFocus
            className="h-8 text-xs"
          />

          <Input
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            placeholder={t("chat.evidence.urlPlaceholder")}
            className="h-8 font-mono text-xs"
          />

          <div className="flex flex-col gap-1.5">
            <span className="text-[11px] text-muted-foreground">
              {t("chat.evidence.statusLabel")}
            </span>
            <ToggleGroup
              type="single"
              size="sm"
              variant="outline"
              value={status}
              onValueChange={(next) => {
                if (next) setStatus(next as EvidenceStatus);
              }}
              className="w-full"
            >
              {(["info", "running", "passed", "failed"] as const).map((item) => (
                <ToggleGroupItem
                  key={item}
                  value={item}
                  className="h-6 flex-1 px-1.5 text-[11px]"
                >
                  {t(`chat.evidence.status.${item}`)}
                </ToggleGroupItem>
              ))}
            </ToggleGroup>
          </div>

          <div className="flex flex-col gap-1.5">
            <span className="text-[11px] text-muted-foreground">
              {t("chat.evidence.kindLabel")}
            </span>
            <ToggleGroup
              type="single"
              size="sm"
              variant="outline"
              value={kind}
              onValueChange={(next) => {
                if (next) setKind(next as EvidenceKind);
              }}
              className="w-full"
            >
              {(["link", "preview", "check", "artifact"] as const).map((item) => (
                <ToggleGroupItem
                  key={item}
                  value={item}
                  className="h-6 flex-1 px-1.5 text-[11px]"
                >
                  {t(`chat.evidence.kind.${item}`)}
                </ToggleGroupItem>
              ))}
            </ToggleGroup>
          </div>

          <Textarea
            value={summary}
            onChange={(e) => setSummary(e.target.value)}
            placeholder={t("chat.evidence.summaryPlaceholder")}
            rows={2}
            maxLength={1000}
            className="min-h-14 resize-none text-xs"
          />

          {error && (
            <p className="text-[11px] text-destructive" role="alert">
              {error}
            </p>
          )}

          <div className="flex items-center justify-end gap-1.5 pt-0.5">
            <Button
              type="button"
              variant="ghost"
              size="xs"
              onClick={() => setOpen(false)}
            >
              {t("common.cancel")}
            </Button>
            <Button type="submit" size="xs" disabled={saving || !label.trim()}>
              {saving ? t("common.saving") : t("chat.evidence.save")}
            </Button>
          </div>
        </form>
      </PopoverContent>
    </Popover>
  );
}
