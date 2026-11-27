// "Open in the app" on the invitation and password-link pages: a yomi:// link the
// native iOS app handles, shown on iPhone only and not inside the installed web app.

export function appLink(kind: "invite" | "password", origin: string, token: string): string {
  return `yomi://${kind}?server=${encodeURIComponent(origin)}&token=${encodeURIComponent(token)}`;
}

export function showAppLink(ua: string, standalone: boolean): boolean {
  return ua.includes("iPhone") && !standalone;
}

/** showAppLink for the current browser. */
export function showAppLinkHere(): boolean {
  const standalone = typeof matchMedia === "function" && matchMedia("(display-mode: standalone)").matches;
  return showAppLink(navigator.userAgent, standalone);
}
