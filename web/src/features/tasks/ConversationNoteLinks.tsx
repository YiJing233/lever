import { useContext, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { NotebookPen } from "lucide-react";
import { useTranslation } from "react-i18next";
import type { TaskNoteSummary } from "@/api/types.gen";
import { Button } from "@/components/ui/button";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import { ComposerContext } from "@/features/chat/ComposerContext";
import { notesLinkingSession } from "./noteConversationLink";
import { taskNotesQuery } from "./noteQueries";

const maxVisibleNoteLinks = 2;

export function useLinkedNotes(
  sessionId: string | undefined,
  enabled: boolean,
): TaskNoteSummary[] {
  const notes = useQuery({
    ...taskNotesQuery,
    enabled: enabled && Boolean(sessionId),
    subscribed: enabled,
    retry: false,
  });
  return useMemo(
    () => notesLinkingSession(notes.data, sessionId),
    [notes.data, sessionId],
  );
}

export function ConversationNoteLinks({
  notes,
}: {
  notes: readonly TaskNoteSummary[];
}) {
  const { t } = useTranslation();
  const composer = useContext(ComposerContext);
  const [moreOpen, setMoreOpen] = useState(false);

  if (!notes.length || !composer?.openReference) return null;

  const openNote = (note: TaskNoteSummary) => {
    setMoreOpen(false);
    void composer.openReference?.(
      { kind: "note", id: note.id, name: note.title, path: "" },
      {},
    );
  };

  const visible = notes.slice(0, maxVisibleNoteLinks);
  const overflow = notes.slice(maxVisibleNoteLinks);

  return (
    <nav
      className="flex min-w-0 flex-wrap items-center gap-1"
      aria-label={t("tasks.linkedNotes")}
    >
      <NotebookPen
        className="size-3.5 shrink-0 text-muted-foreground"
        aria-hidden="true"
      />
      {visible.map((note) => (
        <Button
          key={note.id}
          type="button"
          variant="ghost"
          size="xs"
          className="h-6 max-w-44 px-1.5 text-xs font-normal text-muted-foreground hover:text-foreground"
          title={t("tasks.openLinkedNote", { title: note.title })}
          onClick={() => openNote(note)}
        >
          <span className="truncate">{note.title}</span>
        </Button>
      ))}
      {overflow.length > 0 && (
        <Popover open={moreOpen} onOpenChange={setMoreOpen}>
          <PopoverTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              size="xs"
              className="h-6 px-1.5 text-xs font-normal text-muted-foreground hover:text-foreground tabular-nums"
              aria-label={t("tasks.moreLinkedNotes", {
                count: overflow.length,
              })}
            >
              +{overflow.length}
            </Button>
          </PopoverTrigger>
          <PopoverContent
            align="start"
            sideOffset={4}
            className="flex w-56 max-w-[calc(100vw-24px)] flex-col gap-0.5 p-1"
          >
            {overflow.map((note) => (
              <Button
                key={note.id}
                type="button"
                variant="ghost"
                size="sm"
                className="w-full justify-start gap-2 font-normal"
                title={note.title}
                onClick={() => openNote(note)}
              >
                <NotebookPen
                  className="size-3.5 shrink-0 text-muted-foreground"
                  aria-hidden="true"
                />
                <span className="truncate">{note.title}</span>
              </Button>
            ))}
          </PopoverContent>
        </Popover>
      )}
    </nav>
  );
}
