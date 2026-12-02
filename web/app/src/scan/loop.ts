import { codeFromScan } from "@yomiwatch/sdk/pairing/code";
import type { Detect } from "./detect";

const FOREIGN_EVERY_MS = 2000;

/** Looks at the video every intervalMs: the first Yomi code goes to onCode and ends the loop; other QR content to onForeign (at most every 2 s). */
export function scanLoop(opts: {
  source: HTMLVideoElement;
  detect: Detect;
  onCode(code: string): void;
  onForeign(): void;
  setTimer(fn: () => void, ms: number): () => void;
  intervalMs?: number;
}): () => void {
  const every = opts.intervalMs ?? 200;
  let running = true;
  let clear: () => void = () => {};
  let lastForeign = -Infinity;

  const schedule = () => {
    if (running) clear = opts.setTimer(() => void tick(), every);
  };
  async function tick() {
    let texts: string[] = [];
    try {
      texts = await opts.detect(opts.source);
    } catch {
      /* a frame that cannot be read: try the next */
    }
    if (!running) return;
    for (const text of texts) {
      const code = codeFromScan(text);
      if (code) {
        running = false;
        opts.onCode(code);
        return;
      }
    }
    if (texts.length > 0 && Date.now() - lastForeign >= FOREIGN_EVERY_MS) {
      lastForeign = Date.now();
      opts.onForeign();
    }
    schedule();
  }
  schedule();
  return () => {
    running = false;
    clear();
  };
}
