import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";

const outDir = process.env.VITE_OUT_DIR?.trim() || "dist";

export default defineConfig({
  plugins: [vue()],
  build: {
    outDir,
    emptyOutDir: true,
  },
});
