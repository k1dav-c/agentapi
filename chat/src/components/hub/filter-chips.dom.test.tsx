import {describe, expect, test} from "bun:test";
import {act} from "react";
import {withDOM} from "@/test/dom";
import {mount} from "@/test/render";
import {StatusChips} from "./filter-chips";

withDOM();

const counts = {all: 63, "needs-you": 2, working: 1, unread: 1, offline: 18};

// The row with the sizes of a list narrower than its chips, which happy-dom
// doesn't lay out.
async function row(scrollWidth: number) {
  const {container} = await mount(<StatusChips filter="all" counts={counts} onChange={() => {}} />);
  const element = container.querySelector<HTMLElement>('[role="group"]')!;
  Object.defineProperties(element, {clientWidth: {value: 340}, scrollWidth: {value: scrollWidth}});
  const scrolled = () => act(async () => void element.dispatchEvent(new window.Event("scroll")));
  await scrolled();
  const arrows = () => [...container.querySelectorAll<HTMLElement>("[data-more-chips]")].map((arrow) => arrow.dataset.moreChips);
  const wheel = (init: WheelEventInit) => {
    const event = new window.WheelEvent("wheel", {cancelable: true, bubbles: true, ...init});
    element.dispatchEvent(event);
    return event;
  };
  return {element, scrolled, arrows, wheel};
}

describe("a row of chips wider than the list", () => {
  test("scrolls with a mouse's wheel, with an arrow at each end that has more", async () => {
    const {element, scrolled, arrows, wheel} = await row(500);
    expect(arrows()).toEqual(["right"]);
    expect(wheel({deltaY: 80}).defaultPrevented).toBe(true);
    expect(element.scrollLeft).toBe(80);
    await scrolled();
    expect(arrows()).toEqual(["left", "right"]);
    element.scrollLeft = 160;
    await scrolled();
    expect(arrows()).toEqual(["left"]);
  });

  test("leaves a sideways wheel to the browser, and every wheel when all chips fit", async () => {
    expect((await row(500)).wheel({deltaX: 60, deltaY: 5}).defaultPrevented).toBe(false);
    const fits = await row(340);
    expect(fits.arrows()).toEqual([]);
    expect(fits.wheel({deltaY: 80}).defaultPrevented).toBe(false);
  });
});
