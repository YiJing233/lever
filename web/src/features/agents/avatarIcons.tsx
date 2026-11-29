// Keep the full library in one lazy chunk, loaded only for icon search or non-popular saved avatars.
import {
  icons,
  CircleHelp,
  type LucideIcon,
  type LucideProps,
} from "lucide-react";

export { popularAvatarIcons } from "./popularAvatarIcons";

export const avatarIconNames = Object.keys(icons);
export const avatarIconEntries = avatarIconNames.map((name) => ({
  name,
  lower: name.toLowerCase(),
}));

export function resolveAvatarIcon(name: string): LucideIcon {
  return (
    (icons[name as keyof typeof icons] as LucideIcon | undefined) ?? CircleHelp
  );
}

export function AvatarIcon({
  name,
  ...props
}: LucideProps & { name: string }) {
  const Icon = resolveAvatarIcon(name);
  return <Icon {...props} />;
}
