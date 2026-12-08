import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { entryKey } from "./back";
import { record, remembered, restore, RESTORE_MS, trackScroll } from "./scroll";

// jsdom has no layout: the page's height, scrollY and scrollTo are faked here.
let height = 0;
let y = 0;
const scrollTo = vi.fn((_x: number, top: number) => {
  y = top;
});

function rows(...lefts: number[]): HTMLElement[] {
  document.body.innerHTML = lefts.map(() => '<ul class="row-list"></ul>').join("");
  const lists = Array.from(document.querySelectorAll<HTMLElement>(".row-list"));
  lists.forEach((el, i) => (el.scrollLeft = lefts[i]));
  return lists;
}

beforeAll(() => {
  Object.defineProperty(window, "scrollY", { get: () => y, configurable: true });
  Object.defineProperty(window, "innerHeight", { value: 800, configurable: true });
  Object.defineProperty(document.documentElement, "scrollHeight", { get: () => height, configurable: true });
  vi.stubGlobal("scrollTo", scrollTo);
  trackScroll();
});

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "requestAnimationFrame", "cancelAnimationFrame", "Date"] });
  window.history.replaceState({ yomiIdx: 0 }, "", "/web/");
  document.body.innerHTML = "";
  height = 0;
  y = 0;
  restore(undefined); // ends a restore an earlier test left running
  scrollTo.mockClear();
});

afterEach(() => vi.useRealTimers());

describe("entries", () => {
  it("gives every push its own key and keeps it on replace", () => {
    window.history.pushState(null, "", "/web/movies");
    const a = entryKey();
    window.history.replaceState(null, "", "/web/movies?sort=az");
    expect(entryKey()).toBe(a);
    window.history.pushState(null, "", "/web/title/1");
    expect(entryKey()).not.toBe(a);
  });
});

describe("remembering", () => {
  it("stores the page's position on a click, before the router shows the next page", () => {
    height = 3000;
    y = 1200;
    const lists = rows(0, 340);
    const home = entryKey();
    lists[1].dispatchEvent(new MouseEvent("click", { bubbles: true }));
    window.history.pushState(null, "", "/web/title/1");
    expect(remembered(home)).toEqual({ y: 1200, rows: [0, 340] });
  });

  it("keeps it in sessionStorage for a reload", () => {
    y = 50;
    record();
    expect(sessionStorage.getItem("yomi.scroll")).toContain(`"${entryKey()}"`);
  });
});

describe("restoring", () => {
  it("waits until the page is tall enough and the rows are there", () => {
    restore({ y: 1500, rows: [0, 300] });
    vi.advanceTimersToNextFrame();
    expect(y).toBe(0); // still loading: nothing to scroll

    height = 3000;
    const lists = rows(0, 0);
    vi.advanceTimersToNextFrame();
    expect(y).toBe(1500);
    expect(lists[1].scrollLeft).toBe(300);
  });

  it("goes as far as it can while the page grows", () => {
    restore({ y: 1500, rows: [] });
    height = 1800;
    vi.advanceTimersToNextFrame();
    expect(y).toBe(1000);
    height = 3000;
    vi.advanceTimersToNextFrame();
    expect(y).toBe(1500);
  });

  it("stops when the user scrolls", () => {
    restore({ y: 1500, rows: [] });
    window.dispatchEvent(new Event("wheel"));
    height = 3000;
    vi.advanceTimersToNextFrame();
    expect(y).toBe(0);
  });

  it("gives up after a while", () => {
    restore({ y: 1500, rows: [] });
    vi.advanceTimersByTime(RESTORE_MS + 100);
    height = 3000;
    vi.advanceTimersToNextFrame();
    expect(y).toBe(0);
  });

  it("goes to the top for a page it does not know", () => {
    y = 900;
    restore(undefined);
    expect(scrollTo).toHaveBeenCalledWith(0, 0);
  });

  it("does not overwrite the target with the loading page's position", () => {
    window.history.pushState(null, "", "/web/a");
    const key = entryKey();
    restore({ y: 1500, rows: [] });
    record(); // a scroll event while the page is still short
    expect(remembered(key)).toBeUndefined();
  });

  it("puts the page back after the browser's Back", async () => {
    height = 3000;
    y = 700;
    window.history.pushState(null, "", "/web/home");
    record(); // as a scroll does
    window.history.pushState(null, "", "/web/title/1");
    y = 0;
    window.history.back();
    await vi.waitFor(() => expect(window.location.pathname).toBe("/web/home"), { interval: 1 });
    vi.advanceTimersToNextFrame();
    expect(y).toBe(700);
  });
});
