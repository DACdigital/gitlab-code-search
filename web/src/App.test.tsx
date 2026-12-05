// Component tests for the web app against a mocked API (GIT-7 spec §13 acceptance checklist).
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "./App";
import { nav } from "./lib/nav";
import { alice, file, json, mockFetch, page, setUrl } from "./test/helpers";

const parseGo = file("platform/api", "internal/config/parse.go", [
  { line: 42, snippet: "func parseConfig(path string) (*Config, error) {", ranges: [[5, 16]] },
  { line: 87, snippet: "\tcfg, err := parseConfig(p)", ranges: [[13, 24]] },
]);
const mainGo = file("platform/cli", "cmd/main.go", [{ line: 3, snippet: "x := parseConfig()", ranges: [[5, 16]] }]);

let assign: ReturnType<typeof vi.fn<(url: string) => void>>;
beforeEach(() => {
  setUrl("/app/");
  assign = vi.fn<(url: string) => void>();
  vi.spyOn(nav, "assign").mockImplementation(assign);
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

async function signedIn(routes: Parameters<typeof mockFetch>[0] = {}) {
  const m = mockFetch({ "/app/api/me": alice, ...routes });
  render(<App />);
  await screen.findByRole("button", { name: /Alice Dev, account menu/ });
  return m;
}

async function searchFor(text: string) {
  const user = userEvent.setup();
  const box = screen.getByRole("searchbox", { name: "Search code" });
  await user.clear(box);
  await user.type(box, `${text}{Enter}`);
  return user;
}

describe("sign-in (GitLab SSO only)", () => {
  it("signed out: shows only 'Sign in with GitLab', with the query carried to return_to", async () => {
    setUrl("/app/?q=foo&regex=1");
    mockFetch({ "/app/api/me": json({ error: "unauthenticated" }, 401) });
    render(<App />);
    const btn = await screen.findByRole("button", { name: "Sign in with GitLab" });
    expect(screen.getByText("Sign in to see results for “foo”.")).toBeInTheDocument();
    expect(document.querySelector("input[type=password]")).toBeNull();
    expect(screen.queryByRole("searchbox")).toBeNull();
    await waitFor(() => expect(btn).toHaveFocus());
    fireEvent.click(btn);
    expect(assign).toHaveBeenCalledWith("/app/api/auth/login?return_to=%2Fapp%2F%3Fq%3Dfoo%26regex%3D1");
    expect(btn).toHaveAttribute("aria-busy", "true");
    expect(btn).toHaveTextContent("Redirecting to GitLab…");
    fireEvent.click(btn);
    expect(assign).toHaveBeenCalledTimes(1); // no double submit
  });

  it("renders a callback error, focuses its title and offers 'Try again'", async () => {
    setUrl("/app/?login_error=access_denied");
    mockFetch({ "/app/api/me": json({ error: "unauthenticated" }, 401) });
    render(<App />);
    const title = await screen.findByText("Sign-in cancelled");
    expect(screen.getByRole("alert")).toContainElement(title);
    await waitFor(() => expect(title).toHaveFocus());
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
    expect(window.location.search).toBe(""); // the code is not sticky
  });

  it("shows technical details for a misconfigured app", async () => {
    setUrl("/app/?login_error=authorization_failed");
    mockFetch({ "/app/api/me": json({ error: "unauthenticated" }, 401) });
    render(<App />);
    expect(await screen.findByText("Sign-in isn't set up correctly")).toBeInTheDocument();
    expect(screen.getByText("Technical details")).toBeInTheDocument();
  });

  it("sign out POSTs to the API and shows the signed-out banner", async () => {
    const m = await signedIn({ "/app/api/auth/logout": () => new Response(null, { status: 204 }) });
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: /account menu/ }));
    await user.click(screen.getByRole("menuitem", { name: "Sign out" }));
    expect(await screen.findByText(/You have signed out of GitLab Code Search/)).toBeInTheDocument();
    const call = m.calls.find((c) => c.url.pathname === "/app/api/auth/logout");
    expect(call?.init?.method).toBe("POST");
  });
});

