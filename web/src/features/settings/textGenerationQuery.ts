import { queryOptions } from "@tanstack/react-query";
import { api } from "@/api/client";
import type {
  TextGenerationSettings,
  TextGenerator,
  TextGeneratorInput,
  TextGeneratorModel,
  TextGeneratorModelsInput,
  TextGeneratorTestInput,
  TextGeneratorTestResult,
} from "@/api/types.gen";

export const textGeneratorsQuery = queryOptions({
  queryKey: ["text-generators"],
  queryFn: () => api<TextGenerator[]>("/text-generators"),
});

export const textGenerationSettingsQuery = queryOptions({
  queryKey: ["text-generation-settings"],
  queryFn: () => api<TextGenerationSettings>("/settings/text-generation"),
});

export function fetchTextGeneratorModels(
  id: string,
  refresh = false,
  signal?: AbortSignal,
) {
  const suffix = refresh ? "?refresh=true" : "";
  return api<TextGeneratorModel[]>(
    `/text-generators/${encodeURIComponent(id)}/models${suffix}`,
    undefined,
    "GET",
    signal,
  );
}

export function listTextGeneratorModels(
  input: TextGeneratorModelsInput,
  signal?: AbortSignal,
) {
  return api<TextGeneratorModel[]>(
    "/text-generators/models",
    input,
    "POST",
    signal,
  );
}

export function createTextGenerator(input: TextGeneratorInput) {
  return api<TextGenerator>("/text-generators", input, "POST");
}

export function updateTextGenerator(id: string, input: TextGeneratorInput) {
  return api<TextGenerator>(
    `/text-generators/${encodeURIComponent(id)}`,
    input,
    "PUT",
  );
}

export function setTextGeneratorEnabled(id: string, enabled: boolean) {
  return api<TextGenerator>(
    `/text-generators/${encodeURIComponent(id)}/enabled`,
    { enabled },
    "PATCH",
  );
}

export function deleteTextGenerator(id: string) {
  return api<{ deleted: boolean }>(
    `/text-generators/${encodeURIComponent(id)}`,
    undefined,
    "DELETE",
  );
}

export function testTextGenerator(input: TextGeneratorTestInput) {
  return api<TextGeneratorTestResult>("/text-generators/test", input, "POST");
}

export function saveTextGenerationSettings(input: TextGenerationSettings) {
  return api<TextGenerationSettings>("/settings/text-generation", input, "PUT");
}
