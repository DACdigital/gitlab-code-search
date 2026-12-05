// Landing page at / loads without any external request; "Sign in with GitLab" leads to /app.
import { expect, test } from "@playwright/test";
import { env } from "../lib/env";

test("landing page at / makes no external requests", async ({ page }) => {
  const origin = new URL(env.baseURL).origin;
  const requests: string[] = [];
  page.on("request", (r) => requests.push(r.url()));
  const resp = await page.goto("/", { waitUntil: "networkidle" });
  expect(resp?.status()).toBe(200);
  await expect(page).toHaveTitle(/GitLab Code Search/);
  // Scroll through the page so lazy images and anything loaded on scroll are requested too.
  await page.evaluate(async () => {
    for (let y = 0; y < document.body.scrollHeight; y += 600) {
      window.scrollTo(0, y);
      await new Promise((r) => setTimeout(r, 50));
    }
  });
  await page.waitForLoadState("networkidle");
  const external = requests.filter((u) => !u.startsWith("data:") && !u.startsWith("blob:") && new URL(u).origin !== origin);
  expect(requests.length).toBeGreaterThan(1);
  expect(external, `external requests from /: ${external.join(", ")}`).toEqual([]);
  test.info().annotations.push({ type: "requests", description: `${requests.length} requests, all to ${origin}` });
});

test('"Sign in with GitLab" on the landing page leads to /app', async ({ page }) => {
  await page.goto("/");
  const cta = page.getByRole("link", { name: /Sign in with GitLab/ }).first();
  await expect(cta).toBeVisible();
  await cta.click();
  await page.waitForURL(/\/app\/?$/);
  expect(new URL(page.url()).pathname).toMatch(/^\/app\/?$/);
  // Signed out: the web app shows its own sign-in panel.
  await expect(page.getByRole("button", { name: /Sign in with GitLab/ }).first()).toBeVisible();
});
