// Client for the backend: search contract docs/openapi.yaml (GIT-12), sign-in docs/auth.md (GIT-11).
// The UI never sees tokens; the session is the httpOnly cookie gcs_session.
import { toApiParams, type SearchState } from "./urlState";

export interface User {
  id: number;
  username: string;
  name: string;
  avatar_url?: string;
  web_url?: string;
  is_admin?: boolean;
}

export interface Range {
  start: number;
  end: number;
}

export interface LineMatch {
  line: number;
  url: string;
  snippet: string;
  snippet_truncated?: boolean;
  ranges: Range[];
}

export interface FileResult {
  project_id: number;
  repo: string;
  path: string;
  branch: string;
  commit: string;
  language?: string;
  url: string;
  match_count: number;
  matches: LineMatch[];
}

export interface SearchStats {
  files: number;
  matches: number;
  duration_ms: number;
  truncated: boolean;
}

export interface SearchResponse {
  page: number;
  per_page: number;
  has_more: boolean;
  stats: SearchStats;
  results: FileResult[];
}

export type ApiErrorKind =
  | "unauthenticated" // 401: session gone (§3.6)
  | "forbidden" // 403: blocked user (§3.6)
  | "invalid_regex" // 400 with a regex message (§6.6)
  | "invalid" // other 400
  | "rate_limited" // 429
  | "timeout" // 504
  | "unavailable" // 503 / 5xx
  | "offline" // network error while navigator.onLine is false
  | "network" // other network error
  | "aborted";

export class ApiError extends Error {
  constructor(
    public kind: ApiErrorKind,
    message: string,
    public status = 0,
    public retryAfterSeconds?: number,
    public ref?: string,
  ) {
    super(message);
  }
}

async function errorFrom(res: Response): Promise<ApiError> {
  let message = "";
  try {
    const body = (await res.json()) as { error?: string };
    message = body?.error ?? "";
  } catch {
    /* non-JSON body */
  }
  const ref = res.headers.get("X-Request-Id") ?? undefined;
  switch (true) {
    case res.status === 401:
      return new ApiError("unauthenticated", message, 401);
    case res.status === 403:
      return new ApiError("forbidden", message, 403);
    case res.status === 400:
      return new ApiError(/^invalid regex/i.test(message) ? "invalid_regex" : "invalid", message, 400);
    case res.status === 429: {
      const ra = Number.parseInt(res.headers.get("Retry-After") ?? "", 10);
      return new ApiError("rate_limited", message, 429, Number.isFinite(ra) ? ra : 5);
    }
    case res.status === 504:
      return new ApiError("timeout", message, 504);
    default:
      return new ApiError("unavailable", message, res.status, undefined, ref ?? `HTTP ${res.status}`);
  }
}

async function request(path: string, init: RequestInit = {}): Promise<Response> {
  let res: Response;
  try {
    res = await fetch(path, {
      credentials: "same-origin",
      headers: { Accept: "application/json" },
      ...init,
    });
  } catch (e) {
    if ((e as Error)?.name === "AbortError") throw new ApiError("aborted", "aborted");
    const offline = typeof navigator !== "undefined" && navigator.onLine === false;
    throw new ApiError(offline ? "offline" : "network", String(e));
  }
  if (!res.ok) throw await errorFrom(res);
  return res;
}

export async function getMe(signal?: AbortSignal): Promise<User> {
  const res = await request("/app/api/me", { signal });
  return (await res.json()) as User;
}

export async function search(state: SearchState, page: number, signal?: AbortSignal): Promise<SearchResponse> {
  const res = await request(`/app/api/search?${toApiParams(state, page)}`, { signal });
  return (await res.json()) as SearchResponse;
}

/** POST /app/api/auth/logout (204). The API checks Origin against PUBLIC_URL. */
export async function logout(): Promise<void> {
  await request("/app/api/auth/logout", { method: "POST" });
}

/** Start SSO (docs/auth.md): the API only honours local /app paths in return_to. */
export function loginUrl(returnTo: string): string {
  const safe = returnTo.startsWith("/app") && !returnTo.startsWith("/app/api") ? returnTo : "/app/";
  return `/app/api/auth/login?return_to=${encodeURIComponent(safe)}`;
}