describe("search", () => {
  it("initial state shows the empty page with examples", async () => {
    await signedIn();
    expect(screen.getByText("Search code across your GitLab projects")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /TODO/ })).toBeInTheDocument();
  });

  it("runs a search on Enter, syncs the URL and renders grouped, highlighted results", async () => {
    const m = await signedIn({ "/app/api/search": page([parseGo, mainGo]) });
    await searchFor("parseConfig");
    expect(await screen.findByRole("heading", { level: 2, name: /3 matches in 2 files across 2 repositories/ })).toBeInTheDocument();
    expect(window.location.search).toBe("?q=parseConfig");
    expect(m.searches()[0].get("q")).toBe("parseConfig");

    const repo = screen.getByRole("heading", { level: 3, name: "platform/api" });
    expect(repo).toBeInTheDocument();
    const marks = document.querySelectorAll("mark");
    expect(marks).toHaveLength(3);
    expect(marks[0]).toHaveTextContent("parseConfig");

    const line = screen.getByRole("link", { name: /Line 42 in GitLab/ });
    expect(line).toHaveAttribute("href", "http://gitlab.test/platform/api/-/blob/abc1234def/internal/config/parse.go#L42");
    expect(line).toHaveAttribute("target", "_blank");
    expect(line).toHaveAttribute("rel", "noopener noreferrer");
    expect(screen.getByRole("heading", { level: 4, name: /internal\/config\/parse.go/ })).toBeInTheDocument();
    expect(screen.getByText("lines omitted")).toBeInTheDocument(); // gap between line 42 and 87
    expect(screen.getByText("All 3 matches shown")).toBeInTheDocument();
    expect(screen.getByRole("searchbox")).toHaveFocus(); // focus stays in the box
  });

  it("toggles regex and case: aria-pressed, URL and API params, re-runs the search", async () => {
    const m = await signedIn({ "/app/api/search": page([parseGo]) });
    const user = await searchFor("parse.*");
    await screen.findByRole("heading", { level: 2, name: /2 matches in 1 file/ });
    await user.click(screen.getByRole("button", { name: "Regular expression" }));
    expect(screen.getByRole("button", { name: "Regular expression" })).toHaveAttribute("aria-pressed", "true");
    await user.click(screen.getByRole("button", { name: "Match case" }));
    await waitFor(() => expect(m.searches()).toHaveLength(3));
    expect(window.location.search).toBe("?q=parse.*&regex=1&case=1");
    expect(m.searches()[2].get("regex")).toBe("true");
    expect(m.searches()[2].get("case")).toBe("true");
    expect(screen.getByText("regex")).toBeInTheDocument(); // badge in the box
  });

  it("restores a search from the URL on load", async () => {
    setUrl("/app/?q=parseConfig&repo=platform/api&lang=Go");
    const m = await signedIn({ "/app/api/search": page([parseGo]) });
    await screen.findByRole("heading", { level: 2, name: /2 matches in 1 file/ });
    expect(m.searches()[0].getAll("repo")).toEqual(["platform/api"]);
    expect(m.searches()[0].getAll("lang")).toEqual(["Go"]);
    expect(screen.getByRole("searchbox")).toHaveValue("parseConfig");
    expect(screen.getByText("repo:platform/api")).toBeInTheDocument();
  });

  it("filters: adds chips, removes them and Clear all keeps q", async () => {
    const m = await signedIn({ "/app/api/search": page([parseGo]) });
    const user = await searchFor("parseConfig");
    await screen.findByRole("heading", { level: 2, name: /2 matches/ });
    const lang = screen.getAllByRole("combobox", { name: "Language" })[0];
    await user.type(lang, "Go{Enter}");
    expect(await screen.findByText("lang:Go")).toBeInTheDocument();
    const path = screen.getAllByRole("textbox", { name: "Path" })[0];
    await user.type(path, "internal/{Enter}");
    expect(await screen.findByText("path:internal/")).toBeInTheDocument();
    expect(window.location.search).toBe("?q=parseConfig&lang=Go&path=internal%2F");
    await user.click(screen.getByRole("button", { name: "Remove filter lang Go" }));
    expect(window.location.search).toBe("?q=parseConfig&path=internal%2F");
    await user.click(screen.getByRole("button", { name: "Clear all" }));
    expect(window.location.search).toBe("?q=parseConfig");
    expect(m.searches().at(-1)?.get("path")).toBeNull();
  });

  it("no results: tips depend on the state", async () => {
    setUrl("/app/?q=nothing&regex=1&case=1&lang=Go");
    await signedIn({ "/app/api/search": page([]) });
    expect(await screen.findByText("nothing")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Switch to literal" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Turn it off" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Clear all filters" })).toBeInTheDocument();
    expect(screen.getByText(/check that you have access to it in GitLab/)).toBeInTheDocument();
  });

  it("invalid regex: inline error on the box, results kept, 'Search as literal' recovers", async () => {
    let calls = 0;
    const m = await signedIn({
      "/app/api/search": (url: URL) => {
        calls++;
        return url.searchParams.get("regex") === "true" ? json({ error: "invalid regex in q: missing closing ): `a(`" }, 400) : json(page([parseGo]));
      },
    });
    const user = await searchFor("a(");
    await screen.findByRole("heading", { level: 2, name: /2 matches/ });
    await user.click(screen.getByRole("button", { name: "Regular expression" }));
    expect(await screen.findByText("Invalid regular expression: missing closing ): `a(`")).toBeInTheDocument();
    const box = screen.getByRole("searchbox");
    expect(box).toHaveAttribute("aria-invalid", "true");
    expect(box).toHaveAttribute("aria-describedby", "search-error");
    expect(screen.getByRole("heading", { level: 2, name: /2 matches/ })).toBeInTheDocument(); // results not cleared
    await user.click(screen.getByRole("button", { name: "Search as literal text instead" }));
    await waitFor(() => expect(box).not.toHaveAttribute("aria-invalid"));
    expect(window.location.search).toBe("?q=a%28");
    expect(calls).toBe(3);
    expect(m.searches().at(-1)?.get("regex")).toBeNull();
  });

  it("server error: danger card with the reference and Retry", async () => {
    let fail = true;
    await signedIn({
      "/app/api/search": () => (fail ? json({ error: "search unavailable" }, 503, { "X-Request-Id": "req-42" }) : json(page([parseGo]))),
    });
    const user = await searchFor("x");
    expect(await screen.findByText("Search is unavailable right now")).toBeInTheDocument();
    expect(screen.getByText("req-42")).toBeInTheDocument();
    fail = false;
    await user.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByRole("heading", { level: 2, name: /2 matches/ })).toBeInTheDocument();
  });

  it("timeout (504): danger card with the timeout copy", async () => {
    await signedIn({ "/app/api/search": json({ error: "search timed out" }, 504) });
    await searchFor("x");
    expect(await screen.findByText(/The search timed out, so results may be incomplete/)).toBeInTheDocument();
  });

  it("rate limited (429): warning and the Search button is disabled", async () => {
    await signedIn({ "/app/api/search": json({ error: "slow down" }, 429, { "Retry-After": "2" }) });
    await searchFor("x");
    expect(await screen.findByText(/You're searching very fast/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Search" })).toBeDisabled();
  });

  it("truncated results show the capped warning", async () => {
    await signedIn({ "/app/api/search": page([parseGo], { matches: 500, truncated: true }) });
    await searchFor("x");
    expect(await screen.findByRole("heading", { level: 2, name: /500\+ matches/ })).toBeInTheDocument();
    expect(screen.getAllByText(/Showing the first 500 matches/).length).toBeGreaterThan(0);
  });

  it("session expiry (401) opens the modal dialog with return_to = current search", async () => {
    await signedIn({ "/app/api/search": json({ error: "unauthenticated" }, 401) });
    setUrl("/app/");
    await searchFor("secret");
    const dialog = await screen.findByRole("dialog", { name: "Your session has expired" });
    await waitFor(() => expect(document.getElementById("app-main")).toHaveAttribute("inert"));
    fireEvent.keyDown(dialog, { key: "Escape" });
    expect(screen.getByRole("dialog")).toBeInTheDocument(); // Esc does nothing
    fireEvent.click(within(dialog).getByRole("button", { name: "Sign in with GitLab" }));
    expect(assign).toHaveBeenCalledWith("/app/api/auth/login?return_to=%2Fapp%2F%3Fq%3Dsecret");
  });

  it("load more appends results, updates page in the URL, moves focus and announces", async () => {
    const second = file("platform/api", "internal/config/other.go", [{ line: 9, snippet: "parseConfig", ranges: [[0, 11]] }]);
    await signedIn({
      "/app/api/search": (url: URL) =>
        url.searchParams.get("page") === "2" ? json(page([second], { page: 2, matches: 4, files: 3 })) : json(page([parseGo, mainGo], { has_more: true, matches: 4, files: 3 })),
    });
    const user = await searchFor("parseConfig");
    expect(await screen.findByText("Showing 3 of 4 matches · 2 files")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Load more results" }));
    expect(await screen.findByText("All 4 matches shown")).toBeInTheDocument();
    expect(window.location.search).toBe("?q=parseConfig&page=2");
    // merged into the existing platform/api group
    expect(screen.getAllByRole("heading", { level: 3 })).toHaveLength(2);
    await waitFor(() => expect(screen.getByRole("heading", { level: 4, name: /other.go/ })).toHaveFocus());
    expect(screen.getByText("Loaded 1 more match")).toBeInTheDocument();
  });

  it("collapses repository groups after the first five", async () => {
    const files = Array.from({ length: 7 }, (_, i) => file(`g/r${i}`, "a.go", [{ line: 1, snippet: "x", ranges: [[0, 1]] }]));
    await signedIn({ "/app/api/search": page(files) });
    await searchFor("x");
    await screen.findByRole("heading", { level: 2, name: /7 matches/ });
    const toggles = screen.getAllByRole("button", { expanded: true });
    expect(toggles.filter((t) => t.hasAttribute("data-group-toggle"))).toHaveLength(5);
    const collapsed = screen.getByRole("button", { name: "g/r6" });
    expect(collapsed).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(collapsed);
    expect(collapsed).toHaveAttribute("aria-expanded", "true");
  });

  it("shows skeletons after 150 ms and the slow note with Cancel after 5 s", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let release: (r: Response) => void = () => {};
    await signedIn({ "/app/api/search": () => new Promise<Response>((r) => (release = r)) });
    fireEvent.input(screen.getByRole("searchbox"), { target: { value: "slow" } });
    fireEvent.submit(screen.getByRole("search"));
    await act(async () => {
      vi.advanceTimersByTime(200);
    });
    expect(screen.getByText("Searching…")).toBeInTheDocument();
    await act(async () => {
      vi.advanceTimersByTime(5000);
    });
    expect(screen.getByText(/Still searching/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.getAllByText(/Search cancelled/).length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: "Search again" })).toBeInTheDocument();
    release(json(page([parseGo])));
  });
});

