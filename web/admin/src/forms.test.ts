import { describe, expect, it } from "vitest";
import { createRoot } from "solid-js";
import { createAction } from "./forms";
import { ApiError } from "./api/client";

function deferred<T>() {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

describe("createAction", () => {
  it("ignores a second call while the first is pending", async () => {
    await createRoot(async (dispose) => {
      const d = deferred<string>();
      let calls = 0;
      const action = createAction((x: number) => {
        calls++;
        return d.promise.then((s) => `${s}${x}`);
      });
      const first = action.run(1);
      expect(action.pending()).toBe(true);
      const second = await action.run(2);
      expect(second).toBeUndefined();
      expect(calls).toBe(1);
      d.resolve("ok");
      expect(await first).toBe("ok1");
      expect(action.pending()).toBe(false);
      dispose();
    });
  });

  it("keeps the error until the next run starts", async () => {
    await createRoot(async (dispose) => {
      let fail = true;
      const action = createAction(async () => {
        if (fail) throw new ApiError(409, "library_scanning", "busy");
        return 1;
      });
      expect(await action.run()).toBeUndefined();
      expect(action.error()).toMatchObject({ code: "library_scanning" });
      fail = false;
      const next = action.run();
      expect(action.error()).toBeUndefined();
      expect(await next).toBe(1);
      expect(action.error()).toBeUndefined();
      dispose();
    });
  });

  it("clears the error with reset", async () => {
    await createRoot(async (dispose) => {
      const action = createAction(async () => {
        throw new ApiError(409, "last_household", "last");
      });
      await action.run();
      expect(action.error()).toMatchObject({ code: "last_household" });
      action.reset();
      expect(action.error()).toBeUndefined();
      dispose();
    });
  });

  it("turns other exceptions into an ApiError", async () => {
    await createRoot(async (dispose) => {
      const action = createAction(async () => {
        throw new Error("boom");
      });
      await action.run();
      expect(action.error()).toBeInstanceOf(ApiError);
      expect(action.error()?.message).toBe("boom");
      dispose();
    });
  });

  it("writes no state after its owner is disposed", async () => {
    const d = deferred<string>();
    let action!: ReturnType<typeof createAction<[], string>>;
    createRoot((dispose) => {
      action = createAction(() => d.promise);
      void action.run().then(() => undefined);
      dispose();
    });
    d.reject(new ApiError(500, "internal_error", "boom"));
    await new Promise((r) => setTimeout(r));
    // Still as it was when the owner went away.
    expect(action.pending()).toBe(true);
    expect(action.error()).toBeUndefined();
  });
});
