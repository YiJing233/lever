import {
  BookOpen,
  Bot,
  Brain,
  Cloud,
  Code,
  Database,
  FlaskConical,
  Folders,
  Gamepad2,
  GitBranch,
  Globe,
  Image,
  Layers,
  Leaf,
  Monitor,
  Music,
  Package,
  Rocket,
  Server,
  ShieldCheck,
  Sparkles,
  Terminal,
  Workflow,
  Wrench,
  type LucideIcon,
} from "lucide-react";

export const popularAvatarIconMap: Record<string, LucideIcon> = {
  Bot,
  Code,
  Terminal,
  Folders,
  Globe,
  Server,
  Database,
  Sparkles,
  Monitor,
  Cloud,
  Package,
  BookOpen,
  FlaskConical,
  ShieldCheck,
  Rocket,
  Gamepad2,
  Music,
  Image,
  GitBranch,
  Workflow,
  Wrench,
  Layers,
  Leaf,
  Brain,
};

export const popularAvatarIcons = Object.keys(popularAvatarIconMap);

export type AvatarIconsModule = typeof import("./avatarIcons");

let loadedModule: AvatarIconsModule | undefined;
let loadingPromise: Promise<AvatarIconsModule> | undefined;

export function getLoadedAvatarIcons() {
  return loadedModule;
}

export function loadAvatarIcons() {
  return (loadingPromise ??= import("./avatarIcons").then((mod) => {
    loadedModule = mod;
    return mod;
  }));
}
