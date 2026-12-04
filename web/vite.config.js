import { defineConfig } from "vite";
import preact from "@preact/preset-vite";

export default defineConfig({
	plugins: [preact()],
	build: { outDir: "../internal/web/dist", emptyOutDir: true },
	server: {
		proxy: {
			"/api": "http://127.0.0.1:9000",
			"/ws": { target: "ws://127.0.0.1:9000", ws: true },
		},
	},
});
