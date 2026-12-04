import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "@/api/client";
import type { SandboxSettings, SandboxStatus } from "@/api/types.gen";

export const defaultSandboxStatus: SandboxStatus = {
  supported: false,
  backend: "unsupported",
  settings: {
    agentSandbox: false,
    pluginSandbox: false,
  },
};

export function useSandboxStatus(enabled = true) {
  return useQuery({
    queryKey: ["sandbox-settings"],
    queryFn: () => api<SandboxStatus>("/settings/sandbox"),
    enabled,
  });
}

export function useSaveSandboxSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (settings: SandboxSettings) =>
      api<SandboxStatus>("/settings/sandbox", settings, "PUT"),
    onSuccess: (status) => {
      qc.setQueryData(["sandbox-settings"], status);
    },
  });
}
