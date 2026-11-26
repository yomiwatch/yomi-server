import { describe, expect, it, vi } from "vitest";
import { createDetector } from "./detect";
import { scanLoop } from "./loop";

const video = {} as HTMLVideoElement;

describe("createDetector", () => {
  it("uses BarcodeDetector when it reads QR codes", async () => {
    class BD {
      static getSupportedFormats = async () => ["qr_code", "ean_13"];
      detect = async () => [{ rawValue: "https://connect.yomi.watch/k/K7MQ2F" }];
    }
    const load = vi.fn();
    const detect = await createDetector({ BarcodeDetector: BD } as unknown as typeof globalThis, load);
    expect(await detect(video)).toEqual(["https://connect.yomi.watch/k/K7MQ2F"]);
    expect(load).not.toHaveBeenCalled();
  });

  it("falls back to qr-scanner without qr_code support", async () => {
    const scanImage = vi.fn().mockResolvedValueOnce({ data: "K7MQ2F" }).mockRejectedValueOnce("No QR code found");
    const createQrEngine = vi.fn(async () => ({}));
    const load = vi.fn(async () => ({ default: { scanImage, createQrEngine } }) as never);
    class BD {
      static getSupportedFormats = async () => ["ean_13"];
    }
    for (const g of [{ BarcodeDetector: BD }, {}]) {
      scanImage.mockClear();
      scanImage.mockResolvedValueOnce({ data: "K7MQ2F" }).mockRejectedValueOnce("No QR code found");
      const detect = await createDetector(g as unknown as typeof globalThis, load);
      expect(await detect(video)).toEqual(["K7MQ2F"]);
      expect(await detect(video)).toEqual([]);
    }
    expect(load).toHaveBeenCalledTimes(2);
    expect((scanImage.mock.calls as unknown[][])[0][1]).toMatchObject({ returnDetailedScanResult: true });
  });
});

describe("scanLoop", () => {
  it("stops at the first Yomi code", () => {
    const results = [[], ["WIFI:x"], ["https://x.test/k/K7MQ2F"]];
    const detect = vi.fn(async () => results.shift() ?? []);
    const onCode = vi.fn();
    const onForeign = vi.fn();
    let pending = null as (() => void) | null;
    const setTimer = (fn: () => void) => {
      pending = fn;
      return () => {
        if (pending === fn) pending = null;
      };
    };
    scanLoop({ source: video, detect, onCode, onForeign, setTimer });
    return (async () => {
      for (let i = 0; i < 6 && pending; i++) {
        const fn = pending;
        pending = null;
        fn();
        await new Promise((r) => setTimeout(r, 0));
      }
      expect(onForeign).toHaveBeenCalledTimes(1);
      expect(onCode).toHaveBeenCalledExactlyOnceWith("K7MQ2F");
      expect(detect).toHaveBeenCalledTimes(3);
      expect(pending).toBeNull();
    })();
  });
});
