import {describe, expect, test} from "bun:test";
import {canvasRatio, clampScale, currentPage, fitWidthScale, MAX_CANVAS_PIXELS, MAX_PDF_SCALE, MIN_PDF_SCALE, zoomedScale} from "./pdf";

describe("fitWidthScale", () => {
  test("fills the width less the padding", () => {
    expect(fitWidthScale(644, 612)).toBeCloseTo(1);
    expect(fitWidthScale(1256, 612)).toBeCloseTo(2);
  });
  test("stays within the zoom's bounds", () => {
    expect(fitWidthScale(40, 612)).toBe(MIN_PDF_SCALE);
    expect(fitWidthScale(100_000, 612)).toBe(MAX_PDF_SCALE);
  });
  test("1 before the panel or the page has a size", () => {
    expect(fitWidthScale(0, 612)).toBe(1);
    expect(fitWidthScale(800, 0)).toBe(1);
  });
});

describe("zoomedScale", () => {
  test("steps by a quarter and back", () => {
    expect(zoomedScale(1, true)).toBeCloseTo(1.25);
    expect(zoomedScale(1.25, false)).toBeCloseTo(1);
  });
  test("stops at the bounds", () => {
    expect(zoomedScale(MAX_PDF_SCALE, true)).toBe(MAX_PDF_SCALE);
    expect(zoomedScale(MIN_PDF_SCALE, false)).toBe(MIN_PDF_SCALE);
    expect(clampScale(Number.NaN)).toBeNaN();
  });
});

describe("canvasRatio", () => {
  test("the screen's ratio for a page that fits", () => {
    expect(canvasRatio(612, 792, 2)).toBe(2);
    expect(canvasRatio(612, 792, 0)).toBe(1);
  });
  test("fewer pixels for a page past the limit", () => {
    const ratio = canvasRatio(3000, 4000, 3);
    expect(ratio).toBeLessThan(3);
    expect(3000 * ratio * 4000 * ratio).toBeLessThanOrEqual(MAX_CANVAS_PIXELS + 1);
  });
});

describe("currentPage", () => {
  const tops = [0, 800, 1600, 2400];
  test("the page under the middle of the view", () => {
    expect(currentPage(tops, 0, 600)).toBe(1);
    expect(currentPage(tops, 600, 600)).toBe(2);
    expect(currentPage(tops, 2300, 600)).toBe(4);
  });
  test("1 without pages", () => {
    expect(currentPage([], 100, 600)).toBe(1);
  });
});
