// Sign-in error copy (GIT-7 spec §3.4) keyed by the API's login_error codes (docs/auth.md, GIT-11).
// The spec's draft code names are accepted as aliases.
export interface LoginErrorCopy {
  title: string;
  body: string;
  technical?: boolean; // show the code in a "Technical details" block
}

const CANCELLED: LoginErrorCopy = {
  title: "Sign-in cancelled",
  body: "You didn't authorize GitLab Code Search in GitLab. To search code, sign in again and select Authorize.",
};
const EXPIRED: LoginErrorCopy = {
  title: "Sign-in link expired",
  body: "Your sign-in attempt expired or was opened in another tab. Please start again.",
};
const EXCHANGE: LoginErrorCopy = {
  title: "We couldn't finish signing you in",
  body: "GitLab didn't accept the sign-in request. Please try again. If it keeps happening, contact your administrator.",
};
const UNREACHABLE: LoginErrorCopy = {
  title: "GitLab is unreachable",
  body: "We couldn't reach GitLab. Check your connection or try again in a few minutes.",
};
const MISCONFIGURED: LoginErrorCopy = {
  title: "Sign-in isn't set up correctly",
  body: "The GitLab application for GitLab Code Search is misconfigured. Contact your administrator.",
  technical: true,
};
export const BLOCKED: LoginErrorCopy = {
  title: "Your GitLab account can't be used",
  body: "GitLab reports that your account is blocked or deactivated.",
};
const UNKNOWN: LoginErrorCopy = {
  title: "Something went wrong while signing in",
  body: "Please try again.",
  technical: true,
};

const BY_CODE: Record<string, LoginErrorCopy> = {
  access_denied: CANCELLED,
  invalid_state: EXPIRED,
  invalid_request: EXCHANGE,
  token_exchange_failed: EXCHANGE,
  exchange_failed: EXCHANGE,
  gitlab_unavailable: UNREACHABLE,
  gitlab_unreachable: UNREACHABLE,
  authorization_failed: MISCONFIGURED,
  misconfigured: MISCONFIGURED,
  blocked_user: BLOCKED,
};

export function loginErrorCopy(code: string): LoginErrorCopy {
  return BY_CODE[code] ?? UNKNOWN;
}
