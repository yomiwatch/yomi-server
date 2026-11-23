/// <reference types="vitest/config" />
import { defineConfig } from "vite";
import solid from "vite-plugin-solid";

export default defineConfig({
  plugins: [solid()],
  base: "/admin/",
  server: {
    proxy: {
      "/admin/api": "http://127.0.0.1:8096",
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
