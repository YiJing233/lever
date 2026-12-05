import {
  CornerDownLeft,
  MoreHorizontal,
  SlidersHorizontal,
  Zap,
} from "lucide-react";
import { useTranslation } from "react-i18next";
import type { ChangeAction } from "@/api/types.gen";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { cn } from "@/lib/utils";
import type { DiffFeedbackTarget } from "./reviewDraft";
import {
  useEffectiveChangeActions,
  type ChangeActionPromptContext,
  type ResolvedChangeAction,
} from "./changeActions";

const panelVisibleActionCount = 6;

function actionTooltip(
  action: ResolvedChangeAction,
  t: (key: string) => string,
) {
  const hint =
    action.mode === "send"
      ? t("changeActions.mode.sendHint")
      : t("changeActions.mode.fillHint");
  return `${hint}\n${action.prompt}`;
}

function ManageMenuItem({
  agentId,
  hasPreceding,
  onOpenManager,
  onAfterSelect,
}: {
  agentId: string;
  hasPreceding: boolean;
  onOpenManager?: (agentId?: string) => void;
  onAfterSelect?: () => void;
}) {
  const { t } = useTranslation();
  if (!onOpenManager) return null;
  return (
    <>
      {hasPreceding && <DropdownMenuSeparator />}
      <DropdownMenuGroup>
        <DropdownMenuItem
          onSelect={() => {
            onAfterSelect?.();
            onOpenManager(agentId);
          }}
        >
          <SlidersHorizontal
            className="size-3.5 text-muted-foreground"
            aria-hidden="true"
          />
          <span>{t("changeActions.manage")}</span>
        </DropdownMenuItem>
      </DropdownMenuGroup>
    </>
  );
}

export function ChangeActionFooterActions({
  scopedActions,
  target,
  promptContext,
  maxVisible = 4,
}: {
  scopedActions?: readonly ChangeAction[];
  target: DiffFeedbackTarget;
  promptContext?: ChangeActionPromptContext;
  maxVisible?: number;
}) {
  const { t } = useTranslation();
  const { actions, trigger, context } = useEffectiveChangeActions(scopedActions);
  if (!context) return null;
  const canManage = Boolean(context.openManager);
  if (actions.length === 0 && !canManage) return null;

  const visible = actions.slice(0, Math.max(0, maxVisible));
  const overflow = actions.slice(visible.length);
  const hasMixedScopes =
    actions.some((item) => item.scope === "scoped") &&
    actions.some((item) => item.scope === "global");
  const showTrailing = overflow.length > 0 || canManage;

  return (
    <div
      className="turn-changes-footer-actions"
      role="group"
      aria-label={t("changeActions.title")}
    >
      {visible.map((action) => (
        <Button
          key={action.key}
          type="button"
          variant="ghost"
          size="sm"
          className="change-action-ghost"
          title={actionTooltip(action, t)}
          onClick={() => trigger(action, target, promptContext)}
        >
          {hasMixedScopes && action.scope === "scoped" && (
            <span
              className="change-action-scope-dot"
              aria-hidden="true"
            />
          )}
          <span className="truncate">{action.label}</span>
          {action.mode === "send" && (
            <CornerDownLeft
              className="size-3 shrink-0 text-muted-foreground"
              aria-hidden="true"
            />
          )}
        </Button>
      ))}
      {visible.length > 0 && showTrailing && (
        <span className="turn-changes-footer-sep" aria-hidden="true" />
      )}
      {overflow.length > 0 ? (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              className="change-action-footer-icon"
              aria-label={t("changeActions.more")}
              title={t("changeActions.more")}
            >
              <MoreHorizontal className="size-3.5" aria-hidden="true" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-48">
            <DropdownMenuGroup>
              {overflow.map((action) => (
                <DropdownMenuItem
                  key={action.key}
                  title={actionTooltip(action, t)}
                  onSelect={() => trigger(action, target, promptContext)}
                >
                  <span className="min-w-0 flex-1 truncate">{action.label}</span>
                  {hasMixedScopes && action.scope === "scoped" && (
                    <span className="text-[11px] text-muted-foreground">
                      {t("changeActions.scopedBadge")}
                    </span>
                  )}
                  {action.mode === "send" && (
                    <CornerDownLeft
                      className="size-3 shrink-0 text-muted-foreground"
                      aria-hidden="true"
                    />
                  )}
                </DropdownMenuItem>
              ))}
            </DropdownMenuGroup>
            <ManageMenuItem
              agentId={target.agentId}
              hasPreceding
              onOpenManager={context.openManager}
            />
          </DropdownMenuContent>
        </DropdownMenu>
      ) : canManage ? (
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          className="change-action-footer-icon"
          aria-label={t("changeActions.dialogTitle")}
          title={t("changeActions.dialogTitle")}
          onClick={() => context.openManager?.(target.agentId)}
        >
          <SlidersHorizontal className="size-3.5" aria-hidden="true" />
        </Button>
      ) : null}
    </div>
  );
}

