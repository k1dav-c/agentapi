import {afterEach, describe, expect, test} from "bun:test";
import {withDOM} from "@/test/dom";
import {mayTakeFocus, setFrameShown} from "./frame-shown";

withDOM();

// asFramed has the chat run in a frame of a hub page whose focus is on
// active, until the returned function puts the window back.
function asFramed(active: () => Element | null): () => void {
  const top = Object.getOwnPropertyDescriptor(window, "top");
  Object.defineProperty(window, "top", {configurable: true, value: {document: {get activeElement() { return active(); }}}});
  return () => {
    if (top) Object.defineProperty(window, "top", top);
    else delete (window as {top?: unknown}).top;
  };
}

describe("whether the chat may take the keyboard focus", () => {
  let restore: (() => void) | undefined;
  afterEach(() => {
    restore?.();
    restore = undefined;
    setFrameShown(true);
  });

  test("a chat of its own may, unless the hub keeps it out of sight", () => {
    expect(mayTakeFocus()).toBe(true);
    setFrameShown(false);
    expect(mayTakeFocus()).toBe(false);
  });

  test("a chat in the hub may not while the user is in another chat", () => {
    const other = document.createElement("iframe");
    let active: Element | null = other;
    restore = asFramed(() => active);
    expect(mayTakeFocus()).toBe(false);
    // The hub's own page has the focus, or this chat's frame does.
    active = document.body;
    expect(mayTakeFocus()).toBe(true);
    const own = document.createElement("iframe");
    Object.defineProperty(own, "contentWindow", {value: window});
    active = own;
    expect(mayTakeFocus()).toBe(true);
  });
});
