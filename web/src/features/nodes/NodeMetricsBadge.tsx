import { useQuery } from "@tanstack/react-query";
import { Cpu, HardDrive, MemoryStick } from "lucide-react";
import type { SystemMetrics } from "@/api/types.gen";
import { cn } from "@/lib/utils";
import { nodeApi } from "./nodes";

function formatGB(bytes: number): string {
  if (!bytes || bytes <= 0) return "0G";
  const gb = bytes / (1024 * 1024 * 1024);
  return gb >= 100 ? `${Math.round(gb)}G` : `${gb.toFixed(1)}G`;
}

export function NodeMetricsBadge({
  nodeId,
  online,
}: {
  nodeId: string;
  online: boolean;
}) {
  const { data } = useQuery({
    queryKey: ["node-system-metrics", nodeId],
    queryFn: () => nodeApi<SystemMetrics>(nodeId, "/system/metrics"),
    enabled: online && !!nodeId,
    refetchInterval: online ? 30_000 : false,
    retry: false,
    staleTime: 15_000,
  });

  if (!online || !data) return null;

  const diskPct =
    data.diskTotalBytes > 0
      ? Math.round((data.diskUsedBytes / data.diskTotalBytes) * 100)
      : 0;
  const lowDisk = data.diskTotalBytes > 0 && diskPct >= 90;

  return (
    <div
      className="hidden items-center gap-2.5 text-[11px] tabular-nums text-muted-foreground lg:inline-flex"
      title={`CPU ${data.cpuUsagePercent.toFixed(0)}% (load ${data.loadAvg1.toFixed(2)}) · RAM ${formatGB(data.memUsedBytes)}/${formatGB(data.memTotalBytes)} · Disk ${formatGB(data.diskUsedBytes)}/${formatGB(data.diskTotalBytes)}`}
    >
      <span className="inline-flex items-center gap-1">
        <Cpu className="size-3 shrink-0" />
        <span>{Math.round(data.cpuUsagePercent)}%</span>
      </span>
      {data.memTotalBytes > 0 && (
        <span className="inline-flex items-center gap-1">
          <MemoryStick className="size-3 shrink-0" />
          <span>
            {formatGB(data.memUsedBytes)}/{formatGB(data.memTotalBytes)}
          </span>
        </span>
      )}
      {data.diskTotalBytes > 0 && (
        <span
          className={cn(
            "inline-flex items-center gap-1",
            lowDisk && "font-medium text-(--status-attention)",
          )}
        >
          <HardDrive className="size-3 shrink-0" />
          <span>{diskPct}%</span>
        </span>
      )}
    </div>
  );
}
