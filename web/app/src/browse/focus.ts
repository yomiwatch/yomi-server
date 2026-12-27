import { backdropPosition } from "@yomiwatch/sdk/api/images";
import type { Focus } from "@yomiwatch/sdk/api/types";

/**
 * The object-position for a banner showing the picture at `path`: around the faces of the backdrop
 * when that is the picture and its focus is known, else undefined (the stylesheet's position).
 */
export function bannerPosition(images: { backdrop: string; backdropFocus?: Focus }, path: string): string | undefined {
  if (!path || path !== images.backdrop || !images.backdropFocus) return undefined;
  return backdropPosition(images.backdropFocus, "");
}
