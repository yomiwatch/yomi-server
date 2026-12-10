// The TV's pairing QR code really decodes: the shared generator
// (@yomiwatch/sdk/qr, as the TV's QrCode component draws it: dark
// modules #0B0D10 on white, a 4-module quiet zone, 380 px) is rendered in
// Chromium and read back with qr-scanner (the web version's fallback
// decoder, its own worker engine), and with the browser's BarcodeDetector
// where Chromium has one. Needs no server.
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { dirname, join } from "node:path";
import { expect, test } from "@playwright/test";
import { transformWithEsbuild } from "vite";
import type * as PairingCode from "@yomiwatch/sdk/pairing/code";
import type * as Qr from "@yomiwatch/sdk/qr";

/**
 * Loads an SDK module (TypeScript source in node_modules, which Node does not
 * strip types from) by transforming it first. qr and pairing/code import nothing.
 */
async function loadSdk<T>(name: string): Promise<T> {
  const file = createRequire(import.meta.url).resolve(`@yomiwatch/sdk/${name}`);
  const { code } = await transformWithEsbuild(readFileSync(file, "utf8"), file, { loader: "ts", format: "esm" });
  return (await import(`data:text/javascript;base64,${Buffer.from(code).toString("base64")}`)) as T;
}

const QUIET = 4;
const SIZE = 380;
const ORIGIN = "http://qr.test";

/** The SVG the TV's QrCode component renders for `text`. */
function tvQrSvg({ qrMatrix, qrPath }: typeof Qr, text: string): string {
  const m = qrMatrix(text);
  const n = m.length + QUIET * 2;
  return (
    `<svg xmlns="http://www.w3.org/2000/svg" width="${SIZE}" height="${SIZE}" viewBox="0 0 ${n} ${n}" shape-rendering="crispEdges">` +
    `<rect width="${n}" height="${n}" fill="#FFFFFF"/><path d="${qrPath(m, QUIET)}" fill="#0B0D10"/></svg>`
  );
}

const scannerDir = dirname(createRequire(import.meta.url).resolve("qr-scanner/package.json"));

test("the TV's pairing QR code decodes to its /p/ link", async ({ page }) => {
  const { pairUrl } = await loadSdk<typeof PairingCode>("pairing/code");
  const qr = await loadSdk<typeof Qr>("qr");
  const text = pairUrl("https://connect.yomi.watch", "K7MQ2F");
  expect(text).toBe("https://connect.yomi.watch/p/K7MQ2F");

  // qr-scanner (ES module) and its worker, served from a page of their own.
  await page.route(`${ORIGIN}/**`, (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/") return route.fulfill({ contentType: "text/html", body: "<!doctype html><title>QR</title>" });
    if (path === "/qr-scanner.min.js" || path === "/qr-scanner-worker.min.js")
      return route.fulfill({ contentType: "text/javascript", body: readFileSync(join(scannerDir, path.slice(1))) });
    return route.fulfill({ status: 404, body: "" });
  });
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto(`${ORIGIN}/`);
  await page.addScriptTag({
    type: "module",
    content:
      'import QrScanner from "/qr-scanner.min.js"; import { createWorker } from "/qr-scanner-worker.min.js";' +
      "Object.assign(window, { QrScanner, createWorker });",
  });
  await page.waitForFunction(() => "QrScanner" in window && "createWorker" in window);

  const result = await page.evaluate(async (svg) => {
    const img = new Image();
    img.src = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
    await img.decode();
    document.body.append(img);
    // Drawn onto a canvas, as a camera frame would be.
    const canvas = document.createElement("canvas");
    canvas.width = img.naturalWidth;
    canvas.height = img.naturalHeight;
    canvas.getContext("2d")!.drawImage(img, 0, 0);

    const w = window as unknown as {
      QrScanner: { scanImage(s: HTMLCanvasElement, o: object): Promise<{ data: string }> };
      createWorker(): Worker;
    };
    const qrEngine = w.createWorker();
    const library = (await w.QrScanner.scanImage(canvas, { qrEngine, returnDetailedScanResult: true })).data;
    qrEngine.terminate();

    const g = globalThis as unknown as {
      BarcodeDetector?: { new (o: { formats: string[] }): { detect(s: unknown): Promise<{ rawValue: string }[]> }; getSupportedFormats(): Promise<string[]> };
    };
    let native: string[] | null = null;
    if (g.BarcodeDetector && (await g.BarcodeDetector.getSupportedFormats()).includes("qr_code")) {
      native = (await new g.BarcodeDetector({ formats: ["qr_code"] }).detect(canvas)).map((b) => b.rawValue);
    }
    return { library, native, size: [canvas.width, canvas.height] };
  }, tvQrSvg(qr, text));

  expect(result.size).toEqual([SIZE, SIZE]);
  expect(result.library, "qr-scanner's worker engine").toBe(text);
  if (result.native === null) test.info().annotations.push({ type: "note", description: "no BarcodeDetector for qr_code in this Chromium" });
  else expect(result.native, "BarcodeDetector").toEqual([text]);
  expect(errors).toEqual([]);
});
