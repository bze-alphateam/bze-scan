import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";

/**
 * A short content hash of a file, for a `?v=` cache-busting query. Link
 * preview caches (Discord, X, Telegram) key on the image URL, so a replaced
 * image at the same path keeps showing the old picture until the URL changes.
 * Runs at build time only (next.config.ts, vitest.config.mts): never import it
 * from page code.
 */
export function contentVersion(path: string): string {
  return createHash("sha256").update(readFileSync(path)).digest("hex").slice(0, 10);
}

/** The share image every page carries, relative to the ui/ directory (the working directory of `next` and `vitest`). */
export const OG_IMAGE_FILE = "public/images/og-image.png";
