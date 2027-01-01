import {afterEach, describe, expect, test} from "bun:test";
import {act} from "react";
import {withDOM} from "@/test/dom";
import {json, restoreFetch, routeFetch} from "@/test/fetch";
import {click, key, mount, settle} from "@/test/render";
import type {ActivityDay} from "@/lib/hub-activity";
import {renderToStaticMarkup} from "react-dom/server";
import type {HubInstance} from "@/lib/hub";
import {hubInstance} from "@/lib/hub-fixtures";
import {FixedHubClock} from "./clock";
import {WorkCard} from "./work-card";

withDOM();

afterEach(() => {
  restoreFetch();
  localStorage.clear();
});

const day = (date: string, work: number, usd: number, tokens: number): ActivityDay => ({
  date,
  work_seconds: work,
  usd,
  tokens: {input: tokens, output: 0, cache_read: 0, cache_write: 0, total: tokens},
});

// A year to Tuesday 2026-11-10, kept since the 3rd: the 9th busy in work,
// the 10th in tokens and spend.
function year(): ActivityDay[] {
  const end = Date.parse("2026-11-10T00:00:00Z");
  return Array.from({length: 371}, (_, i) => {
    const date = new Date(end - (370 - i) * 86_400_000).toISOString().slice(0, 10);
    if (date === "2026-11-09") return day(date, 7200, 1, 1000);
    if (date === "2026-11-10") return day(date, 330, 20, 2_000_000);
    if (date >= "2026-11-03") return day(date, 60 * (Number(date.slice(8)) - 2), 0.5, 100);
    return day(date, 0, 0, 0);
  });
}

describe("the Work card's year", () => {
  test("reads the activity in the browser's time zone and shades by the measure picked, kept in the browser", async () => {
    const calls = routeFetch({"/hub/api/activity": () => json({days: year(), since: "2026-11-03", time_zone: "UTC"})});
    const card = await mount(<WorkCard root="/hub" instances={[]} onOpen={() => {}} />);
    await settle();
    expect(calls).toHaveLength(1);
    expect(new URL(calls[0].url, "http://hub.test").searchParams.get("tz")).toBe(Intl.DateTimeFormat().resolvedOptions().timeZone);

    const cell = (date: string) => card.container.querySelector<HTMLElement>(`[aria-label^="${new Date(`${date}T00:00:00Z`).toLocaleDateString("en-US", {weekday: "short", month: "short", day: "numeric", year: "numeric", timeZone: "UTC"})}"]`)!;
    expect(card.container.querySelectorAll('[role="gridcell"]')).toHaveLength(52 * 7 + 3);
    expect(cell("2026-11-09").dataset.level).toBe("4");
    expect(cell("2026-11-10").dataset.level).toBe("3");
    expect(cell("2026-11-02").dataset.level).toBe("none");
    expect(cell("2026-11-10").getAttribute("aria-label")).toBe("Tue, Nov 10, 2026: worked 5m, 2M tokens, $20.00");

    await click([...card.container.querySelectorAll('[role="radio"]')].find((b) => b.textContent === "Spend"));
    expect(cell("2026-11-10").dataset.level).toBe("4");
    expect(localStorage.getItem("agentapi.hub.activity-metric")).toBe("spend");

    // One tab stop, today's; the arrows move it a day or a week.
    const today = cell("2026-11-10");
    expect(today.tabIndex).toBe(0);
    await act(async () => today.focus());
    expect(card.container.querySelector('[role="tooltip"]')?.textContent).toContain("Tue, Nov 10, 2026");
    expect(card.container.querySelector('[role="tooltip"]')?.textContent).toContain("Spend$20.00");
    await key("ArrowUp");
    expect(document.activeElement).toBe(cell("2026-11-09"));
    await key("ArrowLeft");
    expect(document.activeElement).toBe(cell("2026-11-02"));
    expect(card.container.querySelector('[role="tooltip"]')?.textContent).toContain("Before the hub kept its activity");
    await card.unmount();
  });

  test("folded, it shows its title and the week's figure only", async () => {
    routeFetch({"/hub/api/activity": () => json({days: year(), since: "2026-11-03", time_zone: "UTC"})});
    let folded = true;
    const card = await mount(<WorkCard root="/hub" instances={[]} onOpen={() => {}} fold={{folded, onToggle: () => (folded = !folded)}} />);
    await settle();
    expect(card.container.querySelector('[role="grid"]')).toBeNull();
    expect(card.container.textContent).toContain("0m in 7 days");
    const toggle = card.container.querySelector("button[aria-expanded]")!;
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    await click(toggle);
    expect(folded).toBe(false);
    await card.unmount();
  });
});

