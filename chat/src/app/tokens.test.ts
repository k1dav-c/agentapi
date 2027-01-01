import {describe, expect, test} from "bun:test";
import {readFileSync} from "node:fs";

// The colors of each background, light and dark, as the browser cascades
// them: :root, then .dark, then the background's own.
const css = readFileSync(new URL("./globals.css", import.meta.url), "utf8");

function tokens(selector: string): Record<string, string> {
  const found: Record<string, string> = {};
  for (const block of css.split("\n}").map((part) => part.slice(part.lastIndexOf("\n\n") + 1))) {
    const open = block.indexOf("{");
    const head = block.slice(0, open).replace(/\/\*[\s\S]*?\*\//g, "").trim();
    if (head !== selector) continue;
    for (const [, name, value] of block.slice(open).matchAll(/--([\w-]+):\s*([^;]+);/g)) found[name] = value;
  }
  return found;
}

const light = tokens(":root");
const dark = {...light, ...tokens(".dark")};
const sets = {
  "gentle light": light,
  "gentle dark": dark,
  "crisp light": {...light, ...tokens(':root[data-background="crisp"]')},
  "crisp dark": {...dark, ...tokens('.dark[data-background="crisp"]')},
  "paper light": {...light, ...tokens(':root[data-background="paper"]')},
  "paper dark": {...dark, ...tokens('.dark[data-background="paper"]')},
};

// The relative luminance of an oklch color.
function luminance(set: Record<string, string>, name: string): number {
  const value = set[name];
  const alias = value?.match(/^var\(--([\w-]+)\)$/);
  if (alias) return luminance(set, alias[1]);
  const [l, c, h] = value.match(/^oklch\(([\d.]+) ([\d.]+) ([\d.]+)\)$/)!.slice(1).map(Number);
  const a = c * Math.cos((h * Math.PI) / 180);
  const b = c * Math.sin((h * Math.PI) / 180);
  const L = (l + 0.3963377774 * a + 0.2158037573 * b) ** 3;
  const M = (l - 0.1055613458 * a - 0.0638541728 * b) ** 3;
  const S = (l - 0.0894841775 * a - 1.291485548 * b) ** 3;
  const clamp = (x: number) => Math.min(1, Math.max(0, x));
  return (
    0.2126 * clamp(4.0767416621 * L - 3.3077115913 * M + 0.2309699292 * S) +
    0.7152 * clamp(-1.2684380046 * L + 2.6097574011 * M - 0.3413193965 * S) +
    0.0722 * clamp(-0.0041960863 * L - 0.7034186147 * M + 1.707614701 * S)
  );
}

function contrast(set: Record<string, string>, a: string, b: string): number {
  const [high, low] = [luminance(set, a), luminance(set, b)].sort((x, y) => y - x);
  return (high + 0.05) / (low + 0.05);
}

describe("the backgrounds", () => {
  test("each has every color, so none is the other theme's", () => {
    const names = Object.keys(tokens('.dark[data-background="crisp"]')).sort();
    expect(names).toContain("background");
    for (const selector of [':root[data-background="crisp"]', ':root[data-background="paper"]', '.dark[data-background="paper"]']) {
      expect(Object.keys(tokens(selector)).sort()).toEqual(names);
    }
    expect(Object.keys(tokens(".dark"))).toEqual(expect.arrayContaining(names));
  });

  for (const [name, set] of Object.entries(sets)) {
    test(`${name} text reads on what it is on`, () => {
      const low: string[] = [];
      const need = (text: string, on: string, least = 4.5) => {
        const ratio = contrast(set, text, on);
        if (ratio < least) low.push(`${text} on ${on}: ${ratio.toFixed(2)}`);
      };
      for (const on of ["background", "card", "muted", "prompt"]) {
        need("foreground", on, 7);
        need("muted-foreground", on);
      }
      for (const text of ["state-working", "state-needs", "state-ready", "state-fault", "primary"]) {
        for (const on of ["background", "card"]) need(text, on);
      }
      need("primary-foreground", "primary");
      need("term-foreground", "term", 7);
      need("term-dim", "term");
      expect(low).toEqual([]);
    });
  }
});
