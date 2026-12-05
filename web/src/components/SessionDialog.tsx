// Session expired / blocked dialog (GIT-7 spec §3.6). No close button, Esc does nothing.
import { BLOCKED } from "../lib/loginErrors";
import { Modal } from "./Modal";
import { SignInButton } from "./SignInPanel";

export function SessionDialog({ kind, returnTo }: { kind: "expired" | "blocked"; returnTo: string }) {
  const title = kind === "expired" ? "Your session has expired" : BLOCKED.title;
  const body = kind === "expired" ? "Sign in again to keep searching. Your current search will be restored." : BLOCKED.body;
  return (
    <Modal labelledBy="session-title" describedBy="session-body">
      <h2 id="session-title" class="dialog__title">
        {title}
      </h2>
      <p id="session-body">{body}</p>
      <div class="dialog__actions dialog__actions--center">
        <SignInButton returnTo={returnTo} />
      </div>
    </Modal>
  );
}
