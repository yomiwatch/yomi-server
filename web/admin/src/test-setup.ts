// jsdom has no layout engine and lacks scrollIntoView, which the router
// calls when it navigates to a #hash. Tests that need to assert scrolling
// stub it themselves; this default keeps the rest from failing.
if (!Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = function scrollIntoView() {};
}
