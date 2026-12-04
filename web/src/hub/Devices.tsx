import { useEffect, useMemo, useState } from "react";
import { call } from "mygo-runtime";
import { useQuery } from "@tanstack/react-query";
import { QRCodeSVG } from "qrcode.react";
import { toast } from "sonner";
import {
  Check,
  Copy,
  Laptop,
  LogOut,
  Monitor,
  Moon,
  QrCode,
  RefreshCw,
  Server,
  Smartphone,
  Sun,
  Terminal,
  Trash2,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import {
  SettingsChoiceRow,
  SettingsGroup,
  SettingsRow,
} from "@/features/settings/SettingsControls";
import {
  chatFontSizes,
  chatWidths,
  sendShortcuts,
  usePreferences,
} from "@/features/settings/Preferences";
import { isMac } from "@/features/settings/shortcuts";
import type { Device, PushSettings } from "@/api/hub.gen";
import type { Theme } from "@/hooks/useTheme";
import { deviceLink } from "./client";
import { deviceStatus, type Workspace } from "./HubApp";
import { HubDeviceIcon, LeverMark, roleLabel } from "./ui";
import {
  disableBrowserWebPush,
  enableBrowserWebPush,
  isWebPushSupported,
} from "./webPush";

const ACCESS_LABELS: Record<string, string> = {
  chat: "对话",
  workspace: "工作区",
  admin: "管理",
};

const WIDTH_LABELS: Record<(typeof chatWidths)[number], string> = {
  comfortable: "适中",
  wide: "较宽",
  full: "铺满",
};

export type DeviceFilterKind =
  | "all"
  | "online"
  | "offline"
  | "executors"
  | "controllers";

export type HubSettingsSection =
  | "all"
  | "general"
  | "notifications"
  | "sessions"
  | "account";

export function DevicesPanel({
  ws,
  devices,
  ownDevice,
  spaceName,
  filter = "all",
  search = "",
  pairOpen,
  onPairOpenChange,
}: {
  ws: Workspace;
  devices: Device[];
  ownDevice: string;
  spaceName: string;
  filter?: DeviceFilterKind;
  search?: string;
  pairOpen: boolean;
  onPairOpenChange: (open: boolean) => void;
}) {
  const [role, setRole] = useState("workstation");
  const [ticket, setTicket] = useState<{
    code: string;
    expires: number;
    tlsPin?: string;
  }>();
  const [copiedKey, setCopiedKey] = useState("");
  const [editingId, setEditingId] = useState<string>();
  const [confirmRevokeId, setConfirmRevokeId] = useState<string>();
  const [nowSec, setNowSec] = useState(() => Math.floor(Date.now() / 1000));

  useEffect(() => {
    if (!pairOpen) return;
    setNowSec(Math.floor(Date.now() / 1000));
    const timer = setInterval(
      () => setNowSec(Math.floor(Date.now() / 1000)),
      1000,
    );
    return () => clearInterval(timer);
  }, [pairOpen]);

  const copy = async (text: string, key: string, message = "已复制到剪贴板") => {
    try {
      await navigator.clipboard.writeText(text);
      setCopiedKey(key);
      toast.success(message);
      setTimeout(() => setCopiedKey(""), 1800);
    } catch {
      toast.error("复制失败");
    }
  };

  const generateTicket = (nextRole: string) => {
    void ws.act(async () =>
      setTicket(
        await ws.transport.request(ws.path + "/tickets", "POST", {
          role: nextRole,
        }),
      ),
    );
  };

  const isDirect = ws.transport.kind === "mobile" && !ws.origin;

  useEffect(() => {
    if (pairOpen && !isDirect && !ticket) {
      generateTicket(role);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pairOpen, isDirect]);

  const onlineCount = devices.filter((d) => d.online && !d.revoked).length;
  const nonRevokedCount = devices.filter((d) => !d.revoked).length;

  const visibleDevices = useMemo(() => {
    const q = search.trim().toLowerCase();
    return [...devices]
      .filter((d) => {
        if (filter === "online" && (d.revoked || !d.online)) return false;
        if (filter === "offline" && (d.revoked || d.online)) return false;
        if (filter === "executors" && (d.revoked || d.role === "controller"))
          return false;
        if (filter === "controllers" && (d.revoked || d.role !== "controller"))
          return false;
        if (
          q &&
          !d.name.toLowerCase().includes(q) &&
          !(d.platform || "").toLowerCase().includes(q) &&
          !d.id.toLowerCase().includes(q)
        ) {
          return false;
        }
        return true;
      })
      .sort((a, b) => {
        if (a.id === ownDevice) return -1;
        if (b.id === ownDevice) return 1;
        if (a.revoked !== b.revoked) return a.revoked ? 1 : -1;
        if (a.online !== b.online) return a.online ? -1 : 1;
        return a.name.localeCompare(b.name);
      });
  }, [devices, filter, search, ownDevice]);

  const link = ticket ? deviceLink(ws.origin, ticket.code, ticket.tlsPin) : "";
  const cliCommand = ticket
    ? `lever remote pair --hub ${ws.origin}${ticket.tlsPin ? ` --tls-pin ${ticket.tlsPin}` : ""} --code-stdin${role === "executor" ? " --no-control" : ""} --access admin --expose-all`
    : "";
  const ticketExpired = !!ticket && ticket.expires <= nowSec;

  const filterHeading: Record<DeviceFilterKind, string> = {
    all: "设备",
    online: "在线设备",
    offline: "离线设备",
    executors: "工作机与执行机",
    controllers: "控制端",
  };

  return (
    <div className="settings-scroll">
      <div className="settings-content">
        <section className="settings-category">
          {/* Header aligned with Desktop RemoteDevices.tsx */}
          <div className="hub-heading-clearance flex flex-wrap items-start justify-between gap-4">
            <div className="min-w-0 flex-1">
              <h1 className="text-[length:var(--page-title-size)] leading-[1.4] font-semibold tracking-[-0.025em]">
                {filterHeading[filter]}
              </h1>
              <p className="mt-1 text-[13px] text-muted-foreground">
                {spaceName} · {isDirect ? "局域网直连（免 Hub）· " : ""}
                {onlineCount} / {nonRevokedCount} 台在线
              </p>
            </div>
            {!isDirect && (
              <Button
                type="button"
                size="sm"
                onClick={() => onPairOpenChange(true)}
              >
                <QrCode data-icon="inline-start" />
                配对新设备
              </Button>
            )}
          </div>

          {isDirect && (
            <div className="panel-surface px-5 py-3.5 text-xs leading-relaxed text-muted-foreground">
              当前已通过同 Wi-Fi 局域网直连此电脑（无需部署
              Hub）。如需在电脑端调整可访问的 Agent
              范围或移除设备，请前往电脑「设置 → 远程与设备」。
            </div>
          )}

          {/* Pairing Dialog aligned with Desktop */}
          {!isDirect && (
            <Dialog open={pairOpen} onOpenChange={onPairOpenChange}>
              <DialogContent className="dialog-surface sm:max-w-lg">
                <DialogHeader>
                  <DialogTitle>添加设备到此空间</DialogTitle>
                  <DialogDescription>
                    选择新设备的角色并生成一次性配对码（10 分钟内有效）。
                  </DialogDescription>
                </DialogHeader>
                <div className="flex flex-col gap-4">
                  <ToggleGroup
                    type="single"
                    variant="outline"
                    spacing={0}
                    className="w-full"
                    value={role}
                    onValueChange={(v) => {
                      if (v) {
                        setRole(v);
                        setTicket(undefined);
                        generateTicket(v);
                      }
                    }}
                  >
                    <ToggleGroupItem value="controller" className="flex-1">
                      <Smartphone data-icon="inline-start" />
                      手机控制端
                    </ToggleGroupItem>
                    <ToggleGroupItem value="workstation" className="flex-1">
                      <Laptop data-icon="inline-start" />
                      电脑工作机
                    </ToggleGroupItem>
                    <ToggleGroupItem value="executor" className="flex-1">
                      <Server data-icon="inline-start" />
                      服务器执行机
                    </ToggleGroupItem>
                  </ToggleGroup>

                  {ticket ? (
                    <div className="flex flex-col items-center gap-4 sm:flex-row sm:items-start">
                      {role !== "executor" && (
                        <div
                          className={`shrink-0 rounded-xl border border-(--surface-border) bg-white p-3 ${
                            ticketExpired ? "opacity-40" : ""
                          }`}
                        >
                          <QRCodeSVG value={link} size={148} marginSize={1} />
                        </div>
                      )}
                      <div className="flex min-w-0 flex-1 flex-col gap-2.5">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-mono text-lg font-semibold tracking-wider tabular-nums">
                            {ticket.code}
                          </span>
                          <Badge
                            variant={ticketExpired ? "destructive" : "outline"}
                            className="tabular-nums"
                          >
                            {ticketExpired
                              ? "已过期，请刷新"
                              : `${new Date(ticket.expires * 1000).toLocaleTimeString()} 失效`}
                          </Badge>
                        </div>
                        {role === "executor" ? (
                          <pre className="overflow-x-auto rounded-lg border border-(--surface-border) bg-(--panel-background) p-2.5 font-mono text-xs leading-relaxed">
                            {cliCommand}
                          </pre>
                        ) : (
                          <p className="text-xs leading-relaxed text-muted-foreground">
                            {role === "controller"
                              ? "在另一台手机的 Lever 中扫码或粘贴配对链接即可加入。"
                              : "在电脑 Lever「设置 → 远程与设备」粘贴配对链接，或用手机直接扫码加入。"}
                          </p>
                        )}
                        <div className="flex flex-wrap items-center gap-2">
                          <Button
                            type="button"
                            size="sm"
                            disabled={ticketExpired}
                            onClick={() =>
                              void copy(
                                role === "executor" ? cliCommand : link,
                                "ticket",
                                role === "executor"
                                  ? "已复制 CLI 命令"
                                  : "已复制配对链接",
                              )
                            }
                          >
                            {copiedKey === "ticket" ? (
                              <Check data-icon="inline-start" />
                            ) : role === "executor" ? (
                              <Terminal data-icon="inline-start" />
                            ) : (
                              <Copy data-icon="inline-start" />
                            )}
                            {copiedKey === "ticket"
                              ? "已复制"
                              : role === "executor"
                                ? "复制 CLI 命令"
                                : "复制配对链接"}
                          </Button>
                          {role === "executor" && (
                            <Button
                              type="button"
                              size="sm"
                              variant="outline"
                              disabled={ticketExpired}
                              onClick={() =>
                                void copy(
                                  ticket.code,
                                  "ticket-code",
                                  "已复制配对码",
                                )
                              }
                            >
                              {copiedKey === "ticket-code" ? (
                                <Check data-icon="inline-start" />
                              ) : (
                                <Copy data-icon="inline-start" />
                              )}
                              {copiedKey === "ticket-code"
                                ? "已复制"
                                : "复制配对码"}
                            </Button>
                          )}
                          <Button
                            type="button"
                            size="sm"
                            variant="outline"
                            onClick={() => generateTicket(role)}
                          >
                            <RefreshCw data-icon="inline-start" />
                            刷新
                          </Button>
                        </div>
                      </div>
                    </div>
                  ) : (
                    <div className="flex items-center justify-between gap-2 py-2 text-xs text-muted-foreground">
                      <span>正在生成一次性配对码…</span>
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        onClick={() => generateTicket(role)}
                      >
                        生成配对码
                      </Button>
                    </div>
                  )}
                </div>
              </DialogContent>
            </Dialog>
          )}

          {/* Current Device ID */}
          {ownDevice && (
            <SettingsGroup title="本机信息">
              <SettingsRow
                title="本机设备 ID"
                description="用于在配对设备列表中识别当前设备。"
              >
                <div className="flex items-center gap-2">
                  <code className="max-w-48 truncate rounded-md bg-muted px-2 py-1 font-mono text-xs text-muted-foreground">
                    {ownDevice}
                  </code>
                  <Button
                    type="button"
                    size="icon-sm"
                    variant="outline"
                    aria-label="复制设备 ID"
                    title="复制设备 ID"
                    onClick={() =>
                      void copy(ownDevice, "own", "已复制设备 ID")
                    }
                  >
                    {copiedKey === "own" ? <Check /> : <Copy />}
                  </Button>
                </div>
              </SettingsRow>
            </SettingsGroup>
          )}

          {/* Paired Devices List */}
          <section className="settings-section">
            <h3>已配对设备 ({visibleDevices.length})</h3>
            {visibleDevices.length === 0 ? (
              <Empty className="panel-surface py-10">
                <EmptyHeader>
                  <EmptyTitle>
                    {devices.length === 0
                      ? "暂无已配对设备"
                      : "没有符合条件的设备"}
                  </EmptyTitle>
                  <EmptyDescription>
                    {devices.length === 0
                      ? "点击右上角「配对新设备」添加第一台电脑、云主机或手机。"
                      : "尝试切换左侧筛选或清空搜索关键词。"}
                  </EmptyDescription>
                </EmptyHeader>
                {devices.length === 0 && !isDirect && (
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={() => onPairOpenChange(true)}
                  >
                    <QrCode data-icon="inline-start" />
                    配对新设备
                  </Button>
                )}
              </Empty>
            ) : (
              <div className="panel-surface divide-y divide-(--surface-border) overflow-hidden">
                {visibleDevices.map((d) => {
                  const isSelf = d.id === ownDevice;
                  const isEditing = editingId === d.id;
                  return (
                    <div
                      key={d.id}
                      className="flex flex-col gap-3 px-5 py-3.5"
                    >
                      <div className="flex items-center justify-between gap-4">
                        <div className="flex min-w-0 flex-1 items-center gap-3">
                          <span className="flex size-8 shrink-0 items-center justify-center rounded-lg border border-(--surface-border) bg-background text-muted-foreground">
                            <HubDeviceIcon
                              platform={d.platform}
                              role={d.role}
                              className="size-4"
                            />
                          </span>
                          <div className="min-w-0 flex-1">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <span className="truncate text-[14px] font-medium">
                                {d.name}
                              </span>
                              {isSelf && (
                                <Badge variant="secondary">本机</Badge>
                              )}
                              <Badge
                                variant={
                                  d.revoked
                                    ? "destructive"
                                    : d.online && !d.draining
                                      ? "secondary"
                                      : "outline"
                                }
                              >
                                {d.online && !d.revoked && !d.draining && (
                                  <span className="size-1.5 rounded-full bg-emerald-500" />
                                )}
                                {deviceStatus(d)}
                              </Badge>
                              {d.node?.accessLevel &&
                                d.node.accessLevel !== "none" &&
                                d.role !== "controller" && (
                                  <Badge variant="outline">
                                    {ACCESS_LABELS[d.node.accessLevel] ??
                                      d.node.accessLevel}
                                  </Badge>
                                )}
                              {d.node?.requireApproval && (
                                <Badge variant="outline">需本机确认</Badge>
                              )}
                            </div>
                            <div className="mt-0.5 text-xs text-muted-foreground">
                              {[
                                roleLabel(d.role),
                                d.platform || "unknown",
                                d.node?.leverVersion,
                                `同步版本 ${d.version}`,
                              ]
                                .filter(Boolean)
                                .join(" · ")}
                            </div>
                          </div>
                        </div>

                        {!d.revoked && !isDirect && (
                          <Button
                            type="button"
                            size="sm"
                            variant="ghost"
                            onClick={() => {
                              setEditingId(isEditing ? undefined : d.id);
                              setConfirmRevokeId(undefined);
                            }}
                          >
                            {isEditing ? "收起" : "管理"}
                          </Button>
                        )}
                      </div>

                      {isEditing && !d.revoked && (
                        <div className="flex flex-col gap-3 rounded-xl border border-(--surface-border) bg-background p-3.5">
                          <form
                            className="flex items-center gap-2"
                            onSubmit={(e) => {
                              e.preventDefault();
                              const name = new FormData(e.currentTarget).get(
                                "name",
                              );
                              void ws.act(async () => {
                                await ws.transport.request(
                                  ws.path + "/devices/" + d.id,
                                  "PATCH",
                                  { name },
                                );
                                setEditingId(undefined);
                                toast.success("设备名称已更新");
                              });
                            }}
                          >
                            <Input
                              key={d.name}
                              aria-label="设备名称"
                              name="name"
                              defaultValue={d.name}
                              className="flex-1"
                            />
                            <Button type="submit" size="sm" variant="outline">
                              改名
                            </Button>
                          </form>

                          <div className="flex flex-wrap items-center justify-between gap-3">
                            {d.role !== "controller" ? (
                              <label className="flex cursor-pointer items-center gap-2 text-xs font-medium">
                                <Switch
                                  checked={d.draining}
                                  onCheckedChange={(draining) =>
                                    void ws.act(async () => {
                                      await ws.transport.request(
                                        ws.path + "/devices/" + d.id,
                                        "PATCH",
                                        { draining },
                                      );
                                    })
                                  }
                                />
                                <span>暂停接单</span>
                              </label>
                            ) : (
                              <span />
                            )}
                            {!isSelf &&
                              (confirmRevokeId === d.id ? (
                                <div className="flex items-center gap-2">
                                  <Button
                                    type="button"
                                    size="sm"
                                    variant="ghost"
                                    onClick={() =>
                                      setConfirmRevokeId(undefined)
                                    }
                                  >
                                    取消
                                  </Button>
                                  <Button
                                    type="button"
                                    size="sm"
                                    variant="destructive"
                                    onClick={() =>
                                      void ws.act(async () => {
                                        await ws.transport.request(
                                          ws.path + "/devices/" + d.id,
                                          "DELETE",
                                        );
                                        setConfirmRevokeId(undefined);
                                        setEditingId(undefined);
                                        toast.success("已撤销设备");
                                      })
                                    }
                                  >
                                    确认撤销
                                  </Button>
                                </div>
                              ) : (
                                <Button
                                  type="button"
                                  size="sm"
                                  variant="destructive"
                                  onClick={() => setConfirmRevokeId(d.id)}
                                >
                                  <Trash2 data-icon="inline-start" />
                                  撤销设备
                                </Button>
                              ))}
                          </div>
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </section>
        </section>
      </div>
    </div>
  );
}

export function ProfilePanel({
  ws,
  logout,
  browser,
  ownDevice,
  spaceName,
  theme,
  onThemeChange,
  section = "all",
}: {
  ws: Workspace;
  logout: () => void;
  browser: boolean;
  ownDevice: string;
  spaceName: string;
  theme: Theme;
  onThemeChange: (next: Theme) => void;
  section?: HubSettingsSection;
}) {
  const { preferences, updatePreferences } = usePreferences();
  const sessions = useQuery({
    queryKey: [ws.key, "sessions"],
    enabled: browser,
    queryFn: () =>
      ws.transport.request<
        { id: string; agent: string; current: boolean; expires: number }[]
      >("/api/sessions"),
  });
  const push = useQuery({
    queryKey: [ws.key, "push"],
    enabled: ws.transport.kind === "mobile",
    queryFn: () => ws.transport.request<PushSettings>(ws.path + "/push"),
  });
  const webPush = useQuery({
    queryKey: [ws.key, "web-push"],
    enabled: browser,
    queryFn: () =>
      ws.transport.request<{
        enabled: boolean;
        notifyRequests: boolean;
        notifyResults: boolean;
        notifyFailures: boolean;
      }>("/api/push/web"),
  });
  const webPushSupported = isWebPushSupported();

  const showGeneral = section === "all" || section === "general";
  const showNotifications =
    (section === "all" || section === "notifications") &&
    (ws.transport.kind === "mobile" || browser);
  const showSessions = (section === "all" || section === "sessions") && browser;
  const showAccount = section === "all" || section === "account";

  return (
    <div className="settings-scroll">
      <div className="settings-content">
        {showGeneral && (
          <section className="settings-category">
            <h2 className="hub-heading-clearance">外观与对话</h2>
            <SettingsGroup title="界面">
              <SettingsRow
                title="外观主题"
                description="跟随系统或固定为浅色、深色界面。"
              >
                <ToggleGroup
                  type="single"
                  variant="outline"
                  spacing={0}
                  value={theme}
                  aria-label="外观主题"
                  onValueChange={(v) => {
                    if (v === "system" || v === "light" || v === "dark") {
                      onThemeChange(v);
                    }
                  }}
                >
                  <ToggleGroupItem value="system">
                    <Monitor data-icon="inline-start" />
                    系统
                  </ToggleGroupItem>
                  <ToggleGroupItem value="light">
                    <Sun data-icon="inline-start" />
                    浅色
                  </ToggleGroupItem>
                  <ToggleGroupItem value="dark">
                    <Moon data-icon="inline-start" />
                    深色
                  </ToggleGroupItem>
                </ToggleGroup>
              </SettingsRow>
            </SettingsGroup>

            <SettingsGroup title="对话阅读">
              <SettingsChoiceRow
                title="发送快捷键"
                description="控制对话输入框中按回车时的行为。"
                value={preferences.sendShortcut}
                onChange={(value) => {
                  const next = sendShortcuts.find((o) => o === value);
                  if (next) updatePreferences({ sendShortcut: next });
                }}
                options={sendShortcuts.map((value) => ({
                  value,
                  label:
                    value === "enter"
                      ? "Enter"
                      : `${isMac ? "⌘" : "Ctrl"} + Enter`,
                }))}
              />
              <SettingsChoiceRow
                title="聊天字号"
                description="调整对话消息与输入框正文的显示字号。"
                value={String(preferences.chatFontSize)}
                onChange={(value) => {
                  const next = chatFontSizes.find((s) => String(s) === value);
                  if (next) updatePreferences({ chatFontSize: next });
                }}
                options={chatFontSizes.map((value) => ({
                  value: String(value),
                  label: value === 14 ? "默认 (14 px)" : `${value} px`,
                }))}
              />
              <SettingsChoiceRow
                title="聊天栏宽"
                description="控制对话消息与输入区的最大阅读宽度。"
                value={preferences.chatWidth}
                onChange={(value) => {
                  const next = chatWidths.find((w) => w === value);
                  if (next) updatePreferences({ chatWidth: next });
                }}
                options={chatWidths.map((value) => ({
                  value,
                  label: WIDTH_LABELS[value],
                }))}
              />
            </SettingsGroup>
          </section>
        )}

        {showNotifications && (
          <section className="settings-category">
            <h2 className="hub-heading-clearance">推送通知</h2>
            {ws.transport.kind === "mobile" && (
              <SettingsGroup title="移动通知">
                <SettingsRow
                  id="hub-push-switch"
                  title="锁屏通知"
                  description={
                    !ws.origin && ws.transport.kind === "mobile"
                      ? "局域网直连模式不支持锁屏推送，接入 Lever Hub 后可开启"
                      : push.data && !push.data.available
                        ? "请在 Hub 配置此平台的推送服务"
                        : "待审批、运行失败与完成时及时推送"
                  }
                >
                  <Switch
                    id="hub-push-switch"
                    aria-label="锁屏通知"
                    checked={push.data?.enabled ?? false}
                    disabled={
                      !push.data || (!push.data.available && !push.data.enabled)
                    }
                    onCheckedChange={(enabled) =>
                      void ws.act(async () => {
                        await call("Mobile.SetPush", enabled);
                        await push.refetch();
                      })
                    }
                  />
                </SettingsRow>
                {push.error && (
                  <p role="alert" className="py-2 text-xs text-destructive">
                    {String(push.error)}
                  </p>
                )}
              </SettingsGroup>
            )}
            {browser && (
              <SettingsGroup title="浏览器后台推送">
                <SettingsRow
                  id="hub-web-push-switch"
                  title="关闭标签页后继续提醒"
                  description={
                    !webPushSupported
                      ? "需要 HTTPS 或 localhost 安全上下文与支持 Web Push 的浏览器"
                      : "即使关闭 Hub 网页标签，待审批、任务失败和完成仍会通过浏览器推送提醒"
                  }
                >
                  <div className="flex items-center gap-2">
                    {webPush.data?.enabled && (
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        onClick={() =>
                          void ws.act(async () => {
                            await ws.transport.request(
                              "/api/push/web/test",
                              "POST",
                            );
                            toast.success("测试推送已发送");
                          })
                        }
                      >
                        发送测试
                      </Button>
                    )}
                    <Switch
                      id="hub-web-push-switch"
                      aria-label="浏览器后台推送"
                      checked={webPush.data?.enabled ?? false}
                      disabled={!webPushSupported || webPush.isLoading}
                      onCheckedChange={(enabled) =>
                        void ws.act(async () => {
                          if (enabled) {
                            await enableBrowserWebPush(
                              ws.transport.request.bind(ws.transport),
                            );
                            toast.success("已开启浏览器后台推送");
                          } else {
                            await disableBrowserWebPush(
                              ws.transport.request.bind(ws.transport),
                            );
                            toast.success("已关闭浏览器后台推送");
                          }
                          await webPush.refetch();
                        })
                      }
                    />
                  </div>
                </SettingsRow>
                {webPush.error && (
                  <p role="alert" className="py-2 text-xs text-destructive">
                    {String(webPush.error)}
                  </p>
                )}
              </SettingsGroup>
            )}
          </section>
        )}

        {showSessions && (
          <section className="settings-category">
            <h2 className="hub-heading-clearance">登录会话</h2>
            <SettingsGroup title="已登录的浏览器会话">
              {(sessions.data?.length ?? 0) === 0 ? (
                <div className="py-6 text-center text-xs text-muted-foreground">
                  暂无活跃会话记录
                </div>
              ) : (
                sessions.data!.map((s) => (
                  <SettingsRow
                    key={s.id}
                    title={
                      <span className="flex items-center gap-2">
                        <span className="truncate">
                          {s.current ? "当前浏览器" : s.agent}
                        </span>
                        {s.current && <Badge variant="secondary">当前</Badge>}
                      </span>
                    }
                    description={`到期：${new Date(s.expires * 1000).toLocaleDateString()}`}
                  >
                    {!s.current && (
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        onClick={() =>
                          void ws.act(async () => {
                            await ws.transport.request(
                              "/api/sessions/" + s.id,
                              "DELETE",
                            );
                            toast.success("会话已撤销");
                          })
                        }
                      >
                        撤销会话
                      </Button>
                    )}
                  </SettingsRow>
                ))
              )}
            </SettingsGroup>
          </section>
        )}

        {showAccount && (
          <section className="settings-category">
            <h2 className="hub-heading-clearance">空间与账号</h2>
            <SettingsGroup title="当前连接">
              <SettingsRow
                title={
                  <span className="flex items-center gap-3">
                    <LeverMark size={36} />
                    <span className="min-w-0">
                      <span className="block truncate font-semibold">
                        {spaceName}
                      </span>
                      <span className="block truncate text-xs font-normal text-muted-foreground">
                        {ws.origin || "局域网直连（免 Hub）"}
                      </span>
                    </span>
                  </span>
                }
              >
                {ownDevice ? (
                  <code className="rounded-md bg-muted px-2 py-1 font-mono text-xs text-muted-foreground">
                    {ownDevice.slice(0, 12)}…
                  </code>
                ) : (
                  <Badge variant="outline">Hub Web</Badge>
                )}
              </SettingsRow>

              {ws.transport.kind !== "host" && (
                <SettingsRow
                  title={browser ? "退出登录" : "解除手机配对"}
                  description={
                    browser
                      ? "清除当前浏览器登录会话，不影响已配对的执行设备。"
                      : "移除本机配对凭证与缓存数据。"
                  }
                >
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    className="text-destructive hover:text-destructive"
                    onClick={logout}
                  >
                    <LogOut data-icon="inline-start" />
                    {browser ? "退出登录" : "解除手机配对"}
                  </Button>
                </SettingsRow>
              )}
            </SettingsGroup>
          </section>
        )}
      </div>
    </div>
  );
}
