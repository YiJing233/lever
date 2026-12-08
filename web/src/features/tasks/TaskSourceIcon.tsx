import {
  Layers,
  ListTodo,
  NotebookPen,
  Rss,
  UserRound,
  Zap,
} from "lucide-react";
import larkMark from "@/features/plugins/icons/lark.svg";
import { cn } from "@/lib/utils";

export function TaskSourceIcon({
  pluginId,
  contributionId,
  source,
  size = 15,
  className,
}: {
  pluginId?: string;
  contributionId?: string;
  source?: string;
  size?: number;
  className?: string;
}) {
  const key = (contributionId || source || "").toLowerCase();
  const pid = (pluginId || "").toLowerCase();

  if (pid === "lever.github" || key === "github") {
    return (
      <svg
        data-source-icon="github"
        viewBox="0 0 24 24"
        width={size}
        height={size}
        fill="currentColor"
        fillRule="evenodd"
        aria-hidden="true"
        className={cn("shrink-0", className)}
      >
        <path d="M12 0c6.63 0 12 5.276 12 11.79-.001 5.067-3.29 9.567-8.175 11.187-.6.118-.825-.25-.825-.56 0-.398.015-1.665.015-3.242 0-1.105-.375-1.813-.81-2.181 2.67-.295 5.475-1.297 5.475-5.822 0-1.297-.465-2.344-1.23-3.169.12-.295.54-1.503-.12-3.125 0 0-1.005-.324-3.3 1.209a11.32 11.32 0 00-3-.398c-1.02 0-2.04.133-3 .398-2.295-1.518-3.3-1.209-3.3-1.209-.66 1.622-.24 2.83-.12 3.125-.765.825-1.23 1.887-1.23 3.169 0 4.51 2.79 5.527 5.46 5.822-.345.294-.66.81-.765 1.577-.69.31-2.415.81-3.495-.973-.225-.354-.9-1.223-1.845-1.209-1.005.015-.405.56.015.781.51.28 1.095 1.327 1.23 1.666.24.663 1.02 1.93 4.035 1.385 0 .988.015 1.916.015 2.196 0 .31-.225.664-.825.56C3.303 21.374-.003 16.867 0 11.791 0 5.276 5.37 0 12 0z" />
      </svg>
    );
  }

  if (
    pid === "lever.lark-todos" ||
    pid === "lever.feishu" ||
    key === "lark-todos" ||
    key === "feishu" ||
    key === "lark"
  ) {
    return (
      <img
        data-source-icon="lark"
        src={larkMark}
        alt=""
        width={size}
        height={size}
        aria-hidden="true"
        className={cn("shrink-0", className)}
      />
    );
  }

  if (key === "meego" || pid.includes("meego")) {
    return (
      <Layers
        data-source-icon="meego"
        width={size}
        height={size}
        aria-hidden="true"
        className={cn("shrink-0", className)}
      />
    );
  }

  if (key === "written" || key === "note") {
    return (
      <NotebookPen
        width={size}
        height={size}
        aria-hidden="true"
        className={cn("shrink-0", className)}
      />
    );
  }

  if (key === "agent") {
    return (
      <UserRound
        width={size}
        height={size}
        aria-hidden="true"
        className={cn("shrink-0", className)}
      />
    );
  }

  if (key === "workitem" || key === "manual") {
    return (
      <ListTodo
        width={size}
        height={size}
        aria-hidden="true"
        className={cn("shrink-0", className)}
      />
    );
  }

  if (key === "automation") {
    return (
      <Zap
        width={size}
        height={size}
        aria-hidden="true"
        className={cn("shrink-0", className)}
      />
    );
  }

  return (
    <Rss
      width={size}
      height={size}
      aria-hidden="true"
      className={cn("shrink-0", className)}
    />
  );
}
