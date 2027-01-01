import {afterEach, describe, expect, test} from "bun:test";
import {act} from "react";
import {withDOM} from "@/test/dom";
import {json, restoreFetch, routeFetch} from "@/test/fetch";
import {button, click, mount, settle} from "@/test/render";
import {emptyYear, fullYear, partialYear} from "@/test/wrapped";
import {defaultWrappedYear} from "@/lib/hub-wrapped";
import {FixedHubClock} from "./clock";
import {WorkCard} from "./work-card";
import {WrappedCard} from "./wrapped-card";
import {Dialog} from "@/components/ui/dialog";
import {WrappedPanel} from "./wrapped-dialog";
import {MAX_STONES} from "./wrapped-story";

withDOM();

afterEach(() => {
  restoreFetch();
  localStorage.clear();
});

const text = (element: Element) => element.textContent ?? "";

describe("the year in review's card", () => {
  test("a whole year: every figure and bed, no since", async () => {
    const wrapped = fullYear();
    const card = await mount(<WrappedCard wrapped={wrapped} host="hub.example" />);
    const content = text(card.container);
    expect(content).toContain("My 2025");
    expect(content).toContain("4 agents · 12 projects");
    expect(content).not.toContain("since");
    for (const label of ["hours in the yard", "Fullest month", "Longest streak", "tokens"]) expect(content).toContain(label);
    expect(content).toContain("Claude Code");
    expect(content).toContain("checkout-api");
    expect(content).not.toContain("mobile-app");
    expect(content).toContain("hub.example");
    expect(content).toContain("Tendyard");
    expect(card.container.querySelectorAll("[data-bed]")).toHaveLength(12);
    expect(card.container.querySelector('[data-growth="5"]')).not.toBeNull();
    expect(card.container.querySelector('[role="img"]')?.getAttribute("aria-label")).toStartWith("2025: ");
    await card.unmount();
  });

  test("a partial year says since when, and how much of it the breakdown is of", async () => {
    const card = await mount(<WrappedCard wrapped={partialYear()} host="hub.example" />);
    const content = text(card.container);
    expect(content).toContain("since Nov 3");
    expect(content).toContain("with an agent on record");
    expect(card.container.querySelectorAll('[data-growth="closed"]')).toHaveLength(10);
    await card.unmount();
  });

  test("an empty hub says so instead of zeros", async () => {
    const card = await mount(<WrappedCard wrapped={emptyYear()} host="hub.example" />);
    const content = text(card.container);
    expect(content).toContain("Nothing counted yet");
    expect(content).toContain("Seedling");
    expect(content).not.toContain("Fullest month");
    await card.unmount();
  });
});

describe("the year in review's dialog", () => {
  test("the Work card opens it on this year, read in the browser's time zone, then the year before", async () => {
    const now = new Date(2026, 11, 20);
    const year = defaultWrappedYear(now);
    const calls = routeFetch({
      "/hub/api/activity": () => json({days: [], since: "2026-11-03", time_zone: "UTC"}),
      // This year's, and the year before's (another year, so the switch's
      // keys differ).
      "/hub/api/wrapped": (call) => json(new URL(call.url, "http://hub.test").searchParams.get("year") === String(year) ? partialYear() : fullYear()),
    });
    const card = await mount(
      <FixedHubClock now={now.getTime()}>
        <WorkCard root="/hub" instances={[]} onOpen={() => {}} />
      </FixedHubClock>,
    );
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
    await click(button(shown.container, "Skip"));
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
    await click(button(shown.container, "Skip"));
    expect(text(shown.container.querySelector("[data-wrapped-card]")!)).toContain("My 2025");
    expect(text(shown.container)).toContain("Your 2025");
    await shown.unmount();
  });

  test("the story turns with its buttons, the arrow keys, a click and a swipe, and ends on the card", async () => {
    const shown = await mount(panel({year: 2025, loaded: {wrapped: fullYear()}}));
    const page = () => shown.container.querySelector("[data-story-page]")?.getAttribute("data-story-page") ?? "card";
    const story = shown.container.querySelector<HTMLElement>('[aria-roledescription="story"]')!;
    expect(page()).toBe("total");
    expect(story.getAttribute("aria-label")).toBe("Page 1 of 6");
    expect(button(shown.container, "Download PNG")).toBeUndefined();
    await click(button(shown.container, "Next"));
    expect(page()).toBe("month");
    const press = (key: string) => act(async () => void story.dispatchEvent(new KeyboardEvent("keydown", {key, bubbles: true})));
    await press("ArrowRight");
    expect(page()).toBe("streak");
    // A stone a day.
    expect(shown.container.querySelectorAll("[data-stone]")).toHaveLength(Math.min(MAX_STONES, fullYear().longest_streak.days));
    await press("ArrowLeft");
    expect(page()).toBe("month");
    await press("End");
    expect(page()).toBe("card");
    expect(button(shown.container, "Download PNG")).toBeDefined();
    await press("Home");
    expect(page()).toBe("total");
    await click(story);
    expect(page()).toBe("month");
    const swipe = (x: number, y = 0) =>
      act(async () => {
        story.dispatchEvent(Object.assign(new Event("touchstart", {bubbles: true}), {touches: [{clientX: 200, clientY: 300}]}));
        story.dispatchEvent(Object.assign(new Event("touchend", {bubbles: true}), {changedTouches: [{clientX: 200 + x, clientY: 300 + y}]}));
      });
    await swipe(-80);
    expect(page()).toBe("streak");
    await swipe(80);
    expect(page()).toBe("month");
    // Too short, and a scroll down.
    await swipe(-20);
    await swipe(-60, 200);
    expect(page()).toBe("month");
    await shown.unmount();
  });

  test("outside December and January the year in review is in a menu", async () => {
    routeFetch({"/hub/api/activity": () => json({days: [{date: "2026-06-01", work_seconds: 7200, tokens: {input: 0, output: 0, cache_write: 0, cache_read: 0, total: 0}, usd: 0}], since: "2026-06-01", time_zone: "UTC"})});
    const card = await mount(
      <FixedHubClock now={new Date(2026, 5, 20).getTime()}>
        <WorkCard root="/hub" instances={[]} onOpen={() => {}} />
      </FixedHubClock>,
    );
    await settle();
    expect(button(card.container, "Your 2026")).toBeUndefined();
    expect(card.container.querySelector('[aria-label="More about the work"]')).not.toBeNull();
    expect(text(card.container)).toContain("Busiest month June 2h");
    expect(text(card.container)).toContain("Longest streak 1 day");
    await card.unmount();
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
