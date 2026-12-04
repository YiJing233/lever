import { useMutation, useQuery } from "@tanstack/react-query";
import { api, queryClient } from "@/api/client";
import type { AutoRetrySettings } from "@/api/types.gen";

export const defaultAutoRetrySettings: AutoRetrySettings = {
  enabled: true,
  maxTransientRetries: 5,
  waitForUsageReset: true,
};

export function useAutoRetrySettings(enabled = true) {
  return useQuery({
    queryKey: ["auto-retry-settings"],
    queryFn: () => api<AutoRetrySettings>("/settings/auto-retry"),
    enabled,
  });
}

export function useSaveAutoRetrySettings() {
  return useMutation({
    mutationFn: (settings: AutoRetrySettings) =>
      api<AutoRetrySettings>("/settings/auto-retry", settings, "PUT"),
    onSuccess: (saved) => {
      queryClient.setQueryData(["auto-retry-settings"], saved);
      void queryClient.invalidateQueries({ queryKey: ["overview"] });
    },
  });
}
