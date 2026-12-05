// Test environment, set by e2e/run.sh from the stack's env file. Secret values (passwords, tokens,
// the hook secret) are read from files or the environment and never logged.
import { readFileSync } from "node:fs";

function need(name: string): string {
  const v = process.env[name];
  if (!v) throw new Error(`${name} is not set; start the suite with \`make e2e\` (e2e/run.sh)`);
  return v.replace(/\/+$/, "");
}

export interface FixtureUser {
  password: string;
  token: string;
  expires_at?: string;
}

export const env = {
  /** PUBLIC_URL of the stack, e.g. http://192.0.2.10:8080 */
  get baseURL() {
    return need("E2E_BASE_URL");
  },
  /** Browser-facing GitLab (external_url): OAuth pages and result links. */
  get gitlabURL() {
    return need("E2E_GITLAB_URL");
  },
  /** GitLab as reachable from this host, for REST calls made by the tests. */
  get gitlabApiURL() {
    return process.env.E2E_GITLAB_API_URL?.replace(/\/+$/, "") || need("E2E_GITLAB_URL");
  },
};

let users: Record<string, FixtureUser> | undefined;
/** Fixture users (GIT-5, ~/.secrets/gcs-fixture-users.json): password and own PAT per user. */
export function user(name: string): FixtureUser {
  users ??= JSON.parse(readFileSync(need("E2E_USERS_FILE"), "utf8"));
  const u = users![name];
  if (!u) throw new Error(`fixture user ${name} missing from E2E_USERS_FILE; run test/fixtures/seed.py`);
  return u;
}

/** Admin PAT (api scope) for the sync spec: creates the scratch project, commits, registers the hook. */
export function adminToken(): string {
  return readFileSync(need("E2E_ADMIN_TOKEN_FILE"), "utf8").trim();
}

export function hookSecret(): string {
  return need("E2E_HOOK_SECRET");
}
