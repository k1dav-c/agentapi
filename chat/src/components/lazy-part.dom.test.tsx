import {describe, expect, test} from "bun:test";
import {withDOM} from "@/test/dom";
import {mount, settle} from "@/test/render";
import {hasUnsentText} from "@/lib/load-part";
import {viewPart} from "./lazy-part";

withDOM();

describe("a part that can't load", () => {
  test("says so in its place, with a reload", async () => {
    // No build in the test document's page: not an old one.
    const Part = await viewPart(() => Promise.reject(new Error("Loading chunk 1 failed")))();
    const view = await mount(<Part />);
    await settle();
    expect(view.container.querySelector('[role="alert"]')?.textContent).toContain("couldn't load");
    expect(view.container.querySelector("button")?.textContent).toContain("Reload");
    await view.unmount();
  });
});

describe("hasUnsentText", () => {
  test("finds what a reload loses, not the kept draft", async () => {
    const view = await mount(
      <>
        <textarea data-draft-kept defaultValue="kept" />
        <input type="search" defaultValue="a filter" />
        <input type="checkbox" defaultChecked />
        <textarea readOnly defaultValue="shown" />
        <textarea id="comment" defaultValue=" " />
      </>,
    );
    expect(hasUnsentText(document)).toBe(false);
    view.container.querySelector<HTMLTextAreaElement>("#comment")!.value = "half a comment";
    expect(hasUnsentText(document)).toBe(true);
    await view.unmount();
  });
});
