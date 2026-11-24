import { defineConfig } from "vite";

export default defineConfig({
  build: {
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
