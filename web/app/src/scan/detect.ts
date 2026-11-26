// Reads QR codes from a video: the browser's own BarcodeDetector where it reads
// QR codes, otherwise the qr-scanner library, loaded only then (its own chunk).
export type Detect = (source: HTMLVideoElement) => Promise<string[]>;

interface NativeDetector {
  detect(source: HTMLVideoElement): Promise<{ rawValue: string }[]>;
}
interface NativeDetectorClass {
  new (options: { formats: string[] }): NativeDetector;
  getSupportedFormats(): Promise<string[]>;
}

export async function createDetector(
  g: typeof globalThis = globalThis,
  load: () => Promise<typeof import("qr-scanner")> = () => import("qr-scanner"),
): Promise<Detect> {
  const Native = (g as { BarcodeDetector?: NativeDetectorClass }).BarcodeDetector;
  if (Native) {
    try {
      if ((await Native.getSupportedFormats()).includes("qr_code")) {
        const detector = new Native({ formats: ["qr_code"] });
        return async (source) => (await detector.detect(source)).map((b) => b.rawValue);
      }
    } catch {
      /* no usable native detector: use the library */
    }
  }
  const QrScanner = (await load()).default;
  const qrEngine = await QrScanner.createQrEngine();
  return async (source) => {
    try {
      const result = await QrScanner.scanImage(source, { qrEngine, returnDetailedScanResult: true });
      return [result.data];
    } catch {
      // "No QR code found" is the normal answer for a frame without one.
      return [];
    }
  };
}
