// The iOS app edits notes with the desktop editor schema in a local web view.
// The app owns saving, sync, sheets and the floating toolbar; this page renders
// the scrollable header (title + project) and the TipTap document with inline task controls.
import "@/i18n";
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import ReactDOM from "react-dom/client";
import { useTranslation } from "react-i18next";
import type { JSONContent } from "@tiptap/core";
import { EditorContent, useEditor, type Editor } from "@tiptap/react";
import { active } from "@/api/client";
import type {
  Agent,
  Avatar,
  NoteHandover,
  TaskExecution,
  TaskWorkflow,
} from "@/api/types.gen";
import { NoteAgentsContext } from "@/features/tasks/AgentMentionView";
import type { NoteAsset } from "@/features/tasks/noteAsset";
import {
  agentMentionContent,
  noteTaskIndex,
  setTaskMarker,
  taskImages,
  taskNoteExtensions,
  taskPrompt,
  taskStatus,
} from "@/features/tasks/taskDocument";
import {
  emptyTaskAttrs,
  hasTaskCheckbox,
  isolateNoteEdit,
  noteBlockType,
  type NoteBlockType,
} from "@/features/tasks/taskEditing";
import { useTaskControls, type TaskLine } from "@/features/tasks/useTaskControls";
import { taskDispatchAgent } from "@/features/tasks/useTaskDispatch";
import "@/index.css";
import "@/features/tasks/tasks.css";
import "@/features/tasks/noteBoard.css";
import "./mobile-note.css";

// Custom WKURLSchemeHandler (`lever-note://`) runs in a non-secure context where
// WebKit omits `crypto.randomUUID` and `navigator.clipboard`.
if (typeof crypto !== "undefined" && typeof crypto.randomUUID !== "function") {
  crypto.randomUUID = () => {
    const bytes = new Uint8Array(16);
    crypto.getRandomValues(bytes);
    bytes[6] = (bytes[6] & 0x0f) | 0x40;
    bytes[8] = (bytes[8] & 0x3f) | 0x80;
    const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join(
      "",
    );
    return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
  };
}

const post = (message: unknown) =>
  window.webkit?.messageHandlers.leverNote.postMessage(message);

if (typeof navigator !== "undefined" && !navigator.clipboard) {
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: {
      writeText: async (text: string) => {
        post({ type: "copy", text });
      },
    },
  });
}

type MobileAgent = Pick<Agent, "id" | "name"> & {
  avatar?: Avatar;
  archived?: boolean;
};

type Load = {
  id: string;
  title?: string;
  project?: string;
  content: JSONContent;
  agents: MobileAgent[];
  executions?: TaskExecution[];
  workflows?: TaskWorkflow[];
  handover?: NoteHandover;
  editable: boolean;
  dark: boolean;
};

type SyncMeta = {
  title?: string;
  project?: string;
  editable?: boolean;
  dark?: boolean;
  agents?: MobileAgent[];
  executions?: TaskExecution[];
  workflows?: TaskWorkflow[];
  handover?: NoteHandover;
};

type Command =
  | { name: "mark"; mark: "bold" | "italic" | "strike" | "code" | "underline" }
  | { name: "block"; block: NoteBlockType }
  | { name: "undo" | "redo" | "blur" }
  | { name: "agent"; agent: Pick<Agent, "id" | "name"> }
  | { name: "asset"; asset: NoteAsset };

type FocusTarget = "none" | "meta" | "editor";

declare global {
  interface Window {
    leverNote: {
      load(note: Load): void;
      sync(meta: SyncMeta): void;
      replace(content: JSONContent): void;
      command(command: Command): void;
      flush(): void;
    };
    webkit?: {
      messageHandlers: { leverNote: { postMessage(message: unknown): void } };
    };
  }
}

function toggleTaskCheckboxesOff(editor: Editor): boolean {
  const { state, view } = editor;
  const { from, to } = state.selection;
  const targets: { pos: number; attrs: Record<string, unknown> }[] = [];
  let allTasks = true;
  state.doc.nodesBetween(from, to, (node, pos) => {
    if (!node.isTextblock) return;
    if (from !== to && to === pos + 1) return false;
    if (
      node.type.name !== "paragraph" ||
      !hasTaskCheckbox(node) ||
      node.attrs.issue
    ) {
      allTasks = false;
      return false;
    }
    targets.push({ pos, attrs: node.attrs });
    return false;
  });
  if (!allTasks || targets.length === 0) return false;
  const tr = state.tr;
  for (const item of targets) {
    tr.setNodeMarkup(item.pos, undefined, {
      ...item.attrs,
      ...emptyTaskAttrs,
    });
  }
  isolateNoteEdit(tr);
  view.dispatch(tr);
  return true;
}

