import { useContext, useId, useMemo, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import {
  Check,
  FileText,
  MessageCircle,
  MessagesCircle,
  Plus,
} from "lucide-react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { APIError } from "@/api/client";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { ComposerContext } from "@/features/chat/ComposerContext";
import type { ConversationLinkAttrs } from "./ConversationLinkView";
import { taskNotesQuery } from "./noteQueries";
import {
  appendConversationToNote,
  createNoteWithConversation,
} from "./useTaskNote";

export type AddToNoteTarget = {
  conversation: ConversationLinkAttrs;
  canClear?: boolean;
  onClear?: () => void;
  trigger?: HTMLElement | null;
};

type Choice =
  | { kind: "note"; id: string; title: string; project?: string; linked: boolean }
  | { kind: "create"; id: "__create__"; title: string };

export default function AddToNoteDialog({
  target,
  onClose,
}: {
  target: AddToNoteTarget;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const composer = useContext(ComposerContext);
  const listId = useId();
  const asTaskId = useId();
  const clearAfterId = useId();
  const [query, setQuery] = useState("");
  const [selectedId, setSelectedId] = useState<string>("");
  const [remark, setRemark] = useState("");
  const [asTask, setAsTask] = useState(false);
  const [clearAfter, setClearAfter] = useState(false);

  const notesQuery = useQuery({
    ...taskNotesQuery,
    retry: false,
  });

  const editableNotes = useMemo(
    () =>
      [...(notesQuery.data ?? [])]
        .filter(
          (note) =>
            note.state === "active" && !note.markdown && !note.conflict,
        )
        .sort((a, b) => (b.updatedAt ?? 0) - (a.updatedAt ?? 0)),
    [notesQuery.data],
  );

  const trimmedQuery = query.trim();
  const lowerQuery = trimmedQuery.toLocaleLowerCase();
  const choices = useMemo<Choice[]>(() => {
    const matched: Choice[] = editableNotes
      .filter(
        (note) =>
          !lowerQuery ||
          note.title.toLocaleLowerCase().includes(lowerQuery) ||
          (note.project ?? "").toLocaleLowerCase().includes(lowerQuery),
      )
      .map((note) => ({
        kind: "note",
        id: note.id,
        title: note.title,
        project: note.project || undefined,
        linked: Boolean(note.sessionLinks?.includes(target.conversation.id)),
      }));
    const exactMatch =
      trimmedQuery &&
      editableNotes.some(
        (note) => note.title.trim().toLocaleLowerCase() === lowerQuery,
      );
    const titleValid =
      trimmedQuery.length > 0 && Array.from(trimmedQuery).length <= 100;
    if (titleValid && !exactMatch) {
      matched.push({
        kind: "create",
        id: "__create__",
        title: trimmedQuery,
      });
    }
    return matched;
  }, [editableNotes, lowerQuery, trimmedQuery, target.conversation.id]);

  const activeChoice =
    choices.find((choice) => choice.id === selectedId) ?? choices[0];

  const titleTooLong = Array.from(trimmedQuery).length > 100;

  const save = useMutation({
    mutationFn: async (choice: Choice) => {
      if (choice.kind === "create") {
        return createNoteWithConversation(choice.title, target.conversation, {
          remark,
          asTask,
        });
      }
      return appendConversationToNote(choice.id, target.conversation, {
        remark,
        asTask,
      });
    },
    onSuccess: (saved) => {
      if (clearAfter && target.canClear) target.onClear?.();
      toast.success(t("tasks.addedToNote", { title: saved.title }), {
        action: composer?.openReference
          ? {
              label: t("tasks.openNote"),
              onClick: () =>
                void composer.openReference?.(
                  { kind: "note", id: saved.id, name: saved.title, path: "" },
                  {},
                ),
            }
          : undefined,
      });
      onClose();
    },
  });

  const errorMessage = save.error
    ? save.error instanceof APIError &&
      save.error.code === "task_notes_unavailable"
      ? t("tasks.notesDirectoryUnavailable")
      : save.error.message
    : notesQuery.error
      ? notesQuery.error instanceof APIError &&
        notesQuery.error.code === "task_notes_unavailable"
        ? t("tasks.notesDirectoryUnavailable")
        : notesQuery.error.message
      : undefined;

  const Icon =
    target.conversation.kind === "topic" ? MessagesCircle : MessageCircle;

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !save.isPending) onClose();
      }}
    >
      <DialogContent
        className="sm:max-w-md"
        aria-describedby={undefined}
        onOpenAutoFocus={(event) => {
          event.preventDefault();
          const input = (event.currentTarget as HTMLElement).querySelector(
            "input",
          );
          input?.focus();
        }}
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          target.trigger?.focus({ preventScroll: true });
        }}
      >
        <DialogHeader>
          <DialogTitle>{t("tasks.addToNote")}</DialogTitle>
          <div className="flex min-w-0 items-center gap-1.5 pt-1 text-xs text-muted-foreground">
            <Icon className="size-3.5 shrink-0" aria-hidden="true" />
            <span className="truncate" title={target.conversation.label}>
              {target.conversation.label}
            </span>
          </div>
        </DialogHeader>
        <form
          className="grid gap-3"
          onSubmit={(event) => {
            event.preventDefault();
            if (activeChoice && !save.isPending && !notesQuery.error) {
              save.mutate(activeChoice);
            }
          }}
        >
          <Input
            aria-label={t("tasks.searchOrCreateNote")}
            aria-controls={listId}
            aria-activedescendant={
              activeChoice ? `${listId}-${activeChoice.id}` : undefined
            }
            placeholder={t("tasks.searchOrCreateNote")}
            value={query}
            onChange={(event) => {
              setQuery(event.target.value);
              save.reset();
            }}
            onKeyDown={(event) => {
              if (!choices.length) return;
              if (event.key === "ArrowDown" || event.key === "ArrowUp") {
                event.preventDefault();
                const current = Math.max(
                  0,
                  choices.findIndex((item) => item.id === activeChoice?.id),
                );
                const step = event.key === "ArrowDown" ? 1 : -1;
                const next = (current + choices.length + step) % choices.length;
                setSelectedId(choices[next].id);
              }
            }}
          />
          <div
            id={listId}
            role="listbox"
            aria-label={t("tasks.notes")}
            className="flex max-h-52 flex-col gap-0.5 overflow-y-auto rounded-md border p-1"
          >
            {notesQuery.isPending ? (
              <p className="px-2 py-4 text-center text-xs text-muted-foreground">
                {t("common.loading")}
              </p>
            ) : choices.length ? (
              choices.map((choice) => {
                const selected = activeChoice?.id === choice.id;
                return (
                  <Button
                    key={choice.id}
                    id={`${listId}-${choice.id}`}
                    type="button"
                    variant="ghost"
                    size="sm"
                    role="option"
                    aria-selected={selected}
                    className="h-auto w-full justify-between gap-2 px-2 py-1.5 font-normal data-[selected=true]:bg-[var(--control-selected)]"
                    data-selected={selected || undefined}
                    onClick={() => setSelectedId(choice.id)}
                  >
                    <span className="flex min-w-0 items-center gap-2">
                      {choice.kind === "create" ? (
                        <Plus
                          className="size-3.5 shrink-0 text-muted-foreground"
                          aria-hidden="true"
                        />
                      ) : (
                        <FileText
                          className="size-3.5 shrink-0 text-muted-foreground"
                          aria-hidden="true"
                        />
                      )}
                      <span className="min-w-0 truncate">
                        {choice.kind === "create"
                          ? t("tasks.createNoteWithTitle", {
                              title: choice.title,
                            })
                          : choice.title}
                      </span>
                      {choice.kind === "note" && choice.project && (
                        <span className="shrink-0 text-xs text-muted-foreground">
                          {choice.project}
                        </span>
                      )}
                    </span>
                    <span className="flex shrink-0 items-center gap-1.5">
                      {choice.kind === "note" && choice.linked && (
                        <Badge
                          variant="outline"
                          className="h-5 px-1.5 text-[11px] font-normal text-muted-foreground"
                        >
                          {t("tasks.alreadyInNote")}
                        </Badge>
                      )}
                      {selected && (
                        <Check
                          className="size-3.5 text-foreground"
                          aria-hidden="true"
                        />
                      )}
                    </span>
                  </Button>
                );
              })
            ) : (
              <p className="px-2 py-4 text-center text-xs text-muted-foreground">
                {titleTooLong
                  ? t("tasks.noteTitleTooLong")
                  : t("tasks.noEditableNotes")}
              </p>
            )}
          </div>

          <Input
            aria-label={t("tasks.noteLinkRemark")}
            placeholder={t("tasks.noteLinkRemarkPlaceholder")}
            value={remark}
            onChange={(event) => setRemark(event.target.value)}
          />

          <div className="grid gap-2.5 pt-0.5">
            <div className="flex items-center justify-between gap-3">
              <Label
                htmlFor={asTaskId}
                className="cursor-pointer text-[13px] font-normal"
              >
                {t("tasks.addAsTask")}
              </Label>
              <Switch
                id={asTaskId}
                checked={asTask}
                onCheckedChange={setAsTask}
              />
            </div>
            {target.canClear && target.onClear && (
              <div className="flex items-center justify-between gap-3">
                <Label
                  htmlFor={clearAfterId}
                  className="cursor-pointer text-[13px] font-normal"
                >
                  {t("tasks.clearAfterAddToNote")}
                </Label>
                <Switch
                  id={clearAfterId}
                  checked={clearAfter}
                  onCheckedChange={setClearAfter}
                />
              </div>
            )}
          </div>

          {errorMessage && (
            <p role="alert" className="text-xs text-destructive">
              {errorMessage}
            </p>
          )}

          <DialogFooter>
            <Button
              type="button"
              variant="ghost"
              disabled={save.isPending}
              onClick={onClose}
            >
              {t("common.cancel")}
            </Button>
            <Button
              type="submit"
              disabled={!activeChoice || save.isPending || !!notesQuery.error}
            >
              {t("tasks.addToNoteConfirm")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
