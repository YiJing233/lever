import { defineConfig } from "astro/config";
import tailwindcss from "@tailwindcss/vite";

const rawBase = process.env.PAGES_BASE ?? "/lever/";
const base = rawBase.endsWith("/") ? rawBase : `${rawBase}/`;
const site = process.env.PAGES_SITE ?? "https://alfredxw.github.io";

export default defineConfig({
  site,
  base,
  output: "static",
  trailingSlash: "ignore",
  i18n: {
    defaultLocale: "en",
    locales: ["en", "zh"],
    routing: {
      prefixDefaultLocale: false,
    },
  },
  vite: {
    plugins: [tailwindcss()],
    server: {
      fs: {
        allow: [".."],
      },
    },
  },
});
