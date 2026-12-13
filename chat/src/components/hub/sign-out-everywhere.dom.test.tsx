import {afterEach, describe, expect, mock, test} from "bun:test";
import React from "react";
import {withDOM} from "@/test/dom";
import {button, click, mount, settle, type Mounted} from "@/test/render";
import {SignOutEverywhereDialog} from "./sign-out-everywhere";

withDOM();

// Radix's dialogs show only with React's layout effect (see
// issues-view.dom.test.tsx).
mock.module("@radix-ui/react-use-layout-effect", () => ({useLayoutEffect: React.useLayoutEffect}));

let mounted: Mounted | undefined;
afterEach(async () => {
  await mounted?.unmount();
  mounted = undefined;
});

describe("sign out everywhere", () => {
  test("asks first, then signs every browser out and closes", async () => {
    let confirmed = 0;
    let closed = 0;
    mounted = await mount(
      <SignOutEverywhereDialog
        open
        onClose={() => closed++}
        onConfirm={async () => {
          confirmed++;
        }}
      />,
    );
    const dialog = document.querySelector('[role="alertdialog"]');
    expect(dialog?.textContent).toContain("Sign out everywhere?");
    expect(dialog?.textContent).toContain("The hub token stays the same");
    expect(confirmed).toBe(0);
    await click(button(document.body, "Sign out everywhere"));
    await settle();
    expect(confirmed).toBe(1);
    expect(closed).toBe(1);
  });

  test("says why when the hub refuses, and stays open", async () => {
    let closed = 0;
    mounted = await mount(
      <SignOutEverywhereDialog
        open
        onClose={() => closed++}
        onConfirm={async () => {
          throw new Error("the hub couldn't keep the change");
        }}
      />,
    );
    await click(button(document.body, "Sign out everywhere"));
    await settle();
    expect(document.querySelector('[role="alert"]')?.textContent).toContain("the hub couldn't keep the change");
    expect(closed).toBe(0);
  });
});
