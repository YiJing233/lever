import { api, APIError } from "@/api/client";
export {
  normalizeTerminalId,
  terminalLeaves,
  type SplitDirection,
  type TerminalLayout,
  type TerminalLeaf,
} from "./terminalId";

export type TerminalSummary = {
  id: string;
  agentId: string;
  sessionId?: string;
  cwd: string;
  cols: number;
  rows: number;
  status: "running" | "exited";
  exitCode?: number;
  viewerCount: number;
  createdAt: string;
  updatedAt: string;
};

export function terminalPath(agentId: string, sessionId?: string) {
  const path = `/agents/${encodeURIComponent(agentId)}/terminal`;
  return sessionId
    ? `${path}?sessionId=${encodeURIComponent(sessionId)}`
    : path;
}

export function terminalsPath(agentId: string, sessionId?: string) {
  const path = `/agents/${encodeURIComponent(agentId)}/terminals`;
  return sessionId
    ? `${path}?sessionId=${encodeURIComponent(sessionId)}`
    : path;
}

export async function listTerminals(
  agentId: string,
  sessionId?: string,
): Promise<TerminalSummary[]> {
  try {
    return await api<TerminalSummary[]>(terminalsPath(agentId, sessionId));
  } catch (error) {
    if (error instanceof APIError && (error.status === 404 || error.status === 405)) {
      return [];
    }
    throw error;
  }
}

export function closeTerminals(
  agentId: string,
  sessionId: string | undefined,
  ids: string[],
) {
  return api(terminalPath(agentId, sessionId), { ids }, "DELETE");
}
