import { createHmac } from "node:crypto";
import { createServer, Server } from "node:http";
import { expect, test } from "@playwright/test";

const site = process.env.E2E_SITE!;
const hmac = (key: string, text: string) => createHmac("sha256", key).update(text).digest("hex");
const siteSecret = "ffs_" + hmac("e2e-secret-e2e-secret-e2e-secret-e2e", `site:${site}`);

// The site being tracked: plain HTML with the script tag, on another origin.
const page = `<!doctype html><title>Shop</title>
<script>window.footfall = window.footfall || []; footfall.push(["capture", "signup_done"]);</script>
<script defer src="http://localhost:8091/t.js" data-site="${site}" data-debug></script>
<button data-track="plan_pick" data-track-plan="pro">Pro</button>
<button onclick="history.pushState(null, '', '/p/red-shoe?ref=anna')">Shoe</button>
<button onclick="footfall.capture('cart_add', { secret: 'x' })">Add</button>
<button onclick="footfall.identify('42', '${hmac(siteSecret, "42")}')">Sign in</button>
<button onclick="footfall.optOut()">Opt out</button>`;

// A long landing page, with the lite version.
const landing = `<!doctype html><title>Landing</title>
<script defer src="http://localhost:8091/t.js" data-site="${site}-lite" data-lite></script>
<button>See   pricing</button><div style="height:4000px"></div><button data-track="signup">Get started</button>`;

let shop: Server;
test.beforeAll(async () => {
  shop = createServer((req, res) => res.setHeader("Content-Type", "text/html").end(req.url!.startsWith("/landing") ? landing : page));
  await new Promise<void>((done) => shop.listen(4101, "localhost", done));
});
test.afterAll(() => void shop.close());

test("a visit to a site shows up on the dashboard, in order", async ({ page, context }) => {
  await page.goto("http://localhost:4101/");
  for (const name of ["Pro", "Shoe", "Add", "Sign in"]) {
    const sent = name === "Sign in" ? page.waitForResponse((r) => r.url().endsWith("/e") && r.ok()) : null;
    await page.getByRole("button", { name }).click();
    await sent;
  }
  await page.getByRole("button", { name: "Opt out" }).click();
  await page.getByRole("button", { name: "Pro" }).click(); // not recorded
  await page.close(); // leaving sends what's waiting

  const admin = await context.newPage();
  const problems: string[] = [];
  admin.on("pageerror", (e) => problems.push(e.message));
  admin.on("console", (m) => m.type() === "error" && !m.text().includes("401") && problems.push(m.text()));
  await admin.goto("/");
  await admin.getByLabel("Password").fill("not the password");
  await admin.getByRole("button", { name: "Sign in" }).click();
  await expect(admin.getByRole("alert")).toContainText("isn't the password");
  await admin.getByLabel("Password").fill("e2e-password");
  await admin.getByRole("button", { name: "Sign in" }).click();
  await admin.getByLabel("Site", { exact: true }).selectOption(site);
  await expect(admin.locator(".bars-label", { hasText: "plan pick" })).toBeVisible();
  await expect(admin.locator(".bars-label", { hasText: "direct" })).toBeVisible();
  await admin.screenshot({ path: "test-results/overview.png", fullPage: true });

  const view = (name: string) => admin.getByRole("group", { name: "What to look at" }).getByRole("button", { name, exact: true }).click();
  await view("Actions");
  await expect(admin.locator(".viz-card", { hasText: "Events over time" }).locator("svg")).toBeVisible();
  await view("Drop-off");
  await expect(admin.locator(".fchart-row")).toHaveCount(3);
  await expect(admin.locator(".fchart-row").last()).toContainText("100%");
  await admin.screenshot({ path: "test-results/funnel.png", fullPage: true });
  await view("Paths");
  await expect(admin.locator(".viz-flow").first()).toBeVisible();
  await admin.screenshot({ path: "test-results/paths.png", fullPage: true });
  await view("Returning");
  await expect(admin.locator(".heat-cell").first()).toContainText("100%");
  await view("People");
  await admin.getByRole("button", { name: "42", exact: true }).click();
  await expect(admin.locator(".tl li span:nth-of-type(1)")).toHaveText(["page view /", "signup done", "plan pick", "page view /p/:slug", "cart add"]);
  await expect(admin.locator(".timeline")).toContainText("plan pro");
  await expect(admin.locator(".timeline")).not.toContainText("secret");
  await admin.screenshot({ path: "test-results/people.png", fullPage: true });
  await admin.getByRole("button", { name: "Sign out" }).click();
  await expect(admin.getByLabel("Password")).toBeVisible();
  expect(problems).toEqual([]);
});

test("a landing page gets one screen: goal, clicks and scrolling", async ({ page, context }) => {
  await page.goto("http://localhost:4101/landing?utm_source=ig&utm_campaign=launch-reel");
  await page.getByRole("button", { name: "See pricing" }).click();
  await page.getByRole("button", { name: "Get started" }).click(); // scrolls to the end
  await page.waitForTimeout(300);
  await page.close();

  const admin = await context.newPage();
  await admin.goto(`/?site=${site}-lite`);
  await admin.getByLabel("Password").fill("e2e-password");
  await admin.getByRole("button", { name: "Sign in" }).click();
  await expect(admin.locator(".stat", { hasText: "Reached the goal" })).toContainText("100%");
  await expect(admin.locator(".bars li", { hasText: "See pricing" })).toBeVisible();
  await expect(admin.locator(".bars li", { hasText: "Whole page" })).toContainText("1");
  await expect(admin.getByRole("cell", { name: "launch-reel" })).toBeVisible();
  await expect(admin.getByRole("button", { name: "Drop-off" })).toHaveCount(0);
});
