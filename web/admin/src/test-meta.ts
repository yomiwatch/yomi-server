// A text matcher for a Meta line (components/Meta.tsx) in tests: the
// element whose separate parts are exactly `parts`, e.g.
// getByText(meta("38 series", "1,204 episodes")). The hidden commas for
// screen readers are not part of the parts.
import type { MatcherFunction } from "@testing-library/dom";

export function meta(...parts: string[]): MatcherFunction {
  return (_content, el) =>
    !!el && el.classList.contains("meta") && [...el.children].map((c) => c.firstChild?.textContent).join("\u0000") === parts.join("\u0000");
}
