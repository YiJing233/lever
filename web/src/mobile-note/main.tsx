// The iOS app edits notes with the desktop editor schema in a local web view.
// The app owns saving, sync and the toolbar; this page only edits the document.
import "@/i18n";
import { useEffect, useMemo, useRef, useState } from "react";
import ReactDOM from "react-dom/client";
import type { JSONContent } from "@tiptap/core";
import { EditorContent, useEditor, type Editor } from "@tiptap/react";
import type { Agent } from "@/api/types.gen";
import { NoteAgentsContext } from "@/features/tasks/AgentMentionView";
import { agentMentionContent, taskNoteExtensions } from "@/features/tasks/taskDocument";
import { noteBlockType, type NoteBlockType } from "@/features/tasks/taskEditing";
import "@/index.css";
import "@/features/tasks/tasks.css";
import "@/features/tasks/noteBoard.css";
import "./mobile-note.css";

type Load = {
  id: string;
  content: JSONContent;
  agents: Pick<Agent, "id" | "name">[];
  editable: boolean;
  dark: boolean;
};
type Asset = { path: string; name: string; image: boolean };
type Command =
  | { name: "mark"; mark: "bold" | "italic" | "strike" | "code" }
  | { name: "block"; block: NoteBlockType }
  | { name: "undo" | "redo" | "blur" }
  | { name: "agent"; agent: Pick<Agent, "id" | "name"> }
  | { name: "asset"; asset: Asset };

declare global {
  interface Window {
    leverNote: {
      load(note: Load): void;
      replace(content: JSONContent): void;
      command(command: Command): void;
    };
    webkit?: { messageHandlers: { leverNote: { postMessage(message: unknown): void } } };
  }
}

const post = (message: unknown) => window.webkit?.messageHandlers.leverNote.postMessage(message);

function state(editor: Editor) {
  const marks = (["bold", "italic", "strike", "code"] as const).filter((mark) => editor.isActive(mark));
  post({
    type: "state",
    marks,
    block: String(noteBlockType(editor.state.selection.$from)),
    canUndo: editor.can().undo(),
    canRedo: editor.can().redo(),
  });
}

function NoteEditor({ note }: { note: Load }) {
  const extensions = useMemo(() => taskNoteExtensions(note.id), [note.id]);
  const agents = useMemo(
    () => new Map(note.agents.map((agent) => [agent.id, agent as Agent])),
    [note.agents],
  );
  const editor = useEditor({
    extensions,
    content: note.content,
    editable: note.editable,
    editorProps: { attributes: { class: "task-note-prose" } },
    onUpdate: ({ editor }) => post({ type: "change", content: editor.getJSON() }),
    onSelectionUpdate: ({ editor }) => state(editor),
    onTransaction: ({ editor }) => state(editor),
  });
  useEffect(() => {
    if (!editor) return;
    window.leverNote.replace = (content) => {
      // Keep the caret when the app replaces the document after a merge.
      const { from } = editor.state.selection;
      editor.commands.setContent(content, { emitUpdate: false });
      editor.commands.setTextSelection(Math.min(from, editor.state.doc.content.size));
    };
    window.leverNote.command = (command) => {
      const chain = editor.chain().focus();
      switch (command.name) {
        case "mark":
          chain.toggleMark(command.mark).run();
          break;
        case "block":
          chain.setNoteBlock(command.block, true).run();
          break;
        case "undo":
          chain.undo().run();
          break;
        case "redo":
          chain.redo().run();
          break;
        case "blur":
          editor.commands.blur();
          break;
        case "agent":
          chain.insertContent(agentMentionContent(command.agent)).run();
          break;
        case "asset":
          chain.insertContent({ type: "noteAsset", attrs: command.asset }).run();
          break;
      }
    };
    post({ type: "ready" });
  }, [editor]);
  return (
    <NoteAgentsContext.Provider value={agents}>
      <EditorContent editor={editor} className="task-note-editor mobile-note-editor" />
    </NoteAgentsContext.Provider>
  );
}

function App() {
  const [note, setNote] = useState<Load>();
  const current = useRef<string>(undefined);
  useEffect(() => {
    window.leverNote.load = (next) => {
      document.documentElement.classList.toggle("dark", next.dark);
      // A newer copy of the open note keeps the editor and its caret.
      if (current.current === next.id) return window.leverNote.replace(next.content);
      current.current = next.id;
      setNote(next);
    };
    post({ type: "loaded" });
  }, []);
  return note ? <NoteEditor key={note.id} note={note} /> : null;
}

window.leverNote = { load() {}, replace() {}, command() {} };
ReactDOM.createRoot(document.getElementById("root")!).render(<App />);
