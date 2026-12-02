import {describe, expect, test} from "bun:test";
import {renderToStaticMarkup} from "react-dom/server";
import {AgentMark} from "@/components/agent-mark";
import {AGENTS} from "./agents";
import {agentMarkSvg} from "./agent-mark";

describe("agent marks", () => {
  test("Antigravity CLI shows the Gemini sparkle", () => {
    const [sparkle] = AGENTS.agy.mark.paths;
    const html = renderToStaticMarkup(<AgentMark agentType="agy" />);
    expect(html).toContain("<svg");
    expect(html).toContain(sparkle.d);
    expect(agentMarkSvg("agy", 0, 0, 16)).toContain(sparkle.fill);
  });

  test("a one-color logo takes the text color on the page and a light one in the tab icon", () => {
    const html = renderToStaticMarkup(<AgentMark agentType="codex" />);
    expect(html).toContain('class="shrink-0 text-foreground size-3.5"');
    expect(html).toContain('fill="currentColor"');
    expect(agentMarkSvg("codex", 0, 0, 16)).toContain('fill="#e8eaf0"');
  });

  test("Claude's logo is in its tint, a CSS variable on the page", () => {
    expect(renderToStaticMarkup(<AgentMark agentType="claude" />)).toContain('fill="var(--agent-claude)"');
    expect(agentMarkSvg("claude", 0, 0, 16)).toContain('fill="#d97757"');
  });

  test("an agent without a logo is a square", () => {
    expect(renderToStaticMarkup(<AgentMark agentType="custom" />)).toContain("background:var(--foreground)");
    expect(agentMarkSvg("aider", 1, 2, 12)).toBe('<rect x="1" y="2" width="12" height="12" rx="3" fill="#e8eaf0"/>');
  });
});
