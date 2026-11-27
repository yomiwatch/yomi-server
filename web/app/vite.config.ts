/// <reference types="vitest/config" />
import { resolve } from "node:path";
import { defineConfig } from "vite";
import solid from "vite-plugin-solid";

// The shared core (API client, i18n, playback) lives in the yomi-tv repo.
// YOMI_TV_DIR points at another checkout; in Docker it is copied next to this one.
const coreDir = resolve(process.env.YOMI_TV_DIR ?? "../../../yomi-tv", "src/core");

export default defineConfig({
  plugins: [solid()],
  base: "/web/",
  resolve: {
    alias: { "@core": coreDir },
    // Core files must use this app's copies (yomi-tv has no node_modules in Docker).
    dedupe: ["solid-js", "hls.js"],
  },
  server: {
    fs: { allow: [".", coreDir] },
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
  },
});
