import {describe, expect, test} from "bun:test";
import {closerScale, fitScale, scrollFor, zoomTo} from "./image-zoom";

const box = {width: 424, height: 324};

describe("image zoom", () => {
  test("fit is as large as the box holds, and never past the image's size", () => {
    expect(fitScale(box, {width: 4000, height: 1000})).toBe(0.1);
    expect(fitScale(box, {width: 1000, height: 3000})).toBe(0.1);
    expect(fitScale(box, {width: 64, height: 64})).toBe(1);
    expect(fitScale(box, {width: 0, height: 0})).toBe(1);
  });

  test("a zoom is fit at the least, and ends at the most", () => {
    expect(zoomTo(0.05, 0.1)).toBe("fit");
    expect(zoomTo(0.1, 0.1)).toBe("fit");
    expect(zoomTo(0.5, 0.1)).toBe(0.5);
    expect(zoomTo(9, 0.1)).toBe(4);
  });

  test("a double click shows more, a photo's own size at the most", () => {
    expect(closerScale(0.1)).toBe(0.4);
    expect(closerScale(0.5)).toBe(1);
    expect(closerScale(1)).toBe(2);
  });

  test("what is under the pointer stays there", () => {
    const image = {width: 4000, height: 3000};
    const point = {x: 300, y: 200};
    const from = 0.1;
    const to = 0.4;
    const scroll = scrollFor(box, image, point, {x: 0, y: 0}, from, to);
    // At fit, 12 px of margin are at each side.
    expect((scroll.x + point.x) / to).toBeCloseTo((point.x - 12) / from);
    expect((scroll.y + point.y) / to).toBeCloseTo((point.y - 12) / from);
    // And back to fit, from the corner: the browser has nowhere to scroll.
    expect(scrollFor(box, image, {x: 0, y: 0}, {x: 0, y: 0}, to, from)).toEqual({x: 12, y: 12});
  });
});
