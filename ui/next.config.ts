import type { NextConfig } from "next";

import { contentVersion, OG_IMAGE_FILE } from "./src/lib/asset-version";

const nextConfig: NextConfig = {
  reactStrictMode: true,
  // The share image's content hash, inlined into the metadata as its `?v=` so
  // replacing the image changes its URL and link previews fetch it again.
  env: {
    OG_IMAGE_VERSION: contentVersion(OG_IMAGE_FILE),
  },
  poweredByHeader: false,
  // nginx and Cloudflare compress in front of us; gzip in Node only spends
  // memory outside the JS heap on every page.
  compress: false,
  // A self-contained server for the image (docker/ui.Dockerfile).
  output: "standalone",
  // The guardian page lived at /emergency until the safety switches stopped
  // being called emergencies; old links and bookmarks still land on it.
  async redirects() {
    return [{ source: "/emergency", destination: "/guardian", permanent: true }];
  },
  experimental: {
    optimizePackageImports: ["@chakra-ui/react"],
  },
};

export default nextConfig;
