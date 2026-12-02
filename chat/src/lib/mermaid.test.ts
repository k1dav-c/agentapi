import {describe, expect, test} from "bun:test";
import {clampZoom, diagramTitle, isMermaidLanguage} from "./mermaid";

describe("mermaid", () => {
  test("a fenced block's language", () => {
    expect(isMermaidLanguage("language-mermaid")).toBe(true);
    expect(isMermaidLanguage("hljs language-mermaid")).toBe(true);
    expect(isMermaidLanguage("language-mmd")).toBe(true);
    expect(isMermaidLanguage("language-mermaidx")).toBe(false);
    expect(isMermaidLanguage("language-go")).toBe(false);
    expect(isMermaidLanguage(undefined)).toBe(false);
  });

  test("names a diagram by its title, else its kind", () => {
    expect(diagramTitle("---\ntitle: Login flow\n---\nflowchart LR\n  A --> B")).toBe("Login flow");
    expect(diagramTitle("%% a comment\nsequenceDiagram\n  A->>B: hi")).toBe("Mermaid sequenceDiagram");
    expect(diagramTitle("\n  graph TD\n  A --> B")).toBe("Mermaid graph");
    expect(diagramTitle("")).toBe("Mermaid diagram");
  });

  test("zoom stays in its range", () => {
    expect(clampZoom(0)).toBe(0.25);
    expect(clampZoom(1.25)).toBe(1.25);
    expect(clampZoom(Infinity)).toBe(4);
  });
});
