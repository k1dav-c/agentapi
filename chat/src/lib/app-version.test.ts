import {describe, expect, test} from "bun:test";
import {appVersion, buildChanged} from "./app-version";

// A document with the meta tag's content, as the program served it.
const page = (content: string | undefined) => ({
  querySelector: (selector: string) => (content !== undefined && selector === 'meta[name="tendyard-version"]' ? ({content} as HTMLMetaElement) : null),
}) as Pick<Document, "querySelector">;

describe("appVersion", () => {
  test("the version the program filled in", () => {
    expect(appVersion(page("5.17.1"))).toBe("5.17.1");
    expect(appVersion(page(" 5.17.1-3-gabc1234-dirty "))).toBe("5.17.1-3-gabc1234-dirty");
    expect(appVersion(page("0.0.0-dev"))).toBe("0.0.0-dev");
  });

  test("none when nothing filled it in, or outside a browser", () => {
    expect(appVersion(page("magic-app-version-placeholder"))).toBe("");
    expect(appVersion(page(""))).toBe("");
    expect(appVersion(page(undefined))).toBe("");
    expect(appVersion(undefined)).toBe("");
  });
});

describe("buildChanged", () => {
  test.each([
    ["5.17.1", "5.18.0", true],
    ["5.17.1-3-gabc", "5.17.1-4-gdef", true],
    ["5.17.1", "5.17.1", false],
    ["", "5.18.0", false],
    ["5.17.1", "", false],
  ])("%p, then %p", (loaded, serving, changed) => {
    expect(buildChanged(loaded, serving)).toBe(changed);
  });
});
