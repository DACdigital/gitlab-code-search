// Full-page navigation (sign-in redirects). A module function so tests can replace it.
export const nav = {
  assign(url: string): void {
    window.location.assign(url);
  },
};

export function navigate(url: string): void {
  nav.assign(url);
}
