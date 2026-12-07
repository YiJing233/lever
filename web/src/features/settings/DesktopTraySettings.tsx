import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { isDesktopApp } from "@/api/desktop";
import { X } from "lucide-react";
import {
  Tray,
  events as desktopEvents,
  type TrayPreferences,
  type TrayState,
} from "@/api/desktop";
import { ErrorNotice } from "@/components/common";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import { SettingsChoiceRow, SettingsGroup, SettingsRow } from "./SettingsControls";
import { isMac } from "./shortcuts";

const STATUS_TEXT_MODES = ["icon", "counts", "quota", "today"] as const;

const GLOBAL_SHORTCUT_PRESETS = isMac
  ? [
      { value: "Alt+Space", label: "⌥Space" },
      { value: "CmdOrCtrl+Shift+L", label: "⌘⇧L" },
    ]
  : [
      { value: "Alt+Space", label: "Alt+Space" },
      { value: "CmdOrCtrl+Shift+L", label: "Ctrl+Shift+L" },
    ];

export const desktopTraySearchFields = [
  "traySection",
  "trayEnabled",
  "trayEnabledDescription",
  "trayCloseToTray",
  "trayCloseToTrayDescription",
  "trayHideDockClosed",
  "trayHideDockClosedDescription",
  "trayStatusTextMode",
  "trayStatusTextModeDescription",
  "trayStatusTextMode.icon",
  "trayStatusTextMode.counts",
  "trayStatusTextMode.quota",
  "trayStatusTextMode.today",
  "trayGlobalShortcut",
  "trayGlobalShortcutDescription",
  "trayOpenAtLogin",
  "trayOpenAtLoginDescription",
] as const;

function formatAcceleratorLabel(accelerator: string): string {
  if (!accelerator) return "";
  if (!isMac) return accelerator.replace(/CmdOrCtrl/gi, "Ctrl");
  return accelerator
    .split("+")
    .map((part) => {
      switch (part.trim().toLowerCase()) {
        case "cmdorctrl":
        case "cmd":
        case "command":
        case "super":
        case "meta":
          return "⌘";
        case "ctrl":
        case "control":
          return "⌃";
        case "alt":
        case "option":
          return "⌥";
        case "shift":
          return "⇧";
        case "space":
          return "Space";
        default:
          return part.trim().toUpperCase();
      }
    })
    .join("");
}

function captureAcceleratorFromKeyEvent(event: KeyboardEvent): string | null {
  if (event.isComposing || event.repeat) return null;
  const modifiers: string[] = [];
  if (event.metaKey) modifiers.push(isMac ? "CmdOrCtrl" : "Super");
  if (event.ctrlKey) modifiers.push(isMac ? "Ctrl" : "CmdOrCtrl");
  if (event.altKey) modifiers.push("Alt");
  if (event.shiftKey) modifiers.push("Shift");
  if (modifiers.length === 0) return null;

  let key = "";
  if (event.code === "Space" || event.key === " ") {
    key = "Space";
  } else if (/^Key([A-Z])$/.test(event.code)) {
    key = event.code.slice(3);
  } else if (/^Digit([0-9])$/.test(event.code)) {
    key = event.code.slice(5);
  } else if (/^F([1-9]|1[0-2])$/.test(event.key)) {
    key = event.key;
  } else if (["[", "]", ",", ".", ";", "/", "'", "\\", "`", "=", "-"].includes(event.key)) {
    key = event.key;
  }
  if (!key) return null;
  return [...modifiers, key].join("+");
}

