import { useEffect, useId, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { RadioGroup as RadioGroupPrimitive } from "radix-ui";
import { Check, ShieldAlert, ShieldCheck } from "lucide-react";
import { useTranslation } from "react-i18next";
import { ErrorNotice } from "@/components/common";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  useSavePermissionSettings,
  type DefaultPermissionPreset,
} from "@/features/runtime/permissionSettings";
import { cn } from "@/lib/utils";
import { queryClient } from "@/api/client";
import type { Agent } from "@/api/types.gen";
import {
  connectionsQuery,
  providersQuery,
  scanLocalProviders,
} from "@/features/runtime/queries";

const options: readonly {
  value: DefaultPermissionPreset;
  icon: typeof ShieldCheck;
  iconTone: string;
  recommended?: boolean;
}[] = [
  {
    value: "auto",
    icon: ShieldCheck,
    iconTone: "stroke-emerald-700 dark:stroke-emerald-400",
    recommended: true,
  },
  {
    value: "yolo",
    icon: ShieldAlert,
    iconTone: "stroke-destructive",
  },
];

export function PermissionSetupDialog({
  open,
  onOpenProviders,
  onReturnFromProviders,
  agent,
  onOpenScope,
  onStartTask,
  replay,
  defaultMode,
  onDismiss,
}: {
  open: boolean;
  onOpenProviders: () => void;
  onReturnFromProviders: () => void;
  agent?: Agent;
  onOpenScope: () => void;
  onStartTask: (sample: boolean) => void;
  replay: boolean;
  defaultMode: DefaultPermissionPreset;
  onDismiss: () => void;
}) {
  const { t } = useTranslation();
  const [selected, setSelected] = useState<DefaultPermissionPreset>(defaultMode);
  const [step, setStep] = useState<
    "provider" | "scope" | "permission" | "task"
  >("provider");
  const [managing, setManaging] = useState(false);
  const titleId = useId();
  const descriptionId = useId();
  const save = useSavePermissionSettings();
  const connections = useQuery({
    ...connectionsQuery,
    enabled: open && !managing && step === "provider",
  });
  const scan = useMutation({
    mutationFn: scanLocalProviders,
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: providersQuery.queryKey });
    },
  });
  const runScan = scan.mutate;
  useEffect(() => {
    if (open && !managing && step === "provider") runScan();
  }, [open, managing, step, runScan]);

  function commit(mode: DefaultPermissionPreset, sample?: boolean) {
    if (save.isPending) return;
    save.mutate(
      { defaultMode: mode },
      {
        onSuccess: () => {
          if (sample !== undefined) onStartTask(sample);
          onDismiss();
        },
      },
    );
  }

  const currentRoot =
    agent?.profile.roots.find((root) => root.id === agent.profile.primaryRootId)
      ?.path ?? agent?.profile.roots[0]?.path;

  return (
    <>
      {open && managing && (
        <div className="fixed right-4 bottom-4 z-40 rounded-xl border bg-background p-3 shadow-lg">
          <Button
            type="button"
            onClick={() => {
              onReturnFromProviders();
              setManaging(false);
            }}
          >
            {t("onboarding.return")}
          </Button>
        </div>
      )}
      <Dialog open={open && !managing}>
        <DialogContent
          className="sm:max-w-lg"
          showCloseButton={false}
          onEscapeKeyDown={(event) => event.preventDefault()}
          onPointerDownOutside={(event) => event.preventDefault()}
          aria-labelledby={titleId}
          aria-describedby={descriptionId}
        >
          {step === "provider" ? (
            <>
              <DialogHeader>
                <DialogTitle id={titleId}>
                  {t("onboarding.providerTitle")}
                </DialogTitle>
                <DialogDescription id={descriptionId}>
                  {t("onboarding.providerDescription")}
                </DialogDescription>
              </DialogHeader>
              <div
                className="max-h-56 space-y-2 overflow-y-auto"
                aria-live="polite"
              >
                {connections.isLoading || scan.isPending ? (
                  <p className="text-muted-foreground">
                    {t("onboarding.checking")}
                  </p>
                ) : connections.error ? (
                  <ErrorNotice error={connections.error} />
                ) : (connections.data ?? []).length === 0 ? (
                  <p className="text-muted-foreground">
                    {t("onboarding.noProviders")}
                  </p>
                ) : (
                  (connections.data ?? []).map((provider) => (
                    <div
                      key={provider.id}
                      className="flex items-center justify-between gap-3 rounded-lg border p-3"
                    >
                      <span className="min-w-0 truncate font-medium">
                        {provider.name}
                      </span>
                      <span className="shrink-0 text-xs text-muted-foreground">
                        {t(
                          !provider.available ||
                            !provider.installed ||
                            provider.error
                            ? "onboarding.unavailable"
                            : provider.loginStatus === "signedIn"
                              ? "onboarding.signedIn"
                              : provider.loginStatus === "signedOut"
                                ? "onboarding.signedOut"
                                : "onboarding.loginUnknown",
                        )}
                      </span>
                    </div>
                  ))
                )}
              </div>
              {scan.error && <ErrorNotice error={scan.error} />}
              <p className="text-xs leading-relaxed text-muted-foreground">
                {t("onboarding.providerHint")}
              </p>
              <DialogFooter className="sm:justify-between">
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => {
                    setManaging(true);
                    onOpenProviders();
                  }}
                >
                  {t("onboarding.manageProviders")}
                </Button>
                <Button type="button" disabled={scan.isPending || connections.isLoading} onClick={() => setStep("scope")}>
                  {t("onboarding.continue")}
                </Button>
              </DialogFooter>
              <Button
                type="button"
                variant="ghost"
                className="justify-self-start text-xs text-muted-foreground"
                disabled={save.isPending}
                onClick={() => replay ? onDismiss() : commit("auto")}
              >
                {t(replay ? "onboarding.close" : "onboarding.skip")}
              </Button>
              {save.error && <ErrorNotice error={save.error} />}
            </>
          ) : step === "scope" ? (
            <>
              <DialogHeader>
                <DialogTitle id={titleId}>
                  {t("onboarding.scopeTitle")}
                </DialogTitle>
                <DialogDescription id={descriptionId}>
                  {t("onboarding.scopeDescription")}
                </DialogDescription>
              </DialogHeader>
              <div className="rounded-lg border p-3">
                <p className="text-xs text-muted-foreground">
                  {t("onboarding.currentScope")}
                </p>
                <p className="mt-1 break-all font-medium">
                  {currentRoot || t("onboarding.scopeUnavailable")}
                </p>
              </div>
              <p className="text-xs leading-relaxed text-muted-foreground">
                {t("onboarding.scopeHint")}
              </p>
              {agent && (
                <Button
                  type="button"
                  variant="outline"
                  className="justify-self-start"
                  onClick={() => {
                    setManaging(true);
                    onOpenScope();
                  }}
                >
                  {t("onboarding.changeScope")}
                </Button>
              )}
              <DialogFooter className="sm:justify-between">
                <Button
                  type="button"
                  variant="ghost"
                  onClick={() => setStep("provider")}
                >
                  {t("onboarding.back")}
                </Button>
                <Button type="button" onClick={() => setStep("permission")}>
                  {t("onboarding.continue")}
                </Button>
              </DialogFooter>
            </>
          ) : step === "permission" ? (
            <>
              <DialogHeader>
                <DialogTitle id={titleId}>
                  {t("permissionSetup.title")}
                </DialogTitle>
                <DialogDescription id={descriptionId}>
                  {t("permissionSetup.description")}
                </DialogDescription>
              </DialogHeader>

              <RadioGroupPrimitive.Root
                className="grid gap-2.5"
                aria-labelledby={titleId}
                value={selected}
                disabled={save.isPending}
                onValueChange={(value) => {
                  if (value === "auto" || value === "yolo") setSelected(value);
                }}
              >
                {options.map(({ value, icon: Icon, iconTone, recommended }) => {
                  const active = selected === value;
                  return (
                    <RadioGroupPrimitive.Item
                      key={value}
                      value={value}
                      className={cn(
                        "flex w-full cursor-pointer items-start gap-3 rounded-xl border p-3.5 text-left transition-colors outline-none",
                        active
                          ? "border-foreground/25 bg-control-hover"
                          : "border-border bg-transparent hover:bg-control-hover/60",
                        "focus-visible:bg-control-focus disabled:cursor-not-allowed disabled:opacity-60",
                      )}
                    >
                      <Icon
                        className={cn("mt-0.5 size-4 shrink-0", iconTone)}
                        aria-hidden="true"
                      />
                      <div className="min-w-0 flex-1 space-y-1">
                        <div className="flex items-center gap-2">
                          <span className="text-sm font-semibold text-foreground">
                            {t(`settings.defaultPermissionMode.${value}`)}
                          </span>
                          {recommended && (
                            <Badge
                              variant="outline"
                              className="h-5 px-1.5 text-[11px] font-medium text-muted-foreground"
                            >
                              {t("permissionSetup.recommended")}
                            </Badge>
                          )}
                        </div>
                        <p className="text-[length:var(--text-control)] leading-snug text-foreground/90">
                          {t(`permissionSetup.${value}.summary`)}
                        </p>
                        <p className="text-xs leading-relaxed text-muted-foreground">
                          {t(`permissionSetup.${value}.mapping`)}
                        </p>
                      </div>
                      <span
                        aria-hidden="true"
                        className={cn(
                          "mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-full border transition-colors",
                          active
                            ? "border-primary bg-primary text-primary-foreground"
                            : "border-input bg-transparent",
                        )}
                      >
                        {active && (
                          <Check className="size-2.5" strokeWidth={3} />
                        )}
                      </span>
                    </RadioGroupPrimitive.Item>
                  );
                })}
              </RadioGroupPrimitive.Root>

              {save.error && <ErrorNotice error={save.error} />}

              <DialogFooter className="sm:items-center sm:justify-between">
                <Button
                  type="button"
                  variant="ghost"
                  onClick={() => setStep("scope")}
                >
                  {t("onboarding.back")}
                </Button>
                <Button
                  type="button"
                  disabled={save.isPending}
                  onClick={() => setStep("task")}
                >
                  {t("onboarding.continue")}
                </Button>
              </DialogFooter>
              <p className="text-xs text-muted-foreground">
                {t("permissionSetup.settingsHint")}
              </p>
            </>
          ) : (
            <>
              <DialogHeader>
                <DialogTitle id={titleId}>
                  {t("onboarding.taskTitle")}
                </DialogTitle>
                <DialogDescription id={descriptionId}>
                  {t("onboarding.taskDescription")}
                </DialogDescription>
              </DialogHeader>
              <div className="rounded-lg border bg-control-hover p-3 text-sm">
                {t("onboarding.taskExample")}
              </div>
              <p className="text-xs text-muted-foreground">
                {t("onboarding.taskHint")}
              </p>
              {save.error && <ErrorNotice error={save.error} />}
              <DialogFooter className="sm:justify-between">
                <Button
                  type="button"
                  variant="ghost"
                  onClick={() => setStep("permission")}
                >
                  {t("onboarding.back")}
                </Button>
                <div className="flex flex-wrap gap-2">
                  <Button
                    type="button"
                    variant="outline"
                    disabled={save.isPending}
                    onClick={() => commit(selected, false)}
                  >
                    {t("onboarding.taskOwn")}
                  </Button>
                  <Button
                    type="button"
                    disabled={save.isPending || !agent}
                    onClick={() => commit(selected, true)}
                  >
                    {t("onboarding.taskUseExample")}
                  </Button>
                </div>
              </DialogFooter>
            </>
          )}
        </DialogContent>
      </Dialog>
    </>
  );
}
