import {afterEach, describe, expect, test} from "bun:test";
import {act} from "react";
import {withDOM} from "@/test/dom";
import {json, restoreFetch, routeFetch} from "@/test/fetch";
import {button, click, mount, settle} from "@/test/render";
import {emptyYear, fullYear, partialYear} from "@/test/wrapped";
import {defaultWrappedYear} from "@/lib/hub-wrapped";
import {ActivityCard} from "./activity-card";
import {WrappedCard} from "./wrapped-card";
import {Dialog} from "@/components/ui/dialog";
import {WrappedPanel} from "./wrapped-dialog";

withDOM();

afterEach(() => {
  restoreFetch();
  localStorage.clear();
});

const text = (element: Element) => element.textContent ?? "";

describe("the year in review's card", () => {
  test("a whole year: every block, no since badge", async () => {
    const wrapped = fullYear();
    const card = await mount(<WrappedCard wrapped={wrapped} host="hub.example" />);
    const content = text(card.container);
    expect(content).toContain("My 2025");
    expect(content).toContain("4 agents · 12 projects");
    expect(content).not.toContain("Since");
    for (const label of ["Work", "Streak", "Best month", "Best day", "Spend", "Agents", "Top projects", "Issues → PRs", "Power level"]) expect(content).toContain(label);
    expect(content).toContain("Claude Code");
    expect(content).toContain("checkout-api");
    expect(content).not.toContain("mobile-app");
    expect(content).toContain("97 merged");
    expect(content).toContain("hub.example");
    expect(content).toContain("Tendyard");
    // A cell a day of 2025, in 53 weeks.
    expect(card.container.querySelectorAll("[data-level]")).toHaveLength(365);
    expect(card.container.querySelector('[role="img"]')?.getAttribute("aria-label")).toStartWith("2025: ");
    await card.unmount();
  });

  test("a partial year says since when, and since when the breakdown is; no dispatch, no Issues block", async () => {
    const card = await mount(<WrappedCard wrapped={partialYear()} host="hub.example" />);
    const content = text(card.container);
    expect(content).toContain("Since Nov 3");
    expect(content).toContain("Breakdown since Dec 1");
    expect(content).not.toContain("Issues → PRs");
    expect(card.container.querySelectorAll('[data-level="outside"]').length).toBeGreaterThan(300);
    await card.unmount();
  });

  test("an empty hub says so instead of zeros", async () => {
    const card = await mount(<WrappedCard wrapped={emptyYear()} host="hub.example" />);
    const content = text(card.container);
    expect(content).toContain("Nothing counted yet");
    expect(content).toContain("Seedling");
    expect(content).not.toContain("Agents");
    expect(content).not.toContain("Best month");
    await card.unmount();
  });
});

describe("the year in review's dialog", () => {
  test("the Activity card opens it on this year, read in the browser's time zone, then the year before", async () => {
    const year = defaultWrappedYear(new Date());
    const calls = routeFetch({
      "/hub/api/activity": () => json({days: [], since: "2026-11-03", time_zone: "UTC"}),
      // This year's, and the year before's (another year, so the switch's
      // keys differ).
      "/hub/api/wrapped": (call) => json(new URL(call.url, "http://hub.test").searchParams.get("year") === String(year) ? partialYear() : fullYear()),
    });
    const card = await mount(<ActivityCard root="/hub" />);
    await settle();
    expect(calls.some((call) => call.url.includes("/api/wrapped"))).toBe(false);
    await click(button(card.container, `Your ${year}`));
    // The dialog's module loads first.
    for (let i = 0; i < 50 && calls.filter((call) => call.url.includes("/api/wrapped")).length < 2; i++) await act(() => new Promise((resolve) => setTimeout(resolve, 10)));
    const asked = calls.filter((call) => call.url.includes("/api/wrapped")).map((call) => new URL(call.url, "http://hub.test").searchParams);
    expect(asked.map((params) => params.get("year"))).toEqual([String(year), String(year - 1)]);
    expect(asked[0].get("tz")).toBe(Intl.DateTimeFormat().resolvedOptions().timeZone);
    await card.unmount();
  });

  // The dialog's frame is Radix's, which these tests don't draw (see
  // @/test/dom): its content is checked inside its root.
  const panel = (props: React.ComponentProps<typeof WrappedPanel>) => (
    <Dialog open>
      <WrappedPanel {...props} />
    </Dialog>
  );

  test("the card for the year, ready to download; no switch without a year before", async () => {
    const shown = await mount(panel({year: 2026, loaded: {wrapped: partialYear()}}));
    expect(text(shown.container.querySelector("[data-wrapped-card]")!)).toContain("My 2026");
    expect(button(shown.container, "Download PNG")?.disabled).toBe(false);
    expect(shown.container.querySelector('[role="radiogroup"]')).toBeNull();
    await shown.unmount();
  });

  test("a year before with work adds a switch to it", async () => {
    const shown = await mount(panel({year: 2026, loaded: {wrapped: partialYear()}, before: fullYear()}));
    const years = [...shown.container.querySelectorAll('[role="radiogroup"][aria-label="Year"] [role="radio"]')];
    expect(years.map(text)).toEqual(["2025", "2026"]);
    await click(years[0]);
    expect(text(shown.container.querySelector("[data-wrapped-card]")!)).toContain("My 2025");
    expect(text(shown.container)).toContain("Your 2025");
    await shown.unmount();
  });

  test("while it reads, and when the hub refuses", async () => {
    const reading = await mount(panel({year: 2026, loaded: {}}));
    expect(text(reading.container)).toContain("Adding up the year…");
    expect(button(reading.container, "Download PNG")?.disabled).toBe(true);
    await reading.unmount();
    const refused = await mount(panel({year: 2026, loaded: {error: "nope"}}));
    expect(text(refused.container.querySelector('[role="alert"]')!)).toBe("Couldn't read the year: nope");
    await refused.unmount();
  });
});
