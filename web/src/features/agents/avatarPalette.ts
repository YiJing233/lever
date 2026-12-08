import {
  DefaultAvatarColor,
  DefaultAvatarEmoji,
  type Avatar,
} from "@/api/types.gen";

export const defaultAvatar = {
  kind: "emoji",
  value: DefaultAvatarEmoji,
  color: DefaultAvatarColor,
} satisfies Avatar;

export type MeshGradientSpec = {
  kind: "mesh";
  radials: readonly (readonly [number, number, string, number])[];
  linear: {
    angle: number;
    stops: readonly (readonly [string, number | undefined])[];
  };
};

export type SolidColorSpec = {
  kind: "solid";
  bg: string;
  fg: string;
};

export type AvatarColorSpec = MeshGradientSpec | SolidColorSpec;

function mesh(
  radials: readonly (readonly [number, number, string, number])[],
  angle: number,
  stops: readonly (readonly [string, number | undefined])[],
): MeshGradientSpec {
  return { kind: "mesh", radials, linear: { angle, stops } };
}

function solid(bg: string, fg = "#19191c"): SolidColorSpec {
  return { kind: "solid", bg, fg };
}

function toSwatchStyle(spec: AvatarColorSpec) {
  if (spec.kind === "solid") {
    return { backgroundColor: spec.bg, color: spec.fg };
  }
  const linearStops = spec.linear.stops
    .map(([color, pct]) => (pct === undefined ? color : `${color} ${pct}%`))
    .join(", ");
  const layers = [
    ...spec.radials.map(
      ([x, y, color, stop]) =>
        `radial-gradient(ellipse at ${x}% ${y}%, ${color}, transparent ${stop}%)`,
    ),
    `linear-gradient(${spec.linear.angle}deg, ${linearStops})`,
  ];
  return { backgroundImage: layers.join(", ") };
}

