// A text matcher for a Meta line (components/Meta.tsx) in tests: the
// element whose separate parts are exactly `parts`, e.g.
// getByText(meta("38 series", "1,204 episodes")).
import type { MatcherFunction } from "@testing-library/dom";

export function meta(...parts: string[]): MatcherFunction {
  return (_content, el) =>
    !!el && el.classList.contains("meta") && [...el.children].map((c) => c.textContent).join("\u0000") === parts.join("\u0000");
}
