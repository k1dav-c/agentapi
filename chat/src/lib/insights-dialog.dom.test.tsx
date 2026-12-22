import {afterEach, describe, expect, test} from "bun:test";
import {act} from "react";
import {withDOM} from "@/test/dom";
import {recordInsights} from "@/test/insights";
import {renderHook} from "@/test/render";
import {ApiError} from "./http";
import {useDialogFunnel, type InsightsDialog} from "./insights-dialog";

withDOM();

let unmount: (() => Promise<void>) | undefined;
let insights: ReturnType<typeof recordInsights>;
afterEach(async () => {
  await unmount?.();
  unmount = undefined;
  insights?.stop();
});

async function funnel(open: boolean) {
  insights = recordInsights();
  const hook = await renderHook(({dialog, open}: {dialog: InsightsDialog; open: boolean}) => useDialogFunnel(dialog, open), {dialog: "add_account", open});
  unmount = hook.unmount;
  return {hook: hook.result, setOpen: (next: boolean) => hook.rerender({dialog: "add_account", open: next})};
}

const opened = {name: "dialog.open", variant: "add_account"};
const ended = (result: string, error?: string) => ({name: "dialog.end", variant: "add_account", result, ...(error ? {error} : {})});

describe("useDialogFunnel", () => {
  test("an opening that does its job ends done, once", async () => {
    const {hook, setOpen} = await funnel(true);
    act(() => hook.current.done());
    act(() => hook.current.done());
    act(() => hook.current.failed(new Error("late")));
    await setOpen(false);
    expect(await insights.events()).toEqual([opened, ended("done")]);
  });

  test("closed without done or failed, it ends cancelled", async () => {
    const {setOpen} = await funnel(true);
    await setOpen(false);
    expect(await insights.events()).toEqual([opened, ended("cancel")]);
  });

  test("a failure ends it with its code", async () => {
    const {hook, setOpen} = await funnel(true);
    act(() => hook.current.failed(new ApiError("refused", 409)));
    await setOpen(false);
    expect(await insights.events()).toEqual([opened, ended("error", "conflict")]);
  });

  test("each opening is counted; nothing while closed; going away open cancels", async () => {
    const {hook, setOpen} = await funnel(false);
    act(() => hook.current.done());
    expect(await insights.events()).toEqual([]);
    await setOpen(true);
    act(() => hook.current.done());
    await setOpen(false);
    await setOpen(true);
    await unmount!();
    unmount = undefined;
    expect(await insights.events()).toEqual([opened, ended("done"), opened, ended("cancel")]);
  });
});
