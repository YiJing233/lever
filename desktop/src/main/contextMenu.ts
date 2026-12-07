import type {
  ContextMenuParams,
  MenuItemConstructorOptions,
} from "electron";
import type { DesktopText } from "./locale";

export interface MainContextMenuActions {
  replaceMisspelling: (word: string) => void;
  lookUpSelection: () => void;
  openExternal: (url: string) => void;
  copyText: (text: string) => void;
  copyImage: () => void;
  inspectElement: () => void;
}

export type MainContextMenuParams = Pick<
  ContextMenuParams,
  | "isEditable"
  | "formControlType"
  | "selectionText"
  | "misspelledWord"
  | "dictionarySuggestions"
  | "mediaType"
  | "hasImageContents"
  | "editFlags"
>;

export interface BuildMainContextMenuOptions {
  params: MainContextMenuParams;
  text: DesktopText;
  platform: NodeJS.Platform;
  isDev: boolean;
  externalLink?: string;
  actions: MainContextMenuActions;
}

const LOOKUP_PREVIEW_LIMIT = 24;
const SHARE_TEXT_LIMIT = 100_000;

function escapeMenuLabel(label: string, platform: NodeJS.Platform): string {
  if (platform === "darwin") return label;
  return label.replace(/&/g, "&&");
}

function formatLookUpPreview(selection: string): string {
  const collapsed = selection.trim().replace(/\s+/g, " ");
  const chars = Array.from(collapsed);
  if (chars.length <= LOOKUP_PREVIEW_LIMIT) return collapsed;
  return `${chars.slice(0, LOOKUP_PREVIEW_LIMIT).join("")}…`;
}

export function buildMainContextMenuTemplate(
  opts: BuildMainContextMenuOptions,
): MenuItemConstructorOptions[] {
  const { params, text, platform, isDev, externalLink, actions } = opts;
  const trimmedSelection = params.selectionText.trim();
  const hasSelection = trimmedSelection.length > 0;
  const isPassword = params.formControlType === "input-password";
  const allowSelectionServices =
    platform === "darwin" && hasSelection && !isPassword;
  const sections: MenuItemConstructorOptions[][] = [];

  if (
    params.isEditable &&
    !isPassword &&
    params.misspelledWord &&
    params.dictionarySuggestions.length > 0
  ) {
    sections.push(
      params.dictionarySuggestions.map((word) => ({
        label: escapeMenuLabel(word, platform),
        click: () => actions.replaceMisspelling(word),
      })),
    );
  }

  if (allowSelectionServices) {
    const preview = formatLookUpPreview(trimmedSelection);
    sections.push([
      {
        label: text.ctxLookUp.replace("%s", () => preview),
        click: () => actions.lookUpSelection(),
      },
    ]);
  }

  if (externalLink) {
    sections.push([
      {
        label: text.ctxOpenLinkExternal,
        click: () => actions.openExternal(externalLink),
      },
      {
        label: text.ctxCopyLink,
        click: () => actions.copyText(externalLink),
      },
    ]);
  }

  if (params.mediaType === "image" && params.hasImageContents) {
    sections.push([
      {
        label: text.ctxCopyImage,
        click: () => actions.copyImage(),
      },
    ]);
  }

  if (params.isEditable) {
    sections.push([
      { role: "undo", label: text.menuUndo, enabled: params.editFlags.canUndo },
      { role: "redo", label: text.menuRedo, enabled: params.editFlags.canRedo },
    ]);
    const editItems: MenuItemConstructorOptions[] = [
      { role: "cut", label: text.menuCut, enabled: params.editFlags.canCut },
      { role: "copy", label: text.menuCopy, enabled: params.editFlags.canCopy },
      {
        role: "paste",
        label: text.menuPaste,
        enabled: params.editFlags.canPaste,
      },
    ];
    if (params.editFlags.canEditRichly) {
      editItems.push({
        role: "pasteAndMatchStyle",
        label: text.menuPasteAndMatchStyle,
        enabled: params.editFlags.canPaste,
      });
    }
    editItems.push({
      role: "delete",
      label: text.menuDelete,
      enabled: params.editFlags.canDelete,
    });
    sections.push(editItems);
    sections.push([
      {
        role: "selectAll",
        label: text.menuSelectAll,
        enabled: params.editFlags.canSelectAll,
      },
    ]);
  } else if (hasSelection) {
    sections.push([{ role: "copy", label: text.menuCopy }]);
  }

  if (allowSelectionServices) {
    const darwinItems: MenuItemConstructorOptions[] = [
      {
        label: text.ctxSpeech,
        submenu: [
          { role: "startSpeaking", label: text.ctxStartSpeaking },
          { role: "stopSpeaking", label: text.ctxStopSpeaking },
        ],
      },
    ];
    if (params.selectionText.length <= SHARE_TEXT_LIMIT) {
      darwinItems.push({
        role: "shareMenu",
        label: text.ctxShare,
        sharingItem: { texts: [params.selectionText] },
      });
    }
    sections.push(darwinItems);
  }

  if (isDev) {
    sections.push([
      {
        label: text.ctxInspectElement,
        click: () => actions.inspectElement(),
      },
    ]);
  }

  const template: MenuItemConstructorOptions[] = [];
  for (const section of sections) {
    if (section.length === 0) continue;
    if (template.length > 0) template.push({ type: "separator" });
    template.push(...section);
  }
  return template;
}
