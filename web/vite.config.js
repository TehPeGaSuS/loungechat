import { defineConfig } from "vite";

export default defineConfig({
	oxc: { jsx: { runtime: "automatic", importSource: "preact" } },
	build: { outDir: "../internal/web/dist", emptyOutDir: true },
	server: {
		proxy: {
			"/api": "http://127.0.0.1:9000",
			"/ws": { target: "ws://127.0.0.1:9000", ws: true },
		},
	},
});
