// Only here so browsers treat Yomi as an installable app. There is deliberately
// no fetch handler: nothing is cached, and API calls and video always go
// straight to the network.
self.addEventListener("install", () => {
  self.skipWaiting();
});
self.addEventListener("activate", (event) => {
  event.waitUntil(self.clients.claim());
});
