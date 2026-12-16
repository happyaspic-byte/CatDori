import { defineConfig } from "@playwright/test";

export default defineConfig({
  testDir: "./tests",
  testMatch: "*.spec.ts",
  timeout: 30_000,
  use: {
    baseURL: "http://127.0.0.1:43177",
    locale: "ko-KR",
    timezoneId: "Asia/Seoul",
    launchOptions: { executablePath: process.env.CHROMIUM_PATH },
    screenshot: "only-on-failure",
  },
  webServer: {
    command: "npm run dev -- --port 43177 --strictPort",
    url: "http://127.0.0.1:43177",
    reuseExistingServer: false,
  },
});
