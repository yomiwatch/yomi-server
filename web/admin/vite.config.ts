/// <reference types="vitest/config" />
import { resolve } from "node:path";
import { defineConfig } from "vite";
import solid from "vite-plugin-solid";

// The QR generator lives in the yomi-tv repo (src/core/qr.ts).
// YOMI_TV_DIR points at another checkout; in Docker it is copied next to this one.
const coreDir = resolve(process.env.YOMI_TV_DIR ?? "../../../yomi-tv", "src/core");

export default defineConfig({
  plugins: [solid()],
  resolve: { alias: { "@core": coreDir } },
  base: "/admin/",
  server: {
    fs: { allow: [".", coreDir] },
    proxy: {
      "/admin/api": "http://127.0.0.1:8098",
    },
  },
  build: {
    // Relative to this folder: the Go package that embeds the build.
    outDir: "../../internal/adminui/dist",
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
