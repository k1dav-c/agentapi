import {describe, expect, test} from "bun:test";
import {renderToStaticMarkup} from "react-dom/server";
import {AgentMark} from "@/components/agent-mark";
import {GEMINI_MARK, agentMarkSvg} from "./agent-mark";

describe("agent marks", () => {
  test("Antigravity CLI shows the Gemini sparkle", () => {
    const html = renderToStaticMarkup(<AgentMark agentType="agy" />);
    expect(html).toContain("<svg");
    expect(html).toContain(GEMINI_MARK.d);
    expect(agentMarkSvg("agy", 0, 0, 16)).toContain(GEMINI_MARK.fill);
  });
});
