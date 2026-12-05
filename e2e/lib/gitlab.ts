// Sign-in through the real GitLab login page and OAuth consent (GIT-11: authorization code + PKCE).
import { expect, type Page } from "@playwright/test";
import { env, user } from "./env";

export interface AuthorizeRequest {
  url: URL;
}

/**
 * From a page showing the web app's sign-in panel: click "Sign in with GitLab", sign in on GitLab
 * as `name`, approve the consent screen and wait until the app is back under /app/.
 * Returns the GitLab /oauth/authorize URL the API redirected to, for PKCE assertions.
 */
export async function signInWithGitLab(page: Page, name: string): Promise<URL> {
  let authorize: URL | undefined;
  const onRequest = (req: { url(): string }) => {
    const u = new URL(req.url());
    if (u.pathname === "/oauth/authorize" && u.searchParams.has("code_challenge") && !authorize) authorize = u;
  };
  page.on("request", onRequest);
  await page.getByRole("button", { name: /Sign in with GitLab/ }).first().click();
  await page.waitForURL(/\/users\/sign_in/);
  await page.fill("#user_login", name);
  await page.fill("#user_password", user(name).password);
  await page.locator('button[type="submit"], input[type="submit"]').first().click();
  await page.waitForURL((u) => u.pathname.startsWith("/oauth/authorize") || u.href.startsWith(`${env.baseURL}/app`));
  if (new URL(page.url()).pathname.startsWith("/oauth/authorize")) {
    // knowledge/pitfalls/oauth-gitlab-host.md: Playwright's click() hangs on this button; a DOM click works.
    await page.locator("[data-testid=authorization-button]").evaluate((b: HTMLElement) => b.click());
  }
  await page.waitForURL((u) => u.href.startsWith(`${env.baseURL}/app/`));
  page.off("request", onRequest);
  const me = await page.evaluate(async () => {
    const r = await fetch("/app/api/me");
    return { status: r.status, body: await r.json() };
  });
  expect(me.status, "/app/api/me after sign-in").toBe(200);
  expect(me.body.username).toBe(name);
  if (!authorize) throw new Error("no /oauth/authorize request with a code_challenge was seen");
  return authorize;
}

/** New browser page signed in to the app as `name`. */
export async function signedInPage(page: Page, name: string): Promise<Page> {
  await page.goto("/app/");
  await signInWithGitLab(page, name);
  return page;
}
