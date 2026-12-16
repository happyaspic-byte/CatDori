import { defineConfig } from "@playwright/test";

export default defineConfig({
  testDir: "./tests",
  testMatch: "*.hub.ts",
  timeout: 90_000,
  expect: { timeout: 10_000 },
  use: {
    locale: "en-US",
    timezoneId: "UTC",
    launchOptions: { executablePath: process.env.CHROMIUM_PATH },
    trace: "off",
    video: "off",
  },
});
