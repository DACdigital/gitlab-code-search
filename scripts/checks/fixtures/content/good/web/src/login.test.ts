// JS identifiers ending in "url(" and `new URL(` are not CSS url() (GIT-14): this must pass.
expect(loginUrl("https://evil.test/")).toBe("/app/api/auth/login?return_to=%2Fapp%2F");
const u = new URL("https://example.test/a", location.href);
