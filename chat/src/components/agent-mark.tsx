import { agentInfo } from "@/lib/agents";
import { fillOf, squareTint } from "@/lib/agent-mark";

// The agent's mark: its logo when it has one, otherwise a tinted square.
// A logo has more detail than a square, so it is drawn a little larger. A
// mark in currentColor takes the text's.
export function AgentMark({ agentType, className }: { agentType: string; className?: string }) {
  const mark = agentInfo(agentType)?.mark;
  if (mark) {
    const text = mark.paths.some((path) => fillOf(path, "css") === "currentColor");
    return (
      <svg aria-hidden="true" viewBox={mark.viewBox} className={`shrink-0 ${text ? "text-foreground " : ""}${className ?? "size-3.5"}`} data-agent-mark={agentType}>
        {mark.paths.map((path) => (
          <path key={path.d} fill={fillOf(path, "css")} d={path.d} />
        ))}
      </svg>
    );
  }
  return (
    <span
      aria-hidden="true"
      className={`shrink-0 rounded-[3px] ${className ?? "size-2.5"}`}
      data-agent-mark={agentType}
      style={{ background: squareTint(agentType).css }}
    />
  );
}
