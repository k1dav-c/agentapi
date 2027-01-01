// The zoom of an image's preview (components/zoom-image.tsx): a scale is a
// factor of the image's own size, and "fit" is as large as its box holds,
// never larger than the image is.

export type Size = {width: number; height: number};
export type Point = {x: number; y: number};
export type ImageZoom = number | "fit";

// The room left around an image that fits, in CSS pixels.
const margin = 12;
// What a button, or a turn of the wheel, multiplies the scale by.
export const ZOOM_IN = 1.5;
// The most: 4 times the image's own size.
export const MAX_SCALE = 4;

export function fitScale(box: Size, image: Size): number {
  if (!image.width || !image.height) return 1;
  return Math.min(1, Math.max(1, box.width - 2 * margin) / image.width, Math.max(1, box.height - 2 * margin) / image.height);
}

// zoomTo is the zoom at scale: fit for one no larger than it.
export function zoomTo(scale: number, fit: number): ImageZoom {
  return scale <= fit * 1.001 ? "fit" : Math.min(MAX_SCALE, scale);
}

// closerScale is what a double click or tap zooms to from fit: the image's
// own size, where that is well past fit.
export const closerScale = (fit: number) => (fit < 0.6 ? Math.min(1, fit * 4) : fit * 2);

// scrollFor is where the box scrolls to so that what was at point (in the
// box) at scale from, with the box scrolled to scroll, is there at scale to.
// An image smaller than its box is centered.
export function scrollFor(box: Size, image: Size, point: Point, scroll: Point, from: number, to: number): Point {
  const along = (side: "width" | "height", axis: "x" | "y") => {
    const offset = (scale: number) => Math.max(0, (box[side] - image[side] * scale) / 2);
    const at = (scroll[axis] + point[axis] - offset(from)) / from;
    return Math.max(0, at * to + offset(to) - point[axis]);
  };
  return {x: along("width", "x"), y: along("height", "y")};
}
