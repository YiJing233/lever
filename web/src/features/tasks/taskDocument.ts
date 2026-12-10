import { NoteCodeBlock } from "./NoteCodeBlock";
import { NoteFolding } from "./noteFolding";
import { NoteFind } from "./noteFind";
import { NoteWhiteboard } from "./NoteWhiteboard";
import {
  createNoteMarkdownHelpers,
  noteBaseExtensions,
} from "./noteDocumentCore";

export {
  agentMentionContent,
  changesNoteHeadings,
  changesNoteStructure,
  conversationLinkContent,
  noteTaskIndex,
  setTaskMarker,
  taskBlocks,
  taskDocumentChange,
  taskImages,
  taskStatus,
  taskWidgets,
  toggleTaskDone,
  type TaskBlock,
  type TaskStatus,
} from "./noteDocumentCore";
export { markdownToNoteDoc, noteDocToMarkdown } from "./noteMarkdownCodec";

export const taskNoteExtensions = (noteId = "") => [
  ...noteBaseExtensions(noteId),
  NoteCodeBlock.configure({ noteId }),
  NoteFind,
  NoteFolding,
  NoteWhiteboard.configure({ noteId }),
];

const helpers = createNoteMarkdownHelpers(taskNoteExtensions());
export const taskNoteSchema = helpers.schema;
export const taskPrompt = helpers.taskPrompt;
export const parseNoteFile = helpers.parseNoteFile;
export const serializeNoteMarkdown = helpers.serializeNoteMarkdown;
export const parseTaskMarkdown = helpers.parseTaskMarkdown;
