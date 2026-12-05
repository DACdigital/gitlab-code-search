// SSO through the real GitLab login page (authorization code + PKCE S256, GIT-11), then sign out.
import { expect, test } from "@playwright/test";
import { env, user } from "../lib/env";
import { signInWithGitLab } from "../lib/gitlab";

test("sign in through GitLab with PKCE, then sign out", async ({ page, context }) => {
  await page.goto("/app/");
  const unauth = await page.evaluate(async () => (await fetch("/app/api/me")).status);
  expect(unauth, "/app/api/me before sign-in").toBe(401);

  const authorize = await signInWithGitLab(page, "dev-alice");
  // The API sent the browser to GitLab's own login and authorize pages, with PKCE.
  expect(authorize.origin).toBe(new URL(env.gitlabURL).origin);
  expect(authorize.searchParams.get("response_type")).toBe("code");
  expect(authorize.searchParams.get("code_challenge_method")).toBe("S256");
  expect(authorize.searchParams.get("code_challenge")).toMatch(/^[A-Za-z0-9_-]{43}$/);
  expect(authorize.searchParams.get("state")?.length ?? 0).toBeGreaterThanOrEqual(32);
  expect(authorize.searchParams.get("redirect_uri")).toBe(`${env.baseURL}/app/api/auth/callback`);

  const session = (await context.cookies(`${env.baseURL}/app/`)).find((c) => c.name === "gcs_session");
  expect(session, "gcs_session cookie").toBeTruthy();
  expect(session!.httpOnly).toBe(true);
  expect(session!.path).toBe("/app");
  await expect(page.getByRole("button", { name: /account menu/ })).toBeVisible();
  await page.screenshot({ path: test.info().outputPath("signed-in.png") });

  // Sign out from the account menu.
  await page.getByRole("button", { name: /account menu/ }).click();
  const logout = page.waitForResponse((r) => r.url().endsWith("/app/api/auth/logout"));
  await page.getByRole("menuitem", { name: "Sign out" }).click();
  expect((await logout).status()).toBe(204);
  await expect(page.getByRole("button", { name: /Sign in with GitLab/ }).first()).toBeVisible();
  expect(await page.evaluate(async () => (await fetch("/app/api/me")).status), "/app/api/me after sign-out").toBe(401);
  // The old session ID is dead on the server too, not only removed from the browser.
  const after = await page.evaluate(async () => (await fetch("/app/api/search?q=MARKER")).status);
  expect(after).toBe(401);
});

test("the old session cookie no longer works after sign-out", async ({ page, context, playwright }) => {
  await page.goto("/app/");
  await signInWithGitLab(page, "outsider-carol");
  const cookie = (await context.cookies(`${env.baseURL}/app/`)).find((c) => c.name === "gcs_session")!;
  await page.getByRole("button", { name: /account menu/ }).click();
  await page.getByRole("menuitem", { name: "Sign out" }).click();
  await expect(page.getByRole("button", { name: /Sign in with GitLab/ }).first()).toBeVisible();
  const replay = await playwright.request.newContext({
    baseURL: env.baseURL,
    extraHTTPHeaders: { Cookie: `gcs_session=${cookie.value}` },
  });
  expect((await replay.get("/app/api/me")).status()).toBe(401);
  await replay.dispose();
});

test("a blocked GitLab user cannot sign in", async ({ page }) => {
  await page.goto("/app/");
  await page.getByRole("button", { name: /Sign in with GitLab/ }).first().click();
  await page.waitForURL(/\/users\/sign_in/);
  await page.fill("#user_login", "blocked-dave");
  await page.fill("#user_password", user("blocked-dave").password);
  await page.locator('button[type="submit"], input[type="submit"]').first().click();
  await page.waitForLoadState("networkidle");
  expect(page.url().startsWith(`${env.baseURL}/app`)).toBe(false);
  await expect(page.getByText(/blocked/i).first()).toBeVisible();
});
