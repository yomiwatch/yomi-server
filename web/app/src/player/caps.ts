// What this browser can decode and play. Codecs are asked of Media Source
// Extensions, the same API hls.js plays through: ManagedMediaSource on iPhone
// Safari (which has no MediaSource), MediaSource elsewhere.
import Hls from "hls.js";
import type { CapsEnv } from "@yomiwatch/sdk/caps/detect";

interface TypeSupport {
  isTypeSupported(mime: string): boolean;
}

/** The globals read here (a fake one in tests). */
export interface WebGlobals {
  ManagedMediaSource?: TypeSupport;
  MediaSource?: TypeSupport;
  navigator?: {
    mediaCapabilities?: {
      decodingInfo(cfg: MediaDecodingConfiguration): Promise<{ supported: boolean }>;
    };
  };
}

const mseOf = (g: WebGlobals): TypeSupport | undefined => g.ManagedMediaSource ?? g.MediaSource;

export function webCapsEnv(g: WebGlobals = globalThis as WebGlobals): CapsEnv {
  const mse = mseOf(g);
  const mc = g.navigator?.mediaCapabilities;
  return {
    isTypeSupported: (mime) => (mse ? mse.isTypeSupported(mime) : false),
    decodingInfo: mc ? (cfg) => mc.decodingInfo(cfg) : undefined,
  };
}

/** False when hls.js cannot play here at all (no MSE): the player says so instead of staying black. */
export function canPlayHere(g: WebGlobals = globalThis as WebGlobals): boolean {
  return mseOf(g) !== undefined && Hls.isSupported();
}
