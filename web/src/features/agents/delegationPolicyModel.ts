import type {
  DelegationChatMode,
  DelegationPolicy,
  DelegationSettings,
  DelegationVisibility,
  Profile,
} from "../../api/types.gen.ts";

export const delegationVisibilities: readonly DelegationVisibility[] = [
  "silent",
  "running",
  "always",
];

export const delegationChatModes: readonly DelegationChatMode[] = [
  "single",
  "bySender",
  "newChat",
];

export const defaultDelegationSettings: DelegationSettings = {
  defaultPolicy: "none",
  visibility: "silent",
  chatMode: "single",
};

export function effectiveDelegationVisibility(
  defaults?: Pick<DelegationSettings, "visibility">,
): DelegationVisibility {
  if (
    defaults?.visibility === "silent" ||
    defaults?.visibility === "running" ||
    defaults?.visibility === "always"
  ) {
    return defaults.visibility;
  }
  return "silent";
}

export function effectiveDelegationChatMode(
  defaults?: Pick<DelegationSettings, "chatMode">,
): DelegationChatMode {
  if (
    defaults?.chatMode === "single" ||
    defaults?.chatMode === "bySender" ||
    defaults?.chatMode === "newChat"
  ) {
    return defaults.chatMode;
  }
  return "single";
}

export function effectiveDelegationPolicy(
  profile: Pick<Profile, "delegationPolicy" | "delegations">,
  defaults?: DelegationSettings,
): DelegationPolicy {
  if (
    profile.delegationPolicy === "none" ||
    profile.delegationPolicy === "all" ||
    profile.delegationPolicy === "selected"
  ) {
    return profile.delegationPolicy;
  }
  if ((profile.delegations?.length ?? 0) > 0) {
    return "selected";
  }
  if (defaults?.defaultPolicy === "all") {
    return "all";
  }
  return "none";
}

export function canAcceptDelegations(
  profile?: Pick<Profile, "acceptDelegations">,
): boolean {
  return profile?.acceptDelegations !== false;
}

export function allowsRemoteDelegation(
  profile?: Pick<Profile, "allowRemoteDelegation">,
): boolean {
  return profile?.allowRemoteDelegation !== false;
}

export function effectiveMaxDelegationDepth(
  profile?: Pick<Profile, "maxDelegationDepth">,
  defaults?: Pick<DelegationSettings, "maxDepth">,
): 1 | 2 | 3 {
  if (profile?.maxDelegationDepth === 3) return 3;
  if (profile?.maxDelegationDepth === 2) return 2;
  if (profile?.maxDelegationDepth === 1) return 1;
  return defaults?.maxDepth === 3 ? 3 : defaults?.maxDepth === 2 ? 2 : 1;
}