export const avatarPaletteSpecs = {
  "gradient-prism": mesh(
    [
      [30, 20, "#9b7bed", 65],
      [95, 55, "#6fd9ae", 65],
    ],
    25,
    [
      ["#eb824e", 12],
      ["#f0a170", 54],
      ["#aa8de7", undefined],
    ],
  ),
  "gradient-coral": mesh(
    [
      [92, 30, "#ec70bd", 65],
      [68, 85, "#f18e77", 68],
    ],
    105,
    [
      ["#62dcb1", 20],
      ["#84d6aa", 48],
      ["#e393bd", undefined],
    ],
  ),
  "gradient-citrus": mesh(
    [
      [82, 10, "#bce978", 69],
      [55, 94, "#f5a56a", 74],
    ],
    145,
    [
      ["#f7df78", undefined],
      ["#ffd985", undefined],
    ],
  ),
  "gradient-coast": mesh(
    [
      [54, 20, "#f7d38a", 67],
      [94, 47, "#8ae5c3", 65],
    ],
    15,
    [
      ["#6a95f1", 18],
      ["#86b4ee", 55],
      ["#c4d5b2", undefined],
    ],
  ),
  "gradient-sunset": mesh(
    [
      [22, 18, "#ffd48b", 66],
      [94, 52, "#ea7eaf", 65],
    ],
    25,
    [
      ["#ef805f", 14],
      ["#f5a087", 62],
      ["#f3adbd", undefined],
    ],
  ),
  "gradient-jade": mesh(
    [
      [20, 13, "#c2ed8b", 68],
      [96, 45, "#72cbd3", 68],
    ],
    35,
    [
      ["#4bbfa4", 16],
      ["#80d8a4", 63],
      ["#b1e8a0", undefined],
    ],
  ),
  "gradient-glacier": mesh(
    [
      [18, 25, "#92e5ef", 68],
      [90, 24, "#a9a6f4", 68],
    ],
    15,
    [
      ["#6b98f0", 16],
      ["#8eb2f3", 56],
      ["#b3d2f7", undefined],
    ],
  ),
  "gradient-orchid": mesh(
    [
      [91, 27, "#f4a4cd", 72],
      [14, 30, "#b4a1f4", 62],
    ],
    35,
    [
      ["#a07ce9", 12],
      ["#c38ce7", 55],
      ["#e5a9da", undefined],
    ],
  ),
  "gradient-pearl": mesh(
    [
      [24, 16, "#f8e8d7", 68],
      [90, 62, "#b4cbd9", 70],
    ],
    35,
    [
      ["#a79eb7", undefined],
      ["#dfd6df", 63],
      ["#eef0e4", undefined],
    ],
  ),
  "gradient-rose": mesh(
    [
      [24, 16, "#ffcfce", 68],
      [94, 48, "#c879aa", 68],
    ],
    25,
    [
      ["#c46a79", undefined],
      ["#ed99a6", 58],
      ["#efb5ce", undefined],
    ],
  ),
  "gradient-ember": mesh(
    [
      [76, 14, "#ffd97f", 65],
      [12, 68, "#c76270", 72],
    ],
    40,
    [
      ["#ae5464", undefined],
      ["#ef9062", 54],
      ["#ffb469", undefined],
    ],
  ),
  "gradient-dune": mesh(
    [
      [22, 20, "#f7deb0", 70],
      [94, 36, "#d8b492", 66],
    ],
    30,
    [
      ["#ac896e", undefined],
      ["#d7b58a", 56],
      ["#eee0ba", undefined],
    ],
  ),
  "gradient-meadow": mesh(
    [
      [25, 14, "#e3ee98", 68],
      [92, 58, "#72b68a", 65],
    ],
    25,
    [
      ["#77a468", undefined],
      ["#b5cf80", 57],
      ["#dce5a0", undefined],
    ],
  ),
  "gradient-lagoon": mesh(
    [
      [30, 16, "#91e9dd", 68],
      [94, 48, "#61b9c9", 70],
    ],
    35,
    [
      ["#41849c", 10],
      ["#68b9b5", 58],
      ["#9edbcc", undefined],
    ],
  ),
  "gradient-twilight": mesh(
    [
      [20, 18, "#b2bdf9", 65],
      [94, 56, "#879fd6", 69],
    ],
    30,
    [
      ["#6065ab", undefined],
      ["#858ec9", 58],
      ["#adc4ed", undefined],
    ],
  ),
  "gradient-iris": mesh(
    [
      [20, 18, "#d7b1ef", 66],
      [94, 42, "#b780bf", 68],
    ],
    35,
    [
      ["#8262ad", undefined],
      ["#ab86d1", 58],
      ["#d7a8d6", undefined],
    ],
  ),
  white: solid("#ffffff"),
  gray: solid("#a3a3a3"),
  black: solid("#000000", "#ffffff"),
  red: solid("#ad3849", "#ffffff"),
  amber: solid("#dca753"),
  green: solid("#72ad87"),
  blue: solid("#315fa0", "#ffffff"),
  violet: solid("#b097df"),
} as const satisfies Record<string, AvatarColorSpec>;

// Keep previously saved colors renderable when they rotate out of the picker.
export const avatarColorSpecs: Record<string, AvatarColorSpec> = {
  ...avatarPaletteSpecs,
  orange: solid("#ed945d"),
  yellow: solid("#f2d977"),
  lime: solid("#afce78"),
  teal: solid("#236961", "#ffffff"),
  cyan: solid("#78c9d8"),
  indigo: solid("#4e4e86", "#ffffff"),
  magenta: solid("#973e79", "#ffffff"),
  pink: solid("#eca2bb"),
};

type SwatchStyle = ReturnType<typeof toSwatchStyle>;

export const avatarPalette = Object.fromEntries(
  Object.entries(avatarPaletteSpecs).map(([key, spec]) => [
    key,
    toSwatchStyle(spec),
  ]),
) as Record<keyof typeof avatarPaletteSpecs, SwatchStyle>;

export const avatarColors = Object.fromEntries(
  Object.entries(avatarColorSpecs).map(([key, spec]) => [
    key,
    toSwatchStyle(spec),
  ]),
) as Record<string, SwatchStyle>;
