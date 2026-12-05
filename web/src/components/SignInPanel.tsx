// Signed-out screen (GIT-7 spec §3.2–3.4). GitLab SSO is the only way to sign in.
import { useEffect, useRef, useState } from "preact/hooks";
import { loginUrl } from "../lib/api";
import { loginErrorCopy } from "../lib/loginErrors";
import { navigate } from "../lib/nav";
import { Alert } from "./Alert";
import { GitLabIcon, Spinner } from "./icons";

interface Props {
  returnTo: string;
  query?: string;
  errorCode?: string;
  signedOut?: boolean;
}

export function SignInButton({ returnTo, label = "Sign in with GitLab", autoFocus = false }: { returnTo: string; label?: string; autoFocus?: boolean }) {
  const [busy, setBusy] = useState(false);
  const ref = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (autoFocus) ref.current?.focus();
  }, []);
  return (
    <button
      ref={ref}
      type="button"
      class="btn btn--primary btn--signin"
      aria-busy={busy}
      aria-disabled={busy}
      onClick={() => {
        if (busy) return;
        setBusy(true);
        navigate(loginUrl(returnTo));
      }}
    >
      {busy ? <Spinner /> : <GitLabIcon />}
      <span>{busy ? "Redirecting to GitLab…" : label}</span>
    </button>
  );
}

export function SignInPanel({ returnTo, query, errorCode, signedOut }: Props) {
  const err = errorCode ? loginErrorCopy(errorCode) : null;
  return (
    <section class="signin" aria-labelledby="signin-title">
      <h1 id="signin-title" class="signin__title">
        Search all the code you can read in GitLab.
      </h1>
      {signedOut && !err && (
        <Alert variant="info">You have signed out of GitLab Code Search. You may still be signed in to GitLab.</Alert>
      )}
      {err && (
        <Alert variant="danger" title={err.title} titleId="signin-error-title" focusTitle>
          <p>{err.body}</p>
          {err.technical && (
            <details class="tech-details">
              <summary>Technical details</summary>
              <code>login_error={errorCode}</code>
            </details>
          )}
        </Alert>
      )}
      {query && <p class="muted">Sign in to see results for “{query}”.</p>}
      <SignInButton returnTo={returnTo} label={err ? "Try again" : "Sign in with GitLab"} autoFocus={!err} />
      <p class="signin__note muted">Signing in uses your GitLab account. You only see code you can read in GitLab.</p>
      <p>
        <a href="/">← Back to the product page</a>
      </p>
    </section>
  );
}
