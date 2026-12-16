import { readFileSync } from "node:fs";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// Distribute licenses with the embedded client, including both font licenses.
const lock = JSON.parse(readFileSync("package-lock.json", "utf8"));
const packages = Object.keys(lock.packages).filter(path => path && !lock.packages[path].dev);

export default defineConfig({
  plugins: [
    react(),
    {
      name: "catdori-notices",
      generateBundle() {
        const source = packages.map(directory => {
          const path = directory + "/";
          const { name, version } = JSON.parse(readFileSync(path + "package.json", "utf8"));
          return `${name} ${version}\n\n${readFileSync(path + "LICENSE", "utf8").trim()}\n`;
        }).join("\n--------------------------\n\n");
        this.emitFile({ type: "asset", fileName: "licenses.txt", source });
      },
    },
  ],
  build: { assetsInlineLimit: 0, reportCompressedSize: false },
  server: {
    host: "127.0.0.1",
    proxy: process.env.CATDORI_DEV_HUB ? {
      "/api/v1": {
        target: process.env.CATDORI_DEV_HUB,
        ws: true,
      },
    } : {},
  },
});
