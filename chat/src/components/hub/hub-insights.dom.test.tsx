import {afterEach, describe, expect, test} from "bun:test";
import {act} from "react";
import {toast, Toaster} from "sonner";
import {withDOM} from "@/test/dom";
import {json, restoreFetch, routeFetch} from "@/test/fetch";
import {click, mount, renderHook} from "@/test/render";
import {hubInstance} from "@/lib/hub-fixtures";
import {AgentChips, StatusChips} from "./filter-chips";
import {ErrorToastInsights} from "./error-insights";
import {recordInsights} from "./insights-recorder";
import {useHubActions} from "./use-hub-actions";

withDOM();

let recording: ReturnType<typeof recordInsights>;
afterEach(() => {
  restoreFetch();
  recording?.stop();
  document.body.innerHTML = "";
});

const counts = {all: 3, "needs-you": 1, working: 1, unread: 0, offline: 1};

describe("the hub page's insights", () => {
  test("the filter chips record the filter picked", async () => {
    recording = recordInsights();
    const chips = await mount(
      <>
        <StatusChips filter="working" counts={counts} onChange={() => {}} />
        <AgentChips agents={["claude", "codex"]} picked={new Set()} counts={{claude: 2, codex: 1, pi: 0, agy: 0, other: 0} as never} onChange={() => {}} />
      </>,
    );
    const buttons = [...chips.container.querySelectorAll("button")];
    await click(buttons.find((b) => b.textContent?.startsWith("Need you")));
    // The chip on again shows all.
    await click(buttons.find((b) => b.textContent?.startsWith("Working")));
    await click(buttons.find((b) => b.textContent?.startsWith("Codex")));
    expect(await recording.events()).toEqual([
      {name: "hub.filter", variant: "needs-you"},
      {name: "hub.filter", variant: "all"},
      {name: "hub.filter", variant: "agent"},
    ]);
    await chips.unmount();
  });

  test("pin and group are recorded, and a refusal's toast is an error.shown with its code", async () => {
    routeFetch({"PATCH /hub/api/instances/a": () => json({error: "the hub is stopping"}, 503)});
    const toaster = await mount(
      <>
        <Toaster />
        <ErrorToastInsights />
      </>,
    );
    // A toast an earlier test left shows before the tracker starts.
    await act(async () => new Promise((resolve) => setTimeout(resolve, 20)));
    recording = recordInsights();
    const hook = await renderHook(() => useHubActions("/hub", new Map([["a", hubInstance("a")]])), undefined);
    await act(async () => {
      await hook.result.current.setPinned("a", true);
      await hook.result.current.setGroup("a", "");
    });
    // The toasts' watcher hears of them after a tick.
    await act(async () => new Promise((resolve) => setTimeout(resolve, 20)));
    expect(await recording.events()).toEqual([
      {name: "hub.pin", variant: "pin"},
      {name: "hub.group", variant: "clear"},
      {name: "error.shown", variant: "toast", error: "server"},
      {name: "error.shown", variant: "toast", error: "server"},
    ]);
    toast.dismiss();
    await hook.unmount();
    await toaster.unmount();
  });
});
