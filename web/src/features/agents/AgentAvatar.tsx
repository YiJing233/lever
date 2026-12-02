import { lazy, Suspense, useState, type CSSProperties } from "react";
import { apiUrl } from "@/api/client";
import { StarterAvatarPreset, type Agent, type Avatar } from "@/api/types.gen";
import { initials } from "@/components/common";
import leverIcon from "../../../../mobile/icon.png";
import { avatarColors } from "./avatarPalette";
import {
  getLoadedAvatarIcons,
  loadAvatarIcons,
  popularAvatarIconMap,
} from "./popularAvatarIcons";

const AvatarIcon = lazy(() =>
  loadAvatarIcons().then((module) => ({ default: module.AvatarIcon })),
);

const avatarImageIdPattern = /^[a-f0-9]{64}$/;

export function avatarImageSrc(avatar?: Avatar) {
  if (!avatar) return undefined;
  if (avatar.kind === "image" && avatarImageIdPattern.test(avatar.value))
    return apiUrl(`/avatars/${avatar.value}`);
  if (avatar.kind === "preset" && avatar.value === StarterAvatarPreset)
    return leverIcon;
  return undefined;
}

export function AgentAvatar({
  agent,
  size = "default",
}: {
  agent: Pick<Agent, "id" | "name" | "avatar">;
  size?: "default" | "sm" | "xs";
}) {
  const { avatar } = agent;
  const imageSrc = avatarImageSrc(avatar);
  const [failedSrc, setFailedSrc] = useState<string>();
  const showImage = !!imageSrc && failedSrc !== imageSrc;
  const color = avatar?.color;
  const preset =
    !showImage && color && Object.hasOwn(avatarColors, color)
      ? avatarColors[color as keyof typeof avatarColors]
      : undefined;
  const style = showImage
    ? undefined
    : (preset ?? {
        "--avatar-hue":
          Array.from(agent.id).reduce(
            (hash, char) => (hash * 31 + char.charCodeAt(0)) >>> 0,
            0,
          ) % 360,
      });
  const DirectIcon =
    !showImage && avatar?.kind === "lucide"
      ? (popularAvatarIconMap[avatar.value] ??
        getLoadedAvatarIcons()?.resolveAvatarIcon(avatar.value))
      : undefined;
  const fallback = showImage || DirectIcon ? "" : initials(agent.name) || "AG";
  return (
    <span
      className="agent-avatar"
      data-size={size}
      data-kind={showImage ? avatar?.kind : imageSrc ? undefined : avatar?.kind}
      data-avatar-color={preset ? color : undefined}
      style={style as CSSProperties | undefined}
      aria-hidden="true"
    >
      {showImage ? (
        <img
          src={imageSrc}
          alt=""
          draggable={false}
          className="agent-avatar-image"
          onError={() => setFailedSrc(imageSrc)}
        />
      ) : DirectIcon ? (
        <DirectIcon strokeWidth={1.9} />
      ) : avatar?.kind === "lucide" ? (
        <Suspense fallback={fallback}>
          <AvatarIcon name={avatar.value} strokeWidth={1.9} />
        </Suspense>
      ) : (
        (!imageSrc && avatar?.value) || fallback
      )}
    </span>
  );
}
