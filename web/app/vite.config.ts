/// <reference types="vitest/config" />
import { defineConfig } from "vite";
import solid from "vite-plugin-solid";

export default defineConfig({
  plugins: [solid()],
  base: "/web/",
  resolve: {
    // The SDK (@yomiwatch/sdk, the API client, i18n and playback shared with the TV app)
    // must use this app's copies of its peer dependencies.
    dedupe: ["solid-js", "hls.js"],
  },
  server: {
    proxy: {
      "/api": process.env.YOMI_DEV_API ?? "http://localhost:8098",
    },
  },
  build: {
    // Relative to this folder: the Go package that embeds the build.
    outDir: "../../internal/webapp/dist",
    emptyOutDir: true,
    assetsDir: "assets",
    // The CSP forbids inline scripts and styles: no preload polyfill, and
    // no assets inlined as data: URLs.
    modulePreload: { polyfill: false },
    assetsInlineLimit: 0,
  },
  test: {
    environment: "jsdom",
    globals: true,
    setupFiles: ["./src/test-setup.ts"],
    // The SDK ships TypeScript source: let Vite transform it in tests too.
    server: { deps: { inline: ["@yomiwatch/sdk"] } },
  },
});
