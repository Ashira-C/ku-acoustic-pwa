import type { NextConfig } from "next";

// Where the Go API lives. Read once when the config loads (`next dev` start or
// `next build`), so on Vercel it must be set as an environment variable before
// the build runs; changing it later needs a redeploy.
const apiOrigin = (process.env.API_ORIGIN ?? "http://localhost:8080").replace(/\/+$/, "");

// Vercel sets VERCEL=1 during its builds. Fail the deploy instead of shipping an
// app whose /api calls silently go to localhost.
if (process.env.VERCEL) {
  if (!process.env.API_ORIGIN) {
    throw new Error("API_ORIGIN must be set on Vercel (e.g. https://<api>.onrender.com)");
  }
  if (!apiOrigin.startsWith("https://")) {
    throw new Error("API_ORIGIN must use https on Vercel");
  }
}

const nextConfig: NextConfig = {
  turbopack: {
    rules: {
      "*.css": {
        loaders: ["@tailwindcss/turbopack"],
        as: "*.css",
      },
    },
  },

  // The browser only ever talks to this app's own origin. Every /api/* request
  // is proxied to the Go API, so auth cookies set by the API are first-party
  // (Safari/iPhone block third-party cookies) and no CORS is needed. The Google
  // OAuth callback (/api/v1/auth/google/callback) comes through here too.
  async rewrites() {
    return [
      {
        source: "/api/:path*",
        destination: `${apiOrigin}/api/:path*`,
      },
    ];
  },
};

export default nextConfig;
