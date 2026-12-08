import {
  createContext,
  useContext,
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { useTranslation } from "react-i18next";
import { ChevronDown, FileDiff, Folder } from "lucide-react";
import type {
  ChangeAction,
  DiffFile,
  Run,
  RunChanges,
} from "@/api/types.gen";
import { Button } from "@/components/ui/button";
import { rootName } from "@/features/files/filePaths";
import { ChangeActionFooterActions } from "./ChangeActionControls";
import { formatCaptureError } from "./captureError";
import { useEffectiveChangeActions } from "./changeActions";

const previewFileCount = 3;

export type TurnSelection = {
  runId: string;
  rootId: string;
  sessionId: string;
  path?: string;
};
export const DiffNavigation = createContext<
  (selection: TurnSelection, owner: string) => void
>(() => {});

export function DiffStats({ files }: { files: DiffFile[] }) {
  return (
    <span className="diff-stats">
      <span className="diff-added">
        +{files.reduce((sum, file) => sum + file.additions, 0)}
      </span>
      <span className="diff-removed">
        −{files.reduce((sum, file) => sum + file.deletions, 0)}
      </span>
    </span>
  );
}

function visibleFooterActionsForWidth(width: number, hasExpand: boolean) {
  if (width <= 0) return 4;
  const reserve = hasExpand ? 40 : 0;
  if (width < 360 + reserve) return 1;
  if (width < 470 + reserve) return 2;
  if (width < 570 + reserve) return 3;
  return 4;
}

function TurnChangeCard({
  run,
  change,
  preview,
  scopedActions,
  showActions,
  multiRoot,
}: {
  run: Run;
  change: Pick<RunChanges, "root" | "files">;
  preview?: ReactNode;
  scopedActions?: readonly ChangeAction[];
  showActions?: boolean;
  multiRoot?: boolean;
}) {
  const { t } = useTranslation();
  const open = useContext(DiffNavigation);
  const { actions, context } = useEffectiveChangeActions(scopedActions);
  const [expanded, setExpanded] = useState(false);
  const [cardWidth, setCardWidth] = useState(0);
  const cardRef = useRef<HTMLElement>(null);
  const filesId = useId();
  const remaining = change.files.length - previewFileCount;
  const files = expanded
    ? change.files
    : change.files.slice(0, previewFileCount);
  const selection = {
    runId: run.id,
    rootId: change.root.id,
    sessionId: run.sessionId,
  };
  const title = t("diff.fileCount", { count: change.files.length });
  const repoLabel = rootName(change.root);
  const mergedFooter = Boolean(
    showActions && context && (actions.length > 0 || context.openManager),
  );

  useEffect(() => {
    if (!mergedFooter) return;
    const node = cardRef.current;
    if (!node || typeof ResizeObserver === "undefined") return;
    setCardWidth(node.clientWidth);
    const observer = new ResizeObserver((entries) => {
      const next = Math.round(entries[0]?.contentRect.width ?? 0);
      setCardWidth((prev) => (prev === next ? prev : next));
    });
    observer.observe(node);
    return () => observer.disconnect();
  }, [mergedFooter]);

  const maxVisible = visibleFooterActionsForWidth(cardWidth, remaining > 0);

  return (
    <section ref={cardRef} className="turn-changes" aria-label={title}>
      <div className="turn-changes-summary">
        <span className="turn-changes-icon" aria-hidden="true">
          <FileDiff />
        </span>
        <div className="turn-changes-heading">
          <span>{title}</span>
          <DiffStats files={change.files} />
        </div>
        <Button
          variant="outline"
          size="sm"
          onClick={() => open(selection, run.agentId)}
        >
          {t("diff.viewChanges")}
        </Button>
      </div>
      <div className="turn-changes-files" id={filesId}>
        {files.map((file) => {
          const nameStart = file.path.lastIndexOf("/") + 1;
          return (
            <Button
              key={file.path}
              variant="ghost"
              className="turn-changes-file"
              title={file.path}
              onClick={() =>
                open({ ...selection, path: file.path }, run.agentId)
              }
            >
              <span className="turn-changes-path truncate">
                <span className="text-muted-foreground">
                  {file.path.slice(0, nameStart)}
                </span>
                {file.path.slice(nameStart)}
              </span>
              <DiffStats files={[file]} />
            </Button>
          );
        })}
      </div>
      {preview}
      {mergedFooter ? (
        <div className="turn-changes-footer">
          {remaining > 0 ? (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="turn-changes-footer-expand"
              aria-expanded={expanded}
              aria-controls={filesId}
              onClick={() => setExpanded((value) => !value)}
            >
              <span>
                {expanded
                  ? t("changeActions.collapseFiles")
                  : t("changeActions.remainingFiles", { count: remaining })}
              </span>
              <ChevronDown className="size-3.5" aria-hidden="true" />
            </Button>
          ) : (
            <span className="turn-changes-footer-repo" title={change.root.path}>
              <Folder className="size-3 shrink-0" aria-hidden="true" />
              <span className="truncate">{repoLabel}</span>
            </span>
          )}
          <ChangeActionFooterActions
            scopedActions={scopedActions}
            maxVisible={maxVisible}
            target={{
              agentId: run.agentId,
              chatId: run.chatId,
              sessionId: run.sessionId,
            }}
            promptContext={{
              multiRoot,
              repoName: repoLabel,
              rootPath: change.root.path,
            }}
          />
        </div>
      ) : remaining > 0 ? (
        <Button
          variant="ghost"
          className="turn-changes-toggle"
          aria-expanded={expanded}
          aria-controls={filesId}
          onClick={() => setExpanded((value) => !value)}
        >
          {expanded
            ? t("diff.showFewerFiles")
            : t("diff.showMoreFiles", { count: remaining })}
          <ChevronDown data-icon="inline-end" />
        </Button>
      ) : null}
    </section>
  );
}

export function TurnChanges({
  run,
  preview,
  scopedActions,
  showActions,
  multiRoot,
}: {
  run: Run;
  preview?: (rootId: string, file: DiffFile) => ReactNode;
  scopedActions?: readonly ChangeAction[];
  showActions?: boolean;
  multiRoot?: boolean;
}) {
  const { t } = useTranslation();
  if (!run.finishedAt && run.status !== "paused") return null;
  const native = run.turnDiff;
  if (native && !native.reported && !native.error) return null;
  const changes = native ? [native] : run.changes;
  const first = changes?.find(
    (change) => !change.error && change.files.some((file) => !file.binary),
  );
  const file = first?.files.find((item) => !item.binary);
  return (
    <>
      {changes?.map((change) =>
        change.error ? (
          <p
            key={change.root.id}
            className="text-xs text-muted-foreground"
            role="status"
            title={change.error}
          >
            {formatCaptureError(change.error, t)}
          </p>
        ) : change.files.length > 0 ? (
          <TurnChangeCard
            key={change.root.id}
            run={run}
            change={change}
            scopedActions={scopedActions}
            showActions={showActions}
            multiRoot={multiRoot}
            preview={
              change === first && file
                ? preview?.(change.root.id, file)
                : undefined
            }
          />
        ) : null,
      )}
    </>
  );
}
