import {afterEach, describe, expect, mock, test} from "bun:test";
import React from "react";
import {withDOM} from "@/test/dom";
import {json, restoreFetch, routeFetch} from "@/test/fetch";
import {click, mount, settle} from "@/test/render";
import {insightsBody} from "@/lib/hub-fixtures";
import {recordInsights} from "./insights-recorder";
import {InsightsSettings} from "./insights-settings";
import {HubSettings} from "./settings";

withDOM();

// Radix's dialogs show only with React's layout effect (see
// issues-view.dom.test.tsx).
mock.module("@radix-ui/react-use-layout-effect", () => ({useLayoutEffect: React.useLayoutEffect}));

let recording: ReturnType<typeof recordInsights> | undefined;
afterEach(() => {
  restoreFetch();
  recording?.stop();
  recording = undefined;
  document.body.innerHTML = "";
});

const toggle = () => document.querySelector<HTMLButtonElement>('[role="switch"]');

describe("the settings' Insights section", () => {
  test("the switch puts the change to the hub and says what it answered", async () => {
    const calls = routeFetch({"PUT /hub/api/insights/settings": (call) => json({...JSON.parse(String(call.init.body)), time: "2026-12-21T00:00:00Z"})});
    const changed: boolean[] = [];
    const section = await mount(<InsightsSettings root="/hub" enabled={true} onChanged={(enabled) => changed.push(enabled)} />);
    expect(toggle()?.getAttribute("aria-checked")).toBe("true");
    expect(section.container.textContent).toContain("Who you are, prompts, messages, file names, paths, repositories, titles, addresses or tokens");
    expect(section.container.textContent).toContain("On this hub only, for 90 days");
    await click(toggle());
    await settle();
    expect(calls).toHaveLength(1);
    expect(JSON.parse(String(calls[0].init.body))).toEqual({enabled: false});
    expect(changed).toEqual([false]);
    await section.unmount();
  });

  test("without the stream's word it reads the summary, and says a refusal", async () => {
    routeFetch({
      "GET /hub/api/insights": () => json(insightsBody({enabled: false})),
      "PUT /hub/api/insights/settings": () => json({error: "no database"}, 503),
    });
    const section = await mount(<InsightsSettings root="/hub" enabled={undefined} />);
    await settle();
    expect(toggle()?.getAttribute("aria-checked")).toBe("false");
    await click(toggle());
    await settle();
    expect(section.container.querySelector('[role="alert"]')?.textContent).toBe("no database");
    await section.unmount();
  });

  test("the dialog's Insights tab is tracked with the dialog's funnel", async () => {
    recording = recordInsights();
    routeFetch({"PUT /hub/api/insights/settings": () => json({enabled: false})});
    const changed: boolean[] = [];
    const dialog = await mount(
      <HubSettings root="/hub" section="insights" onClose={() => {}} favorites={[]} onFavoritesSaved={() => {}} insights={true} onInsightsChanged={(e) => changed.push(e)} />,
    );
    await settle();
    expect(document.querySelector('[role="tab"][aria-selected="true"]')?.textContent).toBe("Insights");
    await click(toggle());
    await settle();
    expect(changed).toEqual([false]);
    expect(await recording.events()).toEqual([
      {name: "dialog.open", variant: "hub_settings"},
      {name: "hub.settings_tab", variant: "insights"},
      {name: "dialog.end", variant: "hub_settings", result: "done"},
    ]);
    await dialog.unmount();
  });
});