export function ChangeActionPanelSection({
  scopedActions,
  target,
  promptContext,
  onAfterTrigger,
}: {
  scopedActions?: readonly ChangeAction[];
  target: DiffFeedbackTarget;
  promptContext?: ChangeActionPromptContext;
  onAfterTrigger?: () => void;
}) {
  const { t } = useTranslation();
  const { actions, trigger, context } = useEffectiveChangeActions(scopedActions);
  if (!context) return null;
  const canManage = Boolean(context.openManager);
  if (actions.length === 0 && !canManage) return null;

  const visible = actions.slice(0, panelVisibleActionCount);
  const overflow = actions.slice(panelVisibleActionCount);
  const hasMixedScopes =
    actions.some((item) => item.scope === "scoped") &&
    actions.some((item) => item.scope === "global");

  return (
    <div className="git-status-section git-status-quick-actions">
      <div className="git-status-quick-actions-header">
        <span className="git-status-section-title px-0 py-0">
          {t("changeActions.title")}
        </span>
        {canManage && (
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            className="size-6 text-muted-foreground"
            aria-label={t("changeActions.dialogTitle")}
            title={t("changeActions.dialogTitle")}
            onClick={() => {
              onAfterTrigger?.();
              context.openManager?.(target.agentId);
            }}
          >
            <SlidersHorizontal className="size-3.5" aria-hidden="true" />
          </Button>
        )}
      </div>
      {visible.length > 0 && (
        <div
          className="git-status-quick-actions-list"
          role="group"
          aria-label={t("changeActions.title")}
        >
          {visible.map((action) => (
            <Button
              key={action.key}
              type="button"
              variant="ghost"
              size="sm"
              className={cn("change-action-panel-btn")}
              title={actionTooltip(action, t)}
              onClick={() => {
                onAfterTrigger?.();
                trigger(action, target, promptContext);
              }}
            >
              {hasMixedScopes && action.scope === "scoped" && (
                <span
                  className="change-action-scope-dot"
                  aria-hidden="true"
                />
              )}
              <span className="truncate">{action.label}</span>
              {action.mode === "send" && (
                <CornerDownLeft
                  className="size-3 shrink-0 text-muted-foreground"
                  aria-hidden="true"
                />
              )}
            </Button>
          ))}
          {overflow.length > 0 && (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="change-action-panel-btn px-2"
                  aria-label={t("changeActions.more")}
                  title={t("changeActions.more")}
                >
                  <MoreHorizontal className="size-3.5" aria-hidden="true" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="min-w-48">
                <DropdownMenuGroup>
                  {overflow.map((action) => (
                    <DropdownMenuItem
                      key={action.key}
                      title={actionTooltip(action, t)}
                      onSelect={() => {
                        onAfterTrigger?.();
                        trigger(action, target, promptContext);
                      }}
                    >
                      <span className="min-w-0 flex-1 truncate">
                        {action.label}
                      </span>
                      {hasMixedScopes && action.scope === "scoped" && (
                        <span className="text-[11px] text-muted-foreground">
                          {t("changeActions.scopedBadge")}
                        </span>
                      )}
                      {action.mode === "send" && (
                        <CornerDownLeft
                          className="size-3 shrink-0 text-muted-foreground"
                          aria-hidden="true"
                        />
                      )}
                    </DropdownMenuItem>
                  ))}
                </DropdownMenuGroup>
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </div>
      )}
    </div>
  );
}

export function ChangeActionMenu({
  scopedActions,
  target,
  promptContext,
  disabled,
}: {
  scopedActions?: readonly ChangeAction[];
  target: DiffFeedbackTarget;
  promptContext?: ChangeActionPromptContext;
  disabled?: boolean;
}) {
  const { t } = useTranslation();
  const { actions, trigger, context } = useEffectiveChangeActions(scopedActions);
  if (!context) return null;
  const canManage = Boolean(context.openManager);
  if (actions.length === 0 && !canManage) return null;

  const hasMixedScopes =
    actions.some((item) => item.scope === "scoped") &&
    actions.some((item) => item.scope === "global");

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          disabled={disabled}
          aria-label={t("changeActions.title")}
          title={t("changeActions.title")}
        >
          <Zap className="size-3.5" aria-hidden="true" />
          <span className="diff-quick-actions-label">
            {t("changeActions.title")}
          </span>
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="min-w-52">
        {actions.length > 0 && (
          <DropdownMenuGroup>
            {actions.map((action) => (
              <DropdownMenuItem
                key={action.key}
                title={actionTooltip(action, t)}
                onSelect={() => trigger(action, target, promptContext)}
              >
                <span className="min-w-0 flex-1 truncate">{action.label}</span>
                {hasMixedScopes && action.scope === "scoped" && (
                  <span className="text-[11px] text-muted-foreground">
                    {t("changeActions.scopedBadge")}
                  </span>
                )}
                {action.mode === "send" && (
                  <CornerDownLeft
                    className="size-3 shrink-0 text-muted-foreground"
                    aria-hidden="true"
                  />
                )}
              </DropdownMenuItem>
            ))}
          </DropdownMenuGroup>
        )}
        <ManageMenuItem
          agentId={target.agentId}
          hasPreceding={actions.length > 0}
          onOpenManager={context.openManager}
        />
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
