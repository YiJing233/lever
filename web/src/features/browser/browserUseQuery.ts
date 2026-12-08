import { queryOptions } from "@tanstack/react-query";
import { api, getPeerNode } from "@/api/client";
import type {
  BrowserUseSettings,
  BrowserUseStatus,
  BrowserUseTab,
} from "@/api/types.gen";

export function browserUseQueryKey(peerNodeId = getPeerNode()?.nodeId ?? "local") {
  return ["browser-use", peerNodeId] as const;
}

export function browserUseQueryOptions(
  peerNodeId = getPeerNode()?.nodeId ?? "local",
) {
  return queryOptions({
    queryKey: browserUseQueryKey(peerNodeId),
    queryFn: () => api<BrowserUseStatus>("/browser-use"),
  });
}

export function setBrowserUseEnabled(enabled: boolean) {
  return api<BrowserUseStatus>("/browser-use", { enabled }, "PUT");
}

export function saveBrowserUseSettings(input: BrowserUseSettings) {
  return api<BrowserUseStatus>("/browser-use", input, "PUT");
}

export function startBrowserUse() {
  return api<BrowserUseStatus>("/browser-use/start", {}, "POST");
}

export function stopBrowserUse() {
  return api<BrowserUseStatus>("/browser-use/stop", {}, "POST");
}

export function setBrowserUseOwner(
  owner: "agent" | "human",
  tabId?: string,
) {
  return api<BrowserUseStatus>(
    "/browser-use/control",
    tabId ? { tabId, owner } : { owner },
    "POST",
  );
}

export function createBrowserUseTab(url?: string) {
  return api<BrowserUseTab>("/browser-use/tabs", url ? { url } : {}, "POST");
}

export function closeBrowserUseTab(id: string) {
  return api<{ closed: boolean }>(
    `/browser-use/tabs/${encodeURIComponent(id)}`,
    undefined,
    "DELETE",
  );
}