describe("keyboard and dialogs", () => {
  it("'/' focuses the box; single-key shortcuts are ignored while typing", async () => {
    await signedIn();
    const box = screen.getByRole("searchbox");
    (document.activeElement as HTMLElement)?.blur();
    fireEvent.keyDown(document.body, { key: "/" });
    expect(box).toHaveFocus();
    fireEvent.keyDown(box, { key: "?" });
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("Alt+R toggles regex even inside the search box", async () => {
    await signedIn();
    const box = screen.getByRole("searchbox");
    fireEvent.keyDown(box, { key: "®", code: "KeyR", altKey: true });
    expect(screen.getByRole("button", { name: "Regular expression" })).toHaveAttribute("aria-pressed", "true");
    expect(window.location.search).toBe("?regex=1");
  });

  it("'?' opens help, Esc closes it and focus returns to the opener", async () => {
    await signedIn();
    const trigger = screen.getByRole("button", { name: "Search help" });
    trigger.focus();
    fireEvent.keyDown(trigger, { key: "?" });
    const dialog = await screen.findByRole("dialog", { name: "Search syntax" });
    expect(dialog).toContainElement(document.activeElement as HTMLElement);
    fireEvent.keyDown(dialog, { key: "Escape" });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(trigger).toHaveFocus();
  });

  it("the help dialog traps Tab focus", async () => {
    await signedIn();
    fireEvent.click(screen.getByRole("button", { name: "Search help" }));
    const dialog = await screen.findByRole("dialog");
    const close = within(dialog).getByRole("button", { name: "Close help" });
    expect(close).toHaveFocus();
    fireEvent.keyDown(dialog, { key: "Tab", shiftKey: true });
    expect(close).toHaveFocus(); // only focusable element: wraps to itself
  });

  it("j/k move between file cards", async () => {
    await signedIn({ "/app/api/search": page([parseGo, mainGo]) });
    await searchFor("parseConfig");
    await screen.findByRole("heading", { level: 2, name: /3 matches/ });
    (document.activeElement as HTMLElement).blur();
    const headings = document.querySelectorAll<HTMLElement>("[data-file-heading]");
    Object.defineProperty(HTMLElement.prototype, "offsetParent", { configurable: true, get: () => document.body });
    fireEvent.keyDown(document.body, { key: "j" });
    expect(headings[0]).toHaveFocus();
    fireEvent.keyDown(headings[0], { key: "j" });
    expect(headings[1]).toHaveFocus();
    fireEvent.keyDown(headings[1], { key: "k" });
    expect(headings[0]).toHaveFocus();
  });

  it("theme toggle cycles and persists in localStorage['gcs-theme']", async () => {
    await signedIn();
    const btn = screen.getByRole("button", { name: "Theme: system" });
    fireEvent.click(btn);
    expect(document.documentElement).toHaveAttribute("data-theme", "light");
    expect(localStorage.getItem("gcs-theme")).toBe("light");
    fireEvent.click(screen.getByRole("button", { name: "Theme: light" }));
    expect(document.documentElement).toHaveAttribute("data-theme", "dark");
    fireEvent.click(screen.getByRole("button", { name: "Theme: dark" }));
    expect(document.documentElement).not.toHaveAttribute("data-theme");
    expect(localStorage.getItem("gcs-theme")).toBe("system");
  });

  it("user menu: Esc closes it and returns focus to the button", async () => {
    await signedIn();
    const btn = screen.getByRole("button", { name: /account menu/ });
    fireEvent.click(btn);
    expect(btn).toHaveAttribute("aria-expanded", "true");
    const menu = screen.getByRole("menu");
    await waitFor(() => expect(within(menu).getAllByRole("menuitem")[0]).toHaveFocus());
    fireEvent.keyDown(menu, { key: "ArrowDown" });
    expect(within(menu).getByRole("menuitem", { name: "Sign out" })).toHaveFocus();
    fireEvent.keyDown(menu, { key: "Escape" });
    expect(screen.queryByRole("menu")).toBeNull();
    expect(btn).toHaveFocus();
  });
});
