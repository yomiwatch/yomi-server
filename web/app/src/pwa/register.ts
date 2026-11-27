// The service worker exists only so browsers treat the app as installable. It
// caches nothing (see public/sw.js). Registered in production builds only.
export function registerServiceWorker(): void {
  if (!import.meta.env.PROD || !("serviceWorker" in navigator)) return;
  void navigator.serviceWorker.register("/web/sw.js", { scope: "/web/" }).catch(() => {});
}
