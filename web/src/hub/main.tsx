import { lazy, Suspense } from "react";
import { QueryClientProvider } from "@tanstack/react-query";
import { Toaster } from "sonner";
import { queryClient } from "@/api/client";
import { createRoot } from "react-dom/client";
import { HubApp } from "./HubApp";
import { browserTransport } from "./client";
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
const StandalonePreview = lazy(() =>
  import("@/features/chat/HtmlPreview").then((m) => ({
    default: m.StandaloneHtmlPreview,
  })),
);

createRoot(document.getElementById("root")!).render(
  <QueryClientProvider client={queryClient}>
    <PreferencesProvider>
      <TooltipProvider>
        {location.pathname.startsWith("/view/") ? (
          <Suspense fallback={null}>
            <StandalonePreview hub />
          </Suspense>
        ) : location.pathname === "/workspace" ? (
          <Suspense fallback={null}>
            <Standalone />
          </Suspense>
        ) : (
          <HubApp transport={browserTransport} />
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