const on = (id: string, hostname: string, overrides: Partial<HubInstance> = {}): HubInstance => hubInstance(id, {server_id: "s", hostname, ...overrides});
const text = (html: string) => html.replace(/<[^>]+>/g, " ").replace(/\s+/g, " ");

describe("the Work card's figures", () => {
  const now = Date.parse("2026-11-03T12:00:00Z");
  const view = (instances: HubInstance[]) => (
    <FixedHubClock now={now}>
      <WorkCard root="/hub" instances={instances} onOpen={() => {}} />
    </FixedHubClock>
  );
  const pick = (container: HTMLElement, split: string) => click([...container.querySelectorAll('[aria-label="Work by"] [role="radio"]')].find((b) => b.textContent === split));
  const worked = (day: number, week: number) => ({work: {last_24h_seconds: day, last_7d_seconds: week}});

  test("totals, and who worked the most by agent, machine and group, with the span going on", async () => {
    routeFetch({"/hub/api/activity": () => json({code: "not_found", message: "no database"}, 404)});
    const card = await mount(
      view([
        on("a", "dev-1", {name: "checkout-api", group: "Client work", ...worked(1800, 4 * 3600)}),
        on("b", "dev-2", {name: "billing", state: "working", work: {last_24h_seconds: 0, last_7d_seconds: 3600, working_since: "2026-11-03T11:00:00Z"}}),
        on("c", "dev-3", {name: "docs", connection: "stopped", state: "stopped", group: "Client work", ...worked(0, 600)}),
        on("d", "dev-4", {name: "older hub"}),
      ]),
    );
    await settle();
    const shown = () => text(card.container.innerHTML);
    expect(shown()).toContain("24 hours 1.5h 7 days 6.1h 3 of 4 agents worked this week");
    expect(shown()).toContain("Couldn't read the activity: no database");
    expect(shown()).toContain("Worked the most this week 24 hours 7 days checkout-api dev-1 30m 4h billing dev-2 1h 2h docs dev-3 0m 10m");
    await pick(card.container, "Group");
    expect(shown()).toContain("By group 24 hours 7 days Client work 30m 4.1h Ungrouped 1h 2h");
    await pick(card.container, "Machine");
    expect(shown()).toContain("By machine 24 hours 7 days dev-1 30m 4h dev-2 1h 2h dev-3 0m 10m");
    await card.unmount();
  });

  test("nothing without work time until the year comes, and nothing to split by on one machine without groups", () => {
    expect(renderToStaticMarkup(view([on("a", "dev-1")]))).toBe("");
    expect(renderToStaticMarkup(view([on("a", "dev-1", worked(60, 60)), on("b", "dev-1", worked(60, 60))]))).not.toContain("Work by");
  });

  test("the machines past the eighth add up in one", async () => {
    routeFetch({"/hub/api/activity": () => json({code: "not_found", message: "no database"}, 404)});
    const card = await mount(view(Array.from({length: 10}, (_, i) => on(`m${i}`, `dev-${i}`, worked(0, (10 - i) * 3600)))));
    await pick(card.container, "Machine");
    const shown = text(card.container.innerHTML);
    expect(shown).toContain("dev-6 0m 4h Other 3 machines 0m 6h");
    expect(shown).not.toContain("dev-7 ");
    await card.unmount();
  });
});