export function DesktopTraySettings() {
  const { t } = useTranslation();
  const [state, setState] = useState<TrayState | null>(null);
  const [error, setError] = useState<Error | null>(null);
  const [saving, setSaving] = useState(false);
  const [recording, setRecording] = useState(false);

  useEffect(() => {
    if (!isDesktopApp()) return;
    let active = true;
    const off = desktopEvents.leverTrayState.on((next) => {
      if (active) setState(next);
    });
    void Tray.state()
      .then((initial) => {
        if (active) setState(initial);
      })
      .catch(() => undefined);
    return () => {
      active = false;
      off();
    };
  }, []);

  const updatePrefs = async (patch: Partial<TrayPreferences>) => {
    if (!state) return;
    setSaving(true);
    setError(null);
    try {
      const next = await Tray.setPreferences({
        ...state.preferences,
        ...patch,
      });
      setState(next);
    } catch (err) {
      setError(err instanceof Error ? err : new Error(String(err)));
    } finally {
      setSaving(false);
    }
  };

  useEffect(() => {
    if (!recording) return;
    const onKeyDown = (event: KeyboardEvent) => {
      event.preventDefault();
      event.stopPropagation();
      if (event.key === "Escape") {
        setRecording(false);
        return;
      }
      const captured = captureAcceleratorFromKeyEvent(event);
      if (!captured) return;
      setRecording(false);
      void updatePrefs({ globalShortcut: captured });
    };
    const onBlur = () => setRecording(false);
    window.addEventListener("keydown", onKeyDown, true);
    window.addEventListener("blur", onBlur);
    return () => {
      window.removeEventListener("keydown", onKeyDown, true);
      window.removeEventListener("blur", onBlur);
    };
  });

  if (!isDesktopApp() || !state?.supported) return null;

  const { preferences } = state;
  const darwin = state.platform === "darwin";

  const toggleOpenAtLogin = async (enabled: boolean) => {
    setSaving(true);
    setError(null);
    try {
      const next = await Tray.setOpenAtLogin(enabled);
      setState(next);
    } catch (err) {
      setError(err instanceof Error ? err : new Error(String(err)));
    } finally {
      setSaving(false);
    }
  };

  return (
    <SettingsGroup
      title={t(darwin ? "settings.traySection" : "settings.traySectionWindows")}
    >
      <SettingsRow
        id="settings-tray-enabled"
        title={t(darwin ? "settings.trayEnabled" : "settings.trayEnabledWindows")}
        description={t(
          darwin
            ? "settings.trayEnabledDescription"
            : "settings.trayEnabledDescriptionWindows",
        )}
      >
        <Switch
          id="settings-tray-enabled"
          checked={preferences.enabled}
          disabled={saving}
          onCheckedChange={(enabled) =>
            void updatePrefs({
              enabled,
              closeToTray: enabled ? true : false,
            })
          }
        />
      </SettingsRow>

      <SettingsRow
        id="settings-tray-close"
        title={t(
          darwin
            ? "settings.trayCloseToTray"
            : "settings.trayCloseToTrayWindows",
        )}
        description={t("settings.trayCloseToTrayDescription")}
      >
        <Switch
          id="settings-tray-close"
          checked={preferences.closeToTray}
          disabled={saving || !preferences.enabled}
          onCheckedChange={(closeToTray) => void updatePrefs({ closeToTray })}
        />
      </SettingsRow>

      {darwin && (
        <SettingsRow
          id="settings-tray-hide-dock"
          title={t("settings.trayHideDockClosed")}
          description={t("settings.trayHideDockClosedDescription")}
        >
          <Switch
            id="settings-tray-hide-dock"
            checked={preferences.hideDockClosed}
            disabled={saving || !preferences.enabled || !preferences.closeToTray}
            onCheckedChange={(hideDockClosed) =>
              void updatePrefs({ hideDockClosed })
            }
          />
        </SettingsRow>
      )}

      {darwin && (
        <SettingsChoiceRow
          title={t("settings.trayStatusTextMode")}
          description={t("settings.trayStatusTextModeDescription")}
          value={preferences.statusTextMode}
          disabled={saving || !preferences.enabled}
          onChange={(statusTextMode) => void updatePrefs({ statusTextMode })}
          options={STATUS_TEXT_MODES.map((value) => ({
            value,
            label: t(`settings.trayStatusTextMode.${value}`),
          }))}
        />
      )}

      <SettingsRow
        title={t("settings.trayGlobalShortcut")}
        description={t("settings.trayGlobalShortcutDescription")}
      >
        <div className="flex flex-wrap items-center justify-end gap-1.5">
          {GLOBAL_SHORTCUT_PRESETS.map((preset) => (
            <Button
              key={preset.value}
              type="button"
              size="sm"
              variant={
                preferences.globalShortcut === preset.value
                  ? "secondary"
                  : "outline"
              }
              disabled={saving}
              onClick={() =>
                void updatePrefs({
                  globalShortcut:
                    preferences.globalShortcut === preset.value
                      ? ""
                      : preset.value,
                })
              }
            >
              {preset.label}
            </Button>
          ))}
          <Button
            type="button"
            size="sm"
            variant={recording ? "default" : "outline"}
            disabled={saving}
            onClick={() => setRecording((prev) => !prev)}
          >
            {recording
              ? t("settings.trayShortcutRecording")
              : preferences.globalShortcut &&
                  !GLOBAL_SHORTCUT_PRESETS.some(
                    (p) => p.value === preferences.globalShortcut,
                  )
                ? formatAcceleratorLabel(preferences.globalShortcut)
                : t("settings.trayShortcutCustom")}
          </Button>
          {preferences.globalShortcut && (
            <Button
              type="button"
              size="icon-sm"
              variant="ghost"
              disabled={saving}
              aria-label={t("settings.trayShortcutClear")}
              title={t("settings.trayShortcutClear")}
              onClick={() => void updatePrefs({ globalShortcut: "" })}
            >
              <X className="size-3.5" />
            </Button>
          )}
        </div>
      </SettingsRow>

      {state.globalShortcutError && (
        <div className="px-4 pb-3">
          <ErrorNotice error={new Error(state.globalShortcutError)} />
        </div>
      )}

      <SettingsRow
        id="settings-tray-open-at-login"
        title={t("settings.trayOpenAtLogin")}
        description={
          state.openAtLoginSupported
            ? t("settings.trayOpenAtLoginDescription")
            : t("settings.trayOpenAtLoginPackaged")
        }
      >
        <Switch
          id="settings-tray-open-at-login"
          checked={state.openAtLogin}
          disabled={saving || !state.openAtLoginSupported}
          onCheckedChange={(enabled) => void toggleOpenAtLogin(enabled)}
        />
      </SettingsRow>

      {(error || state.openAtLoginError) && (
        <div className="px-4 pb-3">
          <ErrorNotice
            error={error ?? new Error(state.openAtLoginError)}
          />
        </div>
      )}
    </SettingsGroup>
  );
}
