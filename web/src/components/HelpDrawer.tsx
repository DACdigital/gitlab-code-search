// Query syntax and shortcut help (GIT-7 spec §5.4, §8). Documents only what the API supports
// (docs/openapi.yaml): the whole query is literal text, or RE2 when regex is on; filters are chips.
import { altKey } from "../lib/format";
import { CloseIcon, LockIcon } from "./icons";
import { Modal } from "./Modal";

export function HelpDrawer({ onClose }: { onClose: () => void }) {
  const alt = altKey();
  const shortcuts: [string, string][] = [
    ["/ or Ctrl/⌘+K", "Focus the search box"],
    ["Enter", "Run search"],
    ["Esc", "Clear the search box, or close a dialog"],
    [`${alt}R`, "Toggle regular expression"],
    [`${alt}C`, "Toggle match case"],
    ["j / k", "Next / previous file"],
    ["Shift+J / Shift+K", "Next / previous repository"],
    ["o or Enter", "Open the focused file in GitLab"],
    ["e", "Expand or collapse the focused repository"],
    ["m", "Load more results"],
    ["?", "Open this help"],
    ["t", "Switch theme (system, light, dark)"],
  ];
  return (
    <Modal labelledBy="help-title" onClose={onClose} variant="drawer">
      <div class="dialog__head">
        <h2 id="help-title" class="dialog__title">
          Search syntax
        </h2>
        <button type="button" class="icon-btn" aria-label="Close help" onClick={onClose}>
          <CloseIcon />
        </button>
      </div>
      <div class="help">
        <table class="help__table">
          <thead>
            <tr>
              <th scope="col">You type</th>
              <th scope="col">Finds</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <td><code>parseConfig</code></td>
              <td>the text “parseConfig” anywhere in a file</td>
            </tr>
            <tr>
              <td><code>read file</code></td>
              <td>the exact text including the space; every character matches itself</td>
            </tr>
            <tr>
              <td><code>func \w+Config\(</code> with <code>.*</code> on</td>
              <td>a regular expression match</td>
            </tr>
          </tbody>
        </table>
        <h3>Filters</h3>
        <p>
          Use the <strong>Repository</strong>, <strong>Language</strong> and <strong>Path</strong> filters under the search box. Several values of
          one filter match any of them; different filters must all match. Path matches part of the file path, or is a regular expression when{" "}
          <code>.*</code> is on. Typing <code>repo:</code> or <code>lang:</code> in the search box searches for that text literally.
        </p>
        <h3>Regular expressions</h3>
        <p>
          Turn on <code>.*</code> ({alt}R). Uses RE2 syntax: <code>func \w+Config\(</code>, <code>TODO\(.*\)</code>, <code>^import</code>. Lookaheads and
          backreferences are not supported.
        </p>
        <h3>Case</h3>
        <p>Searches ignore case unless <code>Aa</code> ({alt}C) is on.</p>
        <h3>Permissions</h3>
        <p>
          <LockIcon /> You only see code you can read in GitLab. Results reflect your GitLab permissions. Changes in GitLab can take up to a few
          minutes to show here.
        </p>
        <h3>Keyboard shortcuts</h3>
        <p class="muted">Single-key shortcuts are off while you type in a field.</p>
        <table class="help__table">
          <tbody>
            {shortcuts.map(([k, v]) => (
              <tr key={k}>
                <td><kbd>{k}</kbd></td>
                <td>{v}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Modal>
  );
}
