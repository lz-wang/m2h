import path from "node:path";

import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

export default defineConfig({
  base: "./",
  plugins: [react(), tailwindcss()],
  build: {
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            {
              name: "react-runtime",
              test: /[\\/]node_modules[\\/](?:react|react-dom|scheduler)[\\/]/,
            },
          ],
        },
      },
    },
  },
  resolve: {
    alias: {
      "@": path.resolve(import.meta.dirname, "./src"),
    },
  },
  test: {
    environment: "jsdom",
    // The e2e/*.spec.ts files are Playwright suites, not Vitest: they need a
    // real browser and the preview server (see playwright.config.ts).
    exclude: ["**/node_modules/**", "**/dist/**", "e2e/**"],
    environmentOptions: {
      jsdom: {
        url: "http://localhost/",
      },
    },
    setupFiles: ["./src/test/setup.ts"],
    coverage: {
      enabled: true,
      allowExternal: true,
      include: [
        path.resolve(import.meta.dirname, "../internal/assets/table-sort.js"),
        "src/App.tsx",
        "src/api.ts",
        "src/lib/lazy-images.ts",
        "src/lib/svg-images.ts",
        "src/lib/tabbed.ts",
        "src/lib/agent-share.ts",
        "src/lib/print-document.ts",
        "src/use-heading-navigation.ts",
        "src/use-heading-spy.ts",
        "src/lib/render-rich-content.ts",
        "src/lib/runtime-loader.ts",
        "src/model.ts",
        "src/lib/base-path.ts",
        "src/use-preview.ts",
        "src/use-preview-events.ts",
        "src/use-toc-spy.ts",
        "src/components/document-tree.tsx",
        "src/components/preview-content.tsx",
        "src/components/reader-preferences.tsx",
        "src/components/share/agent-share-dialog.tsx",
        "src/components/share/document-share-menu.tsx",
        "src/components/share/print-dialog.tsx",
        "src/components/share/public-reader.tsx",
        "src/components/share/share-dialogs.tsx",
        "src/components/table-of-contents.tsx",
      ],
      provider: "v8",
      reporter: ["text", "json-summary"],
      thresholds: {
        branches: 70,
        functions: 70,
        lines: 70,
        statements: 70,
      },
    },
  },
});
