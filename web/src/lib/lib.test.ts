import { describe, expect, it } from "vitest";
import { loginUrl } from "./api";
import { matches, middleTruncate, plural } from "./format";
import { loginErrorCopy } from "./loginErrors";
import { groupByRepo, segments } from "./results";
import { nextTheme } from "./theme";
import { parseState, toApiParams, toQueryString } from "./urlState";
import { file } from "../test/helpers";

describe("urlState", () => {
  it("round-trips every parameter through the URL", () => {
    const s = parseState("?q=parseConfig&regex=1&case=1&repo=platform/api&repo=platform/cli&lang=Go&path=internal/&page=3");
    expect(s).toEqual({ q: "parseConfig", regex: true, caseSensitive: true, repos: ["platform/api", "platform/cli"], langs: ["Go"], path: "internal/", page: 3 });
    expect(parseState(toQueryString(s))).toEqual(s);
  });

  it("uses defaults for missing or bad values", () => {
    expect(parseState("?page=-2&regex=true")).toMatchObject({ q: "", regex: false, page: 1 });
    expect(toQueryString(parseState(""))).toBe("");
  });

  it("maps to the API contract (regex=true, case=true, repeated filters)", () => {
    const p = toApiParams(parseState("?q=a%28&regex=1&case=1&repo=x/y&lang=Go&path=src/"), 2);
    expect(p.toString()).toBe("q=a%28&regex=true&case=true&repo=x%2Fy&lang=Go&path=src%2F&page=2");
  });
});

describe("format", () => {
  it("pluralizes and formats numbers in English", () => {
    expect(plural(1, "file", "files")).toBe("1 file");
    expect(plural(1234, "file", "files")).toBe("1,234 files");
    expect(matches(500, true)).toBe("500+ matches");
  });

  it("truncates long paths in the middle and keeps the file name", () => {
    const t = middleTruncate("internal/very/long/directory/structure/that/goes/on/and/on/config/parse.go", 40);
    expect(t.endsWith("/parse.go")).toBe(true);
    expect(t).toContain("…");
    expect(t.length).toBeLessThanOrEqual(40);
  });
});

describe("results", () => {
  it("splits snippets on API ranges (UTF-16 offsets), merging overlaps", () => {
    expect(segments("func parseConfig(p)", [{ start: 5, end: 16 }])).toEqual([
      { text: "func ", mark: false },
      { text: "parseConfig", mark: true },
      { text: "(p)", mark: false },
    ]);
    expect(segments("aaaa", [{ start: 0, end: 2 }, { start: 1, end: 3 }, { start: 9, end: 12 }])).toEqual([
      { text: "aaa", mark: true },
      { text: "a", mark: false },
    ]);
  });

  it("groups files by repo in API order and merges later pages", () => {
    const g = groupByRepo([file("a/x", "1.go", [{ line: 1, snippet: "x", ranges: [] }]), file("b/y", "2.go", []), file("a/x", "3.go", [])]);
    expect(g.map((x) => [x.repo, x.files.length])).toEqual([["a/x", 2], ["b/y", 1]]);
    expect(g[0].repoUrl).toBe("http://gitlab.test/a/x");
  });
});

describe("auth helpers", () => {
  it("only passes local /app paths as return_to", () => {
    expect(loginUrl("/app/?q=x")).toBe("/app/api/auth/login?return_to=%2Fapp%2F%3Fq%3Dx");
    expect(loginUrl("https://evil.test/")).toBe("/app/api/auth/login?return_to=%2Fapp%2F");
    expect(loginUrl("/app/api/me")).toBe("/app/api/auth/login?return_to=%2Fapp%2F");
  });

  it("maps every login_error code from docs/auth.md to spec copy", () => {
    expect(loginErrorCopy("access_denied").title).toBe("Sign-in cancelled");
    expect(loginErrorCopy("invalid_state").title).toBe("Sign-in link expired");
    expect(loginErrorCopy("token_exchange_failed").title).toBe("We couldn't finish signing you in");
    expect(loginErrorCopy("invalid_request").title).toBe("We couldn't finish signing you in");
    expect(loginErrorCopy("gitlab_unavailable").title).toBe("GitLab is unreachable");
    expect(loginErrorCopy("authorization_failed").title).toBe("Sign-in isn't set up correctly");
    expect(loginErrorCopy("internal_error").title).toBe("Something went wrong while signing in");
  });

  it("cycles the theme system -> light -> dark -> system", () => {
    expect(nextTheme("system")).toBe("light");
    expect(nextTheme("light")).toBe("dark");
    expect(nextTheme("dark")).toBe("system");
  });
});
