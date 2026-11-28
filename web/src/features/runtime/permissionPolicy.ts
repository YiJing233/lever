import type {
  Catalog,
  PermissionInfo,
  PermissionSettings,
} from "@/api/types.gen";

export const AGENT_PERMISSION_POLICIES = [
  "",
  "ask",
  "auto",
  "full_access",
] as const;

export function findPermission(
  catalog: Catalog | null | undefined,
  id?: string,
) {
  return (
    catalog?.permissions.find((option) => option.id === id) ??
    catalog?.legacyPermissions?.find((option) => option.id === id)
  );
}

const normalizePermissionKey = (text: string) =>
  text.toLowerCase().replace(/[\s-]+/g, "_");

export function resolveAgentPermissionForCatalog(
  policy: string | undefined,
  catalog: Catalog | null | undefined,
): string {
  if (!policy) return catalog?.defaultPermission ?? "";
  return catalog?.policyPermissions?.[policy] ?? "";
}

export function isAskPermission(
  catalog: Catalog | null | undefined,
  permission?: string,
): boolean {
  const id = permission || catalog?.defaultPermission || "";
  if (!id) return false;
  const option = findPermission(catalog, id);
  if (option?.mode) {
    return option.mode === "ask" || option.mode === "request_review";
  }
  if (option) {
    const keyId = normalizePermissionKey(option.id);
    const keyName = normalizePermissionKey(option.name);
    return (
      keyId === "ask" ||
      keyId === "request_review" ||
      keyName === "ask" ||
      keyName === "request_review"
    );
  }
  const key = normalizePermissionKey(id);
  return key === "ask" || key === "request_review";
}

const autoUnattendedPermissionModes = [
  "auto",
  "accept_edits",
  "workspace_edit",
  "full_access",
  "bypass_permissions",
];

const yoloUnattendedPermissionModes = [
  "full_access",
  "bypass_permissions",
  "auto",
  "accept_edits",
  "workspace_edit",
];

export function recommendedUnattendedPermission(
  catalog: Catalog | null | undefined,
  defaultMode: PermissionSettings["defaultMode"] = "auto",
): PermissionInfo | undefined {
  const options = catalog?.permissions ?? [];
  const modes =
    defaultMode === "yolo"
      ? yoloUnattendedPermissionModes
      : autoUnattendedPermissionModes;
  for (const mode of modes) {
    const match = options.find((option) => option.mode === mode);
    if (match) return match;
  }
  return options.find((option) => !isAskPermission(catalog, option.id));
}
