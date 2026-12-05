import {describe, expect, test} from "bun:test";
import {AGENTS, agentDisplayName, agentInfo, knownAgentName, listedAgents, loginCommand, parseAgentType, updatesOnRestart, type AgentInfo} from "./agents";

describe("agent types", () => {
  test("a type this build doesn't know shows as custom", () => {
    expect(parseAgentType("claude")).toBe("claude");
    expect(parseAgentType("")).toBe("unknown");
    expect(parseAgentType(undefined)).toBe("unknown");
    expect(parseAgentType("brand-new-agent")).toBe("custom");
    expect(parseAgentType("toString")).toBe("custom");
  });

  test("names every type, with a fallback for unknown", () => {
    expect(agentDisplayName("codex", "x")).toBe("Codex");
    expect(agentDisplayName(parseAgentType("agy"), "x")).toBe("Antigravity CLI");
    expect(agentDisplayName(parseAgentType("brand-new-agent"), "x")).toBe("Custom");
    expect(agentDisplayName("unknown", "The agent")).toBe("The agent");
  });

  test("a restart updates Claude Code, Codex and Pi first", () => {
    expect(updatesOnRestart("codex")).toBe(true);
    expect(updatesOnRestart("pi")).toBe(true);
    expect(updatesOnRestart("agy")).toBe(false);
    expect(updatesOnRestart("claude")).toBe(true);
    expect(updatesOnRestart("custom")).toBe(false);
    expect(updatesOnRestart("unknown")).toBe(false);
  });
});

describe("the agents' table", () => {
  test("every agent has a name, and a logo or a square", () => {
    for (const [type, info] of Object.entries(AGENTS) as [string, AgentInfo][]) {
      expect(info.name).not.toBe("");
      expect(agentInfo(type)).toBe(info);
      for (const path of info.mark?.paths ?? []) expect(path.d).not.toBe("");
    }
    expect(agentInfo("toString")).toBeUndefined();
  });

  test("names an agent by its type or a launcher's program, and nothing else", () => {
    expect(knownAgentName("claude")).toBe("Claude Code");
    expect(knownAgentName("custom")).toBe("Custom");
    expect(knownAgentName("native-demo")).toBe("Demo");
    expect(knownAgentName("aider")).toBeUndefined();
    expect(knownAgentName("toString")).toBeUndefined();
  });

  test("the hub's list has a chip for each agent but native-demo", () => {
    expect(listedAgents).toEqual(["claude", "codex", "pi", "agy"]);
  });

  test("the login commands", () => {
    expect(loginCommand("claude")).toBe("claude auth login");
    expect(loginCommand("pi")).toBe("pi");
    expect(loginCommand("custom")).toBeUndefined();
    expect(loginCommand("unknown")).toBeUndefined();
  });
});
