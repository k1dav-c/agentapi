import {afterEach, describe, expect, spyOn, test} from "bun:test";
import {act} from "react";
import {toast} from "sonner";
import {withDOM} from "@/test/dom";
import {renderHook} from "@/test/render";
import {useAction} from "./use-action";

withDOM();

let unmount: (() => Promise<void>) | undefined;
afterEach(async () => {
  await unmount?.();
  unmount = undefined;
});

describe("useAction", () => {
  test("a failure shows in error until reset, and runs resolve to whether they went through", async () => {
    const hook = await renderHook(() => useAction(), {});
    unmount = hook.unmount;
    let went: boolean | undefined;
    await act(async () => {
      went = await hook.result.current.run(async () => {
        throw new Error("The hub said no");
      });
    });
    expect(went).toBe(false);
    expect(hook.result.current.error).toBe("The hub said no");
    await act(async () => hook.result.current.reset());
    expect(hook.result.current.error).toBe("");
    await act(async () => {
      went = await hook.result.current.run(async () => {});
    });
    expect(went).toBe(true);
  });

  test("with failed, a toast says why instead", async () => {
    const shown = spyOn(toast, "error").mockImplementation(() => "toast");
    try {
      const hook = await renderHook(() => useAction(), {});
      unmount = hook.unmount;
      await act(async () => {
        await hook.result.current.run(
          async () => {
            throw new Error("OpenRouter is down");
          },
          {failed: "Couldn't refresh the prices"},
        );
      });
      expect(shown).toHaveBeenCalledWith("Couldn't refresh the prices", {description: "OpenRouter is down"});
      expect(hook.result.current.error).toBe("");
      expect(hook.result.current.busy).toBe(false);
    } finally {
      shown.mockRestore();
    }
  });
});
