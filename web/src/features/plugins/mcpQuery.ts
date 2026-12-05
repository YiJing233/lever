import { queryOptions } from "@tanstack/react-query";
import { api } from "@/api/client";
import type { MCPServer, MCPServerInput } from "@/api/types.gen";

export const mcpServersQuery = queryOptions({
  queryKey: ["mcp-servers"],
  queryFn: () => api<MCPServer[]>("/mcp-servers"),
});

export function createMcpServer(input: MCPServerInput) {
  return api<MCPServer>("/mcp-servers", input, "POST");
}

export function updateMcpServer(id: string, input: MCPServerInput) {
  return api<MCPServer>(`/mcp-servers/${encodeURIComponent(id)}`, input, "PUT");
}

export function setMcpServerEnabled(id: string, enabled: boolean) {
  return api<MCPServer>(
    `/mcp-servers/${encodeURIComponent(id)}/enabled`,
    { enabled },
    "PATCH",
  );
}

export function deleteMcpServer(id: string) {
  return api<{ deleted: boolean }>(
    `/mcp-servers/${encodeURIComponent(id)}`,
    undefined,
    "DELETE",
  );
}

export function probeMcpServer(id: string) {
  return api<MCPServer>(
    `/mcp-servers/${encodeURIComponent(id)}/probe`,
    {},
    "POST",
  );
}
