import { defineConfig } from "vite";

export default defineConfig({
  build: {
    rolldownOptions: {
      onLog(level, log, handler) {
        // The static SPA runs entirely on the client. MUI's RSC directives do not affect it.
        if (
          log.code === "MODULE_LEVEL_DIRECTIVE" &&
          /[/\\]node_modules[/\\]@mui[/\\]/.test(log.id ?? "") &&
          log.message.includes('"use client"')
        ) {
          return;
        }
        handler(level, log);
      },
    },
  },
});
