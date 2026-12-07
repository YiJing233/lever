import { useMutation, useQuery } from "@tanstack/react-query";
import { api, queryClient } from "@/api/client";
import type { GuardrailSettings } from "@/api/types.gen";

export const defaultGuardrailSettings: GuardrailSettings = {
  enabled: true,
};

export function useGuardrailSettings(enabled = true) {
  return useQuery({
    queryKey: ["guardrail-settings"],
    queryFn: () => api<GuardrailSettings>("/settings/guardrails"),
    enabled,
  });
}

export function useSaveGuardrailSettings() {
  return useMutation({
    mutationFn: (settings: GuardrailSettings) =>
      api<GuardrailSettings>("/settings/guardrails", settings, "PUT"),
    onSuccess: (saved) => {
      queryClient.setQueryData(["guardrail-settings"], saved);
      void queryClient.invalidateQueries({ queryKey: ["overview"] });
    },
  });
}
