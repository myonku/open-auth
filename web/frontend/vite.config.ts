import { defineConfig } from "vite";

export default defineConfig({
  build: {
    // Keep fonts same-origin under the gateway's Content Security Policy.
    assetsInlineLimit: (filePath) => filePath.endsWith('.woff2') ? false : undefined,
    rolldownOptions: {
      onLog(level, log, handler) {
        // The static SPA runs entirely on the client, without React Server Components.
        if (
          log.code === "MODULE_LEVEL_DIRECTIVE" &&
          /[/\\]node_modules[/\\](?:@mui|@base-ui|react-router)[/\\]/.test(log.id ?? "") &&
          log.message.includes('"use client"')
        ) {
          return;
        }
        handler(level, log);
      },
    },
  },
});
