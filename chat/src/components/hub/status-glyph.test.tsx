import {describe, expect, test} from "bun:test";
import {renderToStaticMarkup} from "react-dom/server";
import type {InstanceState} from "@/lib/hub";
import {JobGlyph, lookLabel, type Look} from "./issues/job-glyph";
import {StatusGlyph, stateTone} from "./status-glyph";

const states: InstanceState[] = ["needs-you", "working", "unread", "idle", "muted", "connecting", "unreachable", "stopped", "unknown"];

// The drawing without its colors and its name.
const shape = (html: string) => html.replace(/ (fill|stroke|opacity|data-mood)="[^"]*"/g, "");

describe("StatusGlyph", () => {
  test("every state has a color and a shape of its own, the unknown one too", () => {
    const shapes = states.map((state) => shape(renderToStaticMarkup(<StatusGlyph state={state} />)));
    for (const html of shapes) expect(html).toStartWith("<svg");
    expect(new Set(shapes).size).toBe(states.length);
    for (const state of states) expect(stateTone[state]).toStartWith("text-");
  });

  test("is still when it first shows", () => {
    for (const state of states) expect(renderToStaticMarkup(<StatusGlyph state={state} />)).not.toContain("creature-hop");
  });
});

describe("JobGlyph", () => {
  test("every look has a shape of its own", () => {
    const looks = Object.keys(lookLabel) as Look[];
    expect(new Set(looks.map((look) => shape(renderToStaticMarkup(<JobGlyph look={look} />)))).size).toBe(looks.length);
  });
});
