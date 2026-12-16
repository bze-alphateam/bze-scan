import { fileURLToPath } from "node:url";

import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

import { contentVersion, OG_IMAGE_FILE } from "./src/lib/asset-version";

export default defineConfig({
  plugins: [react()],
  resolve: {
    alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) },
  },
  test: {
    environment: "jsdom",
    include: ["src/**/*.test.{ts,tsx}"],
    setupFiles: ["./src/test/setup.ts"],
    // Same value next.config.ts inlines at build time.
    env: { OG_IMAGE_VERSION: contentVersion(OG_IMAGE_FILE) },
  },
});
