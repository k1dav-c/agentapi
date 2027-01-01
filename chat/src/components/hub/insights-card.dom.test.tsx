import {afterEach, describe, expect, test} from "bun:test";
import {withDOM} from "@/test/dom";
import {json, restoreFetch, routeFetch} from "@/test/fetch";
import {button, click, mount, settle} from "@/test/render";
import {insightsBody} from "@/lib/hub-fixtures";
import {recordInsights} from "./insights-recorder";
import {MaintenanceCard} from "./maintenance-card";

withDOM();

let recording: ReturnType<typeof recordInsights> | undefined;
afterEach(() => {
  restoreFetch();
  localStorage.clear();
  recording?.stop();
  recording = undefined;
});

describe("the Insights of the Maintenance card", () => {
  test("shows the range's features, the unused ones, funnels, waits, errors and friction", async () => {
    const calls = routeFetch({"/hub/api/insights": (call) => json(insightsBody({range: new URL(call.url, "http://hub.test").searchParams.get("range") as "30d"}))});
    const card = await mount(<MaintenanceCard root="/hub" instances={[]} hubVersion="8.0.0" onOpen={() => {}} />);
    await settle();
    expect(calls[0].url).toBe("/hub/api/insights?range=30d");
    const text = card.container.textContent ?? "";
    expect(text).toContain("Events120");
    expect(text).toContain("Phone · desktop25% · 75%");
    expect(text).toContain("Chat in the hub · on its own75% · 25%");
    const features = [...card.container.querySelectorAll("[data-insights-feature]")].map((li) => li.getAttribute("data-insights-feature"));
    expect(features).toEqual(["composer.send", "hub.open_agent", "file.open"]);
    expect(card.container.querySelector('[data-insights-feature="composer.send"]')?.textContent).toContain("Send a message");
    expect(card.container.querySelector('[aria-label="Features never used"]')?.textContent).toBe("Paste into the terminal");
    expect(card.container.querySelector('[data-insights-funnel="hub_add_instance"]')?.textContent).toBe("Add an agent4211");
    expect(card.container.querySelector('[data-insights-wait="approval all"]')?.textContent).toBe("ApprovalsAll8 s2.5 min9");
    expect(card.container.querySelector('[data-insights-wait="approval phone"]')?.textContent).toBe("Phone45 s10 min3");
    expect(card.container.querySelector('[aria-label="Top errors"]')?.textContent).toBe("Error shownhub · toast · no answer×3Close a dialogchat · Add account · refused×1");
    expect(card.container.querySelector('[aria-label="Friction"]')?.textContent).toBe("Usage limit stop×2Agent CLI updateinstall failed×1");
    expect(card.container.querySelector("[data-insights-off]")).toBeNull();
    await card.unmount();
  });

  test("a range picked reads again, is kept, and is tracked", async () => {
    recording = recordInsights();
    const calls = routeFetch({"/hub/api/insights": () => json(insightsBody())});
    const card = await mount(<MaintenanceCard root="/hub" instances={[]} hubVersion="8.0.0" onOpen={() => {}} />);
    await settle();
    await click([...card.container.querySelectorAll('[role="radio"]')].find((b) => b.textContent === "7 d"));
    await settle();
    expect(calls.at(-1)?.url).toBe("/hub/api/insights?range=7d");
    expect(localStorage.getItem("agentapi.hub.insights-range")).toBe("7d");
    expect(await recording.events()).toEqual([{name: "hub.insights_range", variant: "7d"}]);
    await card.unmount();
  });

  test("off, it says so and points to the settings", async () => {
    routeFetch({"/hub/api/insights": () => json(insightsBody({enabled: false, total: 0, features: [], funnels: [], waits: [], errors: [], friction: []}))});
    let opened = 0;
    const card = await mount(<MaintenanceCard root="/hub" instances={[]} hubVersion="8.0.0" onOpen={() => {}} onInsightsSettings={() => opened++} />);
    await settle();
    expect(card.container.querySelector("[data-insights-off]")?.textContent).toContain("Insights are off");
    await click(button(card.container, "Turn them on in Settings"));
    expect(opened).toBe(1);
    await card.unmount();
  });

  test("Export CSV downloads the range", async () => {
    const calls = routeFetch({
      "/hub/api/insights": (call) =>
        call.url.includes("format=csv")
          ? new Response("date,event\n", {headers: {"Content-Disposition": 'attachment; filename="tendyard-insights.csv"'}})
          : json(insightsBody()),
    });
    const clicked: string[] = [];
    const realClick = HTMLAnchorElement.prototype.click;
    HTMLAnchorElement.prototype.click = function (this: HTMLAnchorElement) {
      clicked.push(this.download);
    };
    try {
      const card = await mount(<MaintenanceCard root="/hub" instances={[]} hubVersion="8.0.0" onOpen={() => {}} />);
      await settle();
      await click(card.container.querySelector("[data-insights-csv]"));
      await settle();
      expect(calls.some((c) => c.url === "/hub/api/insights?range=30d&format=csv")).toBe(true);
      expect(clicked).toEqual(["tendyard-insights.csv"]);
      await card.unmount();
    } finally {
      HTMLAnchorElement.prototype.click = realClick;
    }
  });

  test("says why when the hub can't answer", async () => {
    routeFetch({"/hub/api/insights": () => json({error: "no database"}, 500)});
    const card = await mount(<MaintenanceCard root="/hub" instances={[]} hubVersion="8.0.0" onOpen={() => {}} />);
    await settle();
    expect(card.container.textContent).toContain("Couldn't read the insights: no database");
    await card.unmount();
  });
});
