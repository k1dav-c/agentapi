import {describe, expect, test} from "bun:test";
import {renderToStaticMarkup} from "react-dom/server";
import {VersionTag} from "./version-tag";

describe("VersionTag", () => {
  test("an older version than the hub's is marked, and says so", () => {
    const html = renderToStaticMarkup(<VersionTag version="6.6.1" hubVersion="7.1.0" />);
    expect(html).toContain(">v6.6.1</span>");
    expect(html).toContain(">older</span>");
    expect(html).toContain('title="Tendyard v6.6.1, older than the hub (v7.1.0)"');
    expect(html).toContain('<span class="sr-only">Tendyard v6.6.1, older than the hub (v7.1.0)</span>');
  });

  test("the hub's version, a newer one or a development build isn't", () => {
    for (const [version, hub] of [["7.1.0", "7.1.0"], ["7.2.0", "7.1.0"], ["0.0.0-dev", "7.1.0"], ["6.6.1", "0.0.0-dev"]]) {
      expect(renderToStaticMarkup(<VersionTag version={version} hubVersion={hub} />)).not.toContain(">older</span>");
    }
  });

  test("the last known version is dimmed and not marked", () => {
    const html = renderToStaticMarkup(<VersionTag version="6.6.1" hubVersion="7.1.0" lastKnown />);
    expect(html).toContain("opacity-55");
    expect(html).not.toContain(">older</span>");
    expect(html).toContain('title="Last known: Tendyard v6.6.1"');
  });

  test("a version older than the oldest the hub supports is marked unsupported, whatever the hub runs", () => {
    for (const hub of ["7.1.0", "0.0.0-dev"]) {
      const html = renderToStaticMarkup(<VersionTag version="5.19.2" hubVersion={hub} />);
      expect(html).toContain(">unsupported</span>");
      expect(html).toContain("older than v5.20.0: the hub no longer supports it; update it");
    }
    expect(renderToStaticMarkup(<VersionTag version="5.20.0" hubVersion="7.1.0" />)).toContain(">older</span>");
    expect(renderToStaticMarkup(<VersionTag version="5.19.2" hubVersion="7.1.0" lastKnown />)).not.toContain("unsupported</span>");
  });
});
