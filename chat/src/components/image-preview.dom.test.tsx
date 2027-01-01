import {describe, expect, mock, test} from "bun:test";
import {act, useLayoutEffect} from "react";
import {withDOM} from "@/test/dom";
import {button, click, mount} from "@/test/render";

mock.module("@radix-ui/react-use-layout-effect", () => ({useLayoutEffect}));
const {ImageThumb} = await import("./image-preview");

withDOM();

// The preview of a photo of 4000 × 3000 in a box of 824 × 624, which
// happy-dom doesn't lay out.
async function preview() {
  const proto = window.HTMLElement.prototype;
  Object.defineProperty(proto, "clientWidth", {configurable: true, get: () => 824});
  Object.defineProperty(proto, "clientHeight", {configurable: true, get: () => 624});
  const {container} = await mount(<ImageThumb src="/photo.png" name="photo.png" />);
  await click(button(container, "Open photo.png"));
  const body = document.body;
  const box = body.querySelector<HTMLElement>("[data-zoom-image]")!;
  const image = box.querySelector<HTMLImageElement>("img")!;
  Object.defineProperties(image, {naturalWidth: {value: 4000}, naturalHeight: {value: 3000}});
  await act(async () => void image.dispatchEvent(new window.Event("load")));
  const fire = (event: Event) => act(async () => void box.dispatchEvent(event));
  return {body, box, image, fire};
}

describe("an image's preview", () => {
  test("opens fitted, and the buttons and keys zoom it", async () => {
    const {body, box, image, fire} = await preview();
    expect(image.style.width).toBe("800px");
    expect(button(body, "Zoom out")?.disabled).toBe(true);
    await click(button(body, "Zoom in"));
    expect(box.dataset.zoomImage).toBe("zoomed");
    expect(image.style.width).toBe("1200px");
    await fire(new window.KeyboardEvent("keydown", {key: "+", bubbles: true}));
    expect(image.style.width).toBe("1800px");
    await click(button(body, "Fit to window"));
    expect(image.style.width).toBe("800px");
  });

  test("the wheel zooms with Ctrl, and a double click goes closer and back", async () => {
    const {image, fire, box} = await preview();
    // happy-dom's wheel has no modifier keys of its own.
    const wheel = ({ctrlKey = false}) =>
      Object.assign(new window.WheelEvent("wheel", {bubbles: true, cancelable: true, deltaY: -50}), {ctrlKey}) as unknown as Event;
    await fire(wheel({}));
    expect(image.style.width).toBe("800px");
    const zoom = wheel({ctrlKey: true});
    await fire(zoom);
    expect(zoom.defaultPrevented).toBe(true);
    expect(parseFloat(image.style.width)).toBeCloseTo(800 * Math.exp(0.5), 0);
    const tap = () => fire(new window.MouseEvent("click", {bubbles: true, clientX: 200, clientY: 100}) as unknown as Event);
    await tap();
    await tap();
    expect(box.dataset.zoomImage).toBe("fit");
    await tap();
    await tap();
    expect(image.style.width).toBe("3200px");
  });
});