function NoteEditor({
  note,
  onMetaEdited,
}: {
  note: Load;
  onMetaEdited: (title: string, project: string) => void;
}) {
  const { t } = useTranslation();
  const [title, setTitle] = useState(note.title ?? "");
  const [project, setProject] = useState(note.project ?? "");
  const [selectionState, setSelectionState] = useState<{
    revision?: object;
    pos: number | undefined;
  }>({ pos: undefined });

  const titleRef = useRef<HTMLTextAreaElement>(null);
  const headerAnchorRef = useRef<HTMLDivElement>(null);
  const titleComposing = useRef(false);
  const projectComposing = useRef(false);
  const editorComposing = useRef(false);
  const changeTimer = useRef<ReturnType<typeof setTimeout> | undefined>(
    undefined,
  );
  const dirtyContent = useRef(false);
  const lastStateSig = useRef("");
  const lastFocusTarget = useRef<FocusTarget>("none");
  const focusTimer = useRef<ReturnType<typeof setTimeout> | undefined>(
    undefined,
  );

  // Sync external title / project updates when user isn't actively editing that input.
  useEffect(() => {
    if (
      note.title !== undefined &&
      document.activeElement !== titleRef.current
    ) {
      setTitle(note.title);
    }
  }, [note.title]);

  useEffect(() => {
    if (note.project !== undefined) {
      const activeEl = document.activeElement;
      if (!activeEl?.classList.contains("mobile-note-project-input")) {
        setProject(note.project);
      }
    }
  }, [note.project]);

  const resizeTitle = useCallback(() => {
    const el = titleRef.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.max(34, el.scrollHeight)}px`;
  }, []);

  useLayoutEffect(() => {
    resizeTitle();
  }, [title, resizeTitle]);

  useEffect(() => {
    window.addEventListener("resize", resizeTitle);
    return () => window.removeEventListener("resize", resizeTitle);
  }, [resizeTitle]);

  // Tell native navigation header whether the inline document title has scrolled out of view.
  useEffect(() => {
    const target = headerAnchorRef.current;
    if (!target) return;
    let lastScrolled: boolean | undefined;
    const observer = new IntersectionObserver(
      ([entry]) => {
        const scrolled = !entry.isIntersecting;
        if (scrolled !== lastScrolled) {
          lastScrolled = scrolled;
          post({ type: "titleScrolled", scrolled });
        }
      },
      { rootMargin: "-52px 0px 0px 0px", threshold: 0 },
    );
    observer.observe(target);
    return () => observer.disconnect();
  }, []);

  const reportFocus = useCallback((next: FocusTarget) => {
    clearTimeout(focusTimer.current);
    if (next === "none") {
      focusTimer.current = setTimeout(() => {
        const activeEl = document.activeElement;
        let resolved: FocusTarget = "none";
        if (activeEl?.closest(".ProseMirror")) {
          resolved = "editor";
        } else if (activeEl?.closest(".mobile-note-doc-header")) {
          resolved = "meta";
        }
        if (lastFocusTarget.current !== resolved) {
          lastFocusTarget.current = resolved;
          post({ type: "focus", target: resolved });
        }
      }, 45);
      return;
    }
    if (lastFocusTarget.current !== next) {
      lastFocusTarget.current = next;
      post({ type: "focus", target: next });
    }
  }, []);

  const extensions = useMemo(() => taskNoteExtensions(note.id), [note.id]);
  const agentList = useMemo(
    () =>
      note.agents.map(
        (agent) =>
          ({
            ...agent,
            archived: agent.archived ?? false,
          }) as Agent,
      ),
    [note.agents],
  );
  const agentsMap = useMemo(
    () => new Map(agentList.map((agent) => [agent.id, agent])),
    [agentList],
  );
  const availableAgents = useMemo(
    () => agentList.filter((a) => !a.archived),
    [agentList],
  );
  const executionsMap = useMemo(
    () => new Map((note.executions ?? []).map((ex) => [ex.taskId, ex])),
    [note.executions],
  );
  const workflowsMap = useMemo(
    () => new Map((note.workflows ?? []).map((wf) => [wf.taskId, wf])),
    [note.workflows],
  );

  const emitState = useCallback((ed: Editor) => {
    const marks = (
      ["bold", "italic", "strike", "code", "underline"] as const
    ).filter((mark) => ed.isActive(mark));
    const block = String(noteBlockType(ed.state.selection.$from));
    const canUndo = ed.can().undo();
    const canRedo = ed.can().redo();
    const sig = `${marks.join(",")}|${block}|${canUndo}|${canRedo}`;
    if (sig !== lastStateSig.current) {
      lastStateSig.current = sig;
      post({ type: "state", marks, block, canUndo, canRedo });
    }
    const { $from } = ed.state.selection;
    const rev = noteTaskIndex.getState(ed.state)?.revision;
    const pos =
      $from.parent.type.name === "paragraph" &&
      (!$from.parent.content.size ||
        $from.parent.attrs.taskId ||
        $from.node(-1).type.name === "listItem")
        ? $from.before()
        : undefined;
    setSelectionState((cur) =>
      cur.revision === rev && cur.pos === pos ? cur : { revision: rev, pos },
    );
  }, []);

  const flushEditorContent = useCallback((ed: Editor | null) => {
    clearTimeout(changeTimer.current);
    changeTimer.current = undefined;
    if (!ed || ed.isDestroyed || !dirtyContent.current) return;
    dirtyContent.current = false;
    post({ type: "change", content: ed.getJSON() });
  }, []);

  const scheduleContentPost = useCallback(
    (ed: Editor) => {
      dirtyContent.current = true;
      if (editorComposing.current || ed.view.composing) return;
      clearTimeout(changeTimer.current);
      changeTimer.current = setTimeout(() => {
        flushEditorContent(ed);
      }, 120);
    },
    [flushEditorContent],
  );

  const editor = useEditor({
    extensions,
    content: note.content,
    editable: note.editable,
    editorProps: { attributes: { class: "task-note-prose" } },
    onUpdate: ({ editor: ed }) => {
      scheduleContentPost(ed);
      emitState(ed);
    },
    onSelectionUpdate: ({ editor: ed }) => emitState(ed),
    onTransaction: ({ editor: ed }) => emitState(ed),
    onFocus: () => reportFocus("editor"),
    onBlur: ({ editor: ed }) => {
      flushEditorContent(ed);
      reportFocus("none");
    },
  });

  useEffect(() => {
    if (!editor || editor.isDestroyed) return;
    if (editor.isEditable !== note.editable) {
      editor.setEditable(note.editable);
    }
  }, [editor, note.editable]);

  useEffect(() => {
    if (!editor) return;
    const dom = editor.view.dom;
    const onCompStart = () => {
      editorComposing.current = true;
      clearTimeout(changeTimer.current);
    };
    const onCompEnd = () => {
      editorComposing.current = false;
      if (dirtyContent.current) {
        scheduleContentPost(editor);
      }
    };
    const onClick = (event: MouseEvent) => {
      const target = event.target;
      if (!(target instanceof Element)) return;
      const noteLink = target.closest<HTMLElement>("[data-note-link]");
      if (noteLink) {
        const linkedId = noteLink.dataset.noteLink;
        if (linkedId) {
          event.preventDefault();
          event.stopPropagation();
          flushEditorContent(editor);
          post({ type: "openNote", noteId: linkedId });
        }
      }
    };
    dom.addEventListener("compositionstart", onCompStart);
    dom.addEventListener("compositionend", onCompEnd);
    dom.addEventListener("click", onClick);
    return () => {
      dom.removeEventListener("compositionstart", onCompStart);
      dom.removeEventListener("compositionend", onCompEnd);
      dom.removeEventListener("click", onClick);
    };
  }, [editor, flushEditorContent, scheduleContentPost]);

  const doc = editor?.state.doc;
  const indexed = editor ? noteTaskIndex.getState(editor.state)?.blocks : undefined;
  const agentNames = useMemo(
    () => new Map(agentList.map(({ id, name }) => [id, name])),
    [agentList],
  );

  const lines = useMemo<TaskLine[]>(() => {
    if (!doc) return [];
    return (indexed ?? []).map((block) => {
      const execution = block.id ? executionsMap.get(block.id) : undefined;
      const workflow = block.id ? workflowsMap.get(block.id) : undefined;
      const status = taskStatus(block, execution, workflow);
      const executionAgentId = execution?.agentId ?? workflow?.queue?.agentId;
      const agentId = executionAgentId ?? block.agentId;
      const oneClickAgentId =
        note.handover?.oneClick
          ? taskDispatchAgent(availableAgents, block.agentId, note.handover)?.id
          : undefined;
      const linked = !!execution || status === "queued" || status === "closed";
      const busy =
        !note.editable ||
        status === "queued" ||
        status === "closed" ||
        (!!execution &&
          (active(execution.status) || execution.status === "queued"));
      return {
        ...block,
        oneClickAgentId,
        sending: false,
        owner: agentId ? agentNames.get(agentId) : undefined,
        executionAgentId,
        linked,
        busy,
        status,
      };
    });
  }, [
    doc,
    indexed,
    executionsMap,
    workflowsMap,
    note.handover,
    note.editable,
    availableAgents,
    agentNames,
  ]);

  const handleTaskAction = useCallback(
    (action: "open" | "check", pos: number) => {
      if (!editor || editor.isDestroyed || editor.view.composing) return;
      const current = noteTaskIndex
        .getState(editor.state)
        ?.blocks.find((item) => item.pos === pos);
      const decorated =
        current && lines.find((item) => item.paragraph === current.paragraph);
      if (!current || !decorated) return;
      const line = { ...decorated, ...current };

      if (action === "check") {
        if (note.editable && line.checkbox && !line.busy) {
          setTaskMarker(editor, line, !line.done);
          dirtyContent.current = true;
          flushEditorContent(editor);
        }
        return;
      }

      if (!line.title && !line.linked) return;
      if (line.linked || line.done) {
        if (!line.id) return;
        flushEditorContent(editor);
        post({
          type: "taskAction",
          mode: "detail",
          taskId: line.id,
          title: line.title,
          done: line.done,
          agentId: line.agentId ?? null,
        });
        return;
      }

      if (!note.editable) return;
      const id = line.id ?? setTaskMarker(editor, line, false, false);
      if (!line.id) {
        dirtyContent.current = true;
      }
      flushEditorContent(editor);
      post({
        type: "taskAction",
        mode: "handover",
        taskId: id,
        title: line.title,
        prompt: taskPrompt(line),
        images: taskImages(line),
        done: line.done,
        agentId: line.agentId ?? null,
        oneClickAgentId: line.oneClickAgentId ?? null,
      });
    },
    [editor, lines, note.editable, flushEditorContent],
  );

  useTaskControls({
    editor,
    doc,
    lines,
    active: note.editable ? selectionState.pos : undefined,
    loadingHandover: false,
    onAction: (action, pos) => handleTaskAction(action, pos),
    t,
  });

  useEffect(() => {
    if (!editor) return;
    window.leverNote.replace = (content) => {
      const { from } = editor.state.selection;
      editor.commands.setContent(content, { emitUpdate: false });
      editor.commands.setTextSelection(
        Math.min(from, editor.state.doc.content.size),
      );
      emitState(editor);
    };
    window.leverNote.flush = () => {
      flushEditorContent(editor);
    };
    window.leverNote.command = (command) => {
      if (command.name === "blur") {
        flushEditorContent(editor);
        editor.commands.blur();
        if (document.activeElement instanceof HTMLElement) {
          document.activeElement.blur();
        }
        reportFocus("none");
        return;
      }
      const chain = editor.chain().focus();
      switch (command.name) {
        case "mark":
          chain.toggleMark(command.mark).run();
          break;
        case "block":
          if (command.block === "task" && toggleTaskCheckboxesOff(editor)) {
            editor.commands.focus();
          } else {
            chain.setNoteBlock(command.block, true).run();
          }
          break;
        case "undo":
          chain.undo().run();
          break;
        case "redo":
          chain.redo().run();
          break;
        case "agent":
          chain.insertContent(agentMentionContent(command.agent)).run();
          break;
        case "asset":
          chain.insertContent({ type: "noteAsset", attrs: command.asset }).run();
          break;
      }
      dirtyContent.current = true;
      flushEditorContent(editor);
      emitState(editor);
    };
    emitState(editor);
    post({ type: "ready" });
  }, [editor, emitState, flushEditorContent, reportFocus]);

  const emitMeta = (nextTitle: string, nextProject: string) => {
    onMetaEdited(nextTitle, nextProject);
    post({ type: "metaChange", title: nextTitle, project: nextProject });
  };

  const showProjectRow = note.editable || project.trim().length > 0;

  return (
    <NoteAgentsContext.Provider value={agentsMap}>
      <div className="tasks-frame mobile-note-shell">
        <header
          ref={headerAnchorRef}
          className="mobile-note-doc-header"
          onFocusCapture={() => reportFocus("meta")}
          onBlurCapture={() => reportFocus("none")}
        >
          <textarea
            ref={titleRef}
            rows={1}
            maxLength={100}
            className="mobile-note-title-input"
            placeholder="未命名笔记"
            aria-label={t("tasks.noteTitle")}
            value={title}
            readOnly={!note.editable}
            onCompositionStart={() => {
              titleComposing.current = true;
            }}
            onCompositionEnd={(e) => {
              titleComposing.current = false;
              const next = e.currentTarget.value.replace(/[\r\n]+/g, " ");
              setTitle(next);
              emitMeta(next, project);
            }}
            onChange={(e) => {
              const next = e.target.value.replace(/[\r\n]+/g, " ");
              setTitle(next);
              if (!titleComposing.current) {
                emitMeta(next, project);
              }
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.nativeEvent.isComposing) {
                e.preventDefault();
                editor?.commands.focus("start");
              }
            }}
          />

          {showProjectRow && (
            <label className="mobile-note-project-row">
              <span className="mobile-note-project-hash" aria-hidden="true">
                #
              </span>
              <input
                type="text"
                maxLength={60}
                className="mobile-note-project-input"
                placeholder="添加项目标签"
                value={project}
                readOnly={!note.editable}
                onCompositionStart={() => {
                  projectComposing.current = true;
                }}
                onCompositionEnd={(e) => {
                  projectComposing.current = false;
                  const next = e.currentTarget.value;
                  setProject(next);
                  emitMeta(title, next);
                }}
                onChange={(e) => {
                  const next = e.target.value;
                  setProject(next);
                  if (!projectComposing.current) {
                    emitMeta(title, next);
                  }
                }}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && !e.nativeEvent.isComposing) {
                    e.preventDefault();
                    editor?.commands.focus("start");
                  }
                }}
              />
            </label>
          )}
        </header>

        <EditorContent
          editor={editor}
          className="task-note-editor mobile-note-editor"
        />
      </div>
    </NoteAgentsContext.Provider>
  );
}

function App() {
  const [note, setNote] = useState<Load>();
  const current = useRef<string>(undefined);
  useEffect(() => {
    const applyDark = (dark: boolean) => {
      document.documentElement.classList.toggle("dark", dark);
      document.documentElement.style.colorScheme = dark ? "dark" : "light";
    };

    window.leverNote.load = (next) => {
      applyDark(next.dark);
      if (current.current === next.id) {
        setNote((prev) => (prev ? { ...prev, ...next } : next));
        window.leverNote.replace(next.content);
        return;
      }
      current.current = next.id;
      setNote(next);
    };

    window.leverNote.sync = (meta) => {
      if (meta.dark !== undefined) applyDark(meta.dark);
      setNote((prev) => {
        if (!prev) return prev;
        return {
          ...prev,
          ...(meta.title !== undefined ? { title: meta.title } : {}),
          ...(meta.project !== undefined ? { project: meta.project } : {}),
          ...(meta.editable !== undefined ? { editable: meta.editable } : {}),
          ...(meta.dark !== undefined ? { dark: meta.dark } : {}),
          ...(meta.agents !== undefined ? { agents: meta.agents } : {}),
          ...(meta.executions !== undefined
            ? { executions: meta.executions }
            : {}),
          ...(meta.workflows !== undefined
            ? { workflows: meta.workflows }
            : {}),
          ...(meta.handover !== undefined ? { handover: meta.handover } : {}),
        };
      });
    };

    post({ type: "loaded" });
  }, []);

  return note ? (
    <NoteEditor
      key={note.id}
      note={note}
      onMetaEdited={(title, project) => {
        setNote((prev) => (prev ? { ...prev, title, project } : prev));
      }}
    />
  ) : null;
}

window.leverNote = {
  load() {},
  sync() {},
  replace() {},
  command() {},
  flush() {},
};
ReactDOM.createRoot(document.getElementById("root")!).render(<App />);
