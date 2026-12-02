import { lazy, Suspense } from "react";
import { QueryClientProvider } from "@tanstack/react-query";
import { Toaster } from "sonner";
import { bindMobileNodeRequests, queryClient } from "@/api/client";
import { createRoot } from "react-dom/client";
import { isMyGo } from "mygo-runtime";
import { HubApp } from "./HubApp";
import { browserTransport, mobileTransport } from "./client";
import { TooltipProvider } from "@/components/ui/tooltip";
import { PreferencesProvider } from "@/features/settings/Preferences";
import "@/i18n";
import "@/index.css";
import "@/desktop.css";
import "@/features/nodes/node-workspace.css";
import "./hub.css";

const Standalone = lazy(() =>
  import("@/features/nodes/StandaloneWorkspace").then((m) => ({
    default: m.StandaloneWorkspace,
  })),
);

if (isMyGo()) bindMobileNodeRequests(mobileTransport.request);

createRoot(document.getElementById("root")!).render(
  <QueryClientProvider client={queryClient}>
    <PreferencesProvider>
      <TooltipProvider>
        {location.pathname === "/workspace" ? (
          <Suspense fallback={null}>
            <Standalone />
          </Suspense>
        ) : (
          <HubApp transport={isMyGo() ? mobileTransport : browserTransport} />
        )}
        <Toaster
          position="top-right"
          offset={{ top: 52, right: 16 }}
          toastOptions={{ className: "notification-surface" }}
        />
      </TooltipProvider>
    </PreferencesProvider>
  </QueryClientProvider>,
);
