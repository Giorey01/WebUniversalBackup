import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";

// In development the API runs on :8080. The proxy rewrites Origin so the server's
// cookie origin check (WUB_PUBLIC_URL=http://localhost:8080) accepts the requests.
export default defineConfig({
  plugins: [vue()],
  server: {
    proxy: {
      "/v1": {
        target: "http://localhost:8080",
        headers: { Origin: "http://localhost:8080" },
      },
    },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    sourcemap: false,
    // Never inline assets: the CSP does not allow data: fonts.
    assetsInlineLimit: 0,
  },
});
