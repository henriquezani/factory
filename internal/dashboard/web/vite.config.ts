import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { defineConfig } from "vitest/config";

// The build goes to dist/, which the Go server embeds. public/.keep becomes
// dist/.keep, which git keeps so that a go build without the page compiles.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  build: { outDir: "dist", emptyOutDir: true },
  // npm run dev talks to a dashboard started with factory dashboard.
  server: { proxy: { "/api": "http://127.0.0.1:7400" } },
  test: {
    environment: "jsdom",
    globals: true,
    setupFiles: ["src/test-setup.ts"],
  },
});
