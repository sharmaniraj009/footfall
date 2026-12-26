import { mkdirSync, writeFileSync } from "node:fs";
import { defineConfig } from "@playwright/test";

// Runs the built binary on :8091 and a small site to track on :4101, so the
// client works across origins, as in real use. Each run has a site of its own,
// so an earlier run's events don't count.
const site = (process.env.E2E_SITE ??= `e2e-${Date.now()}`);
const database = process.env.FOOTFALL_TEST_DATABASE_URL;
if (!database) throw new Error("set FOOTFALL_TEST_DATABASE_URL");
mkdirSync("test-results", { recursive: true });
writeFileSync(
  "test-results/footfall.json",
  JSON.stringify({
    sites: {
      [site]: {
        name: "Test shop",
        origins: ["http://localhost:4101"],
        paths: ["/", "/pricing", "/p/:slug"],
        events: { plan_pick: { plan: ["free", "pro"] }, cart_add: {}, signup_done: {} },
        funnels: [{ name: "Buy", steps: ["pageview@/", "pageview@/p/:slug", "cart_add"] }],
      },
      [`${site}-lite`]: { name: "Test landing", origins: ["http://localhost:4101"], lite: true, goal: "signup" },
    },
  }),
);

export default defineConfig({
  testDir: "e2e",
  outputDir: "test-results/out",
  use: {
    baseURL: "http://localhost:8091",
    // Headless Chrome says so in its user agent, and would be ignored as a bot.
    userAgent: "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36",
  },
  webServer: {
    command: "../bin/footfall",
    url: "http://localhost:8091/healthz",
    env: {
      FOOTFALL_DATABASE_URL: database,
      FOOTFALL_CONFIG: "test-results/footfall.json",
      FOOTFALL_ADDR: "127.0.0.1:8091",
      FOOTFALL_SECRET: "e2e-secret-e2e-secret-e2e-secret-e2e",
      FOOTFALL_PASSWORD: "e2e-password",
    },
  },
});
