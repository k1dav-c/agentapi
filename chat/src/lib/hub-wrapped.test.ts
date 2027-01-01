import {describe, expect, test} from "bun:test";
import {emptyYear, fullYear, partialYear} from "@/test/wrapped";
import {json} from "@/test/fetch";
import {
  agentShares,
  breakdownNote,
  defaultWrappedYear,
  fetchWrapped,
  formatCount,
  formatSpend,
  monthBeds,
  monthName,
  parseWrapped,
  partialSince,
  powerLevel,
  shortDate,
  storyPages,
  subline,
  tokensLine,
  topProjects,
  weekdayName,
  workFigure,
  wrappedFileName,
} from "./hub-wrapped";

describe("the year in review's figures", () => {
  test("counts: whole up to 9,999, then compact without passing the next unit", () => {
    expect([0, 7, 999, 1234, 9999, 10_000, 12_345, 99_949, 99_950, 123_456, 999_499, 999_500, 1_234_567, 123_456_789].map(formatCount)).toEqual([
      "0",
      "7",
      "999",
      "1,234",
      "9,999",
      "10k",
      "12.3k",
      "99.9k",
      "100k",
      "123k",
      "999k",
      "1M",
      "1.2M",
      "123M",
    ]);
  });

  test("work: minutes below an hour, a decimal below ten hours, rounded down", () => {
    expect(workFigure(0)).toEqual({value: "0", unit: "minutes"});
    expect(workFigure(90)).toEqual({value: "1", unit: "minute"});
    expect(workFigure(3599)).toEqual({value: "59", unit: "minutes"});
    expect(workFigure(3600)).toEqual({value: "1", unit: "hour"});
    expect(workFigure(8999)).toEqual({value: "2.4", unit: "hours"});
    expect(workFigure(36_000)).toEqual({value: "10", unit: "hours"});
    expect(workFigure(1_145_000)).toEqual({value: "318", unit: "hours"});
    expect(workFigure(12_345 * 3600 + 3599)).toEqual({value: "12.3k", unit: "hours"});
  });

  test("spend: cents below $10, whole dollars on, compact from $10k", () => {
    expect([0, 0.004, 4.2, 9.994, 612.4, 4524.12, 12_345, 123_456, 1_500_000].map(formatSpend)).toEqual([
      "$0",
      "$0",
      "$4.20",
      "$9.99",
      "$612",
      "$4,524",
      "$12.3k",
      "$123k",
      "$1.5M",
    ]);
    expect(tokensLine(1_234_567_890)).toBe("1.2B tokens");
  });

  test("names of months, weekdays and days", () => {
    expect([monthName(1), monthName(9), monthName(13)]).toEqual(["January", "September", ""]);
    expect([weekdayName(0), weekdayName(2), weekdayName(7)]).toEqual(["Sunday", "Tuesday", ""]);
    expect(shortDate("2026-11-03")).toBe("Nov 3");
    expect(wrappedFileName(2026)).toBe("tendyard-wrapped-2026.png");
  });
});

describe("the year in review's year", () => {
  test("this year, or in January the one that just ended", () => {
    expect(defaultWrappedYear(new Date(2026, 11, 4))).toBe(2026);
    expect(defaultWrappedYear(new Date(2027, 0, 31))).toBe(2026);
    expect(defaultWrappedYear(new Date(2027, 1, 1))).toBe(2027);
  });

  test("a year counted from later than January 1 says since when; a breakdown of less than all its work says of how much", () => {
    expect(partialSince({year: 2026, from: "2026-11-03"})).toBe("Nov 3");
    expect(partialSince({year: 2025, from: "2025-01-01"})).toBeUndefined();
    const note = (total: number, ...hours: number[]) => breakdownNote({work_seconds: total * 3600, agents: hours.map((h, i) => ({agent: `a${i}`, work_seconds: h * 3600, usd: 0}))});
    expect(note(664, 303, 36)).toBe("Of the 339 hours (out of 664) with an agent on record");
    expect(note(12, 0.5)).toBe("Of the 30 minutes (out of 12 hours) with an agent on record");
    expect(note(664, 600, 60)).toBeUndefined();
    expect(note(664)).toBeUndefined();
  });

  test("the header's line counts agents with work and projects", () => {
    expect(subline(fullYear())).toBe("4 agents · 12 projects");
    expect(subline({agents: [{agent: "claude", work_seconds: 5, usd: 0}, {agent: "codex", work_seconds: 0, usd: 0}], instances: 1})).toBe("1 agent · 1 project");
    expect(subline({agents: [], instances: 0})).toBe("");
  });
});

describe("the power levels", () => {
  test("by the year's hours, each from its threshold on", () => {
    const at = (hours: number) => powerLevel(hours * 3600).title;
    expect([0, 0.99, 1, 9.99, 10, 99, 100, 499, 500, 1999, 2000, 50_000].map(at)).toEqual([
      "Seedling",
      "Seedling",
      "Sprout",
      "Sprout",
      "Gardener",
      "Gardener",
      "Head Gardener",
      "Head Gardener",
      "Orchard Keeper",
      "Orchard Keeper",
      "Forest Maker",
      "Forest Maker",
    ]);
    expect(powerLevel(100 * 3600).level).toBe(4);
  });
});

describe("the yard", () => {
  test("beds: what grew by the month's share of the busiest, closed outside what the year counts", () => {
    const months = Array.from({length: 12}, (_, i) => ({work_seconds: [0, 1000, 10, 500, 700, 800][i] ?? 0, usd: 0}));
    const beds = monthBeds({year: 2026, from: "2026-02-10", to: "2026-07-04", months});
    expect(beds.map((bed) => bed.month)).toEqual([1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12]);
    expect(beds.map((bed) => (bed.closed ? "closed" : bed.growth))).toEqual(["closed", 5, 1, 2, 3, 4, 0, "closed", "closed", "closed", "closed", "closed"]);
    expect(monthBeds({year: 2026, from: "2026-01-01", to: "2026-12-31", months: []}).every((bed) => bed.growth === 0 && !bed.closed)).toBe(true);
  });

  test("the story has a page only for what the year has to say", () => {
    expect(storyPages(fullYear())).toEqual(["total", "month", "streak", "agents", "projects", "card"]);
    expect(storyPages(emptyYear())).toEqual(["card"]);
    const full = fullYear();
    const small = {
      ...full,
      months: full.months.map((month, i) => (i === 3 ? month : {...month, work_seconds: 0})),
      longest_streak: {...full.longest_streak, days: 2},
      agents: full.agents.slice(0, 1),
      projects: full.projects.slice(0, 1),
    };
    expect(storyPages(small)).toEqual(["total", "card"]);
  });

  test("agents: the working ones, most first, named from the chat's table, whole percents that add up to 100", () => {
    const shares = agentShares([
      {agent: "codex", work_seconds: 1, usd: 0},
      {agent: "claude", work_seconds: 1, usd: 0},
      {agent: "other", work_seconds: 1, usd: 0},
      {agent: "pi", work_seconds: 0, usd: 0},
    ]);
    expect(shares.map((share) => share.name)).toEqual(["Codex", "Claude Code", "Other"]);
    expect(shares.map((share) => share.percent)).toEqual([34, 33, 33]);
    expect(new Set(shares.map((share) => share.color)).size).toBe(3);
    expect(agentShares([{agent: "agy", work_seconds: 0, usd: 0}])).toEqual([]);
    const full = agentShares(fullYear().agents);
    expect(full.map((share) => share.name)).toEqual(["Claude Code", "Codex", "Pi", "Antigravity CLI"]);
    expect(full.reduce((sum, share) => sum + share.percent, 0)).toBe(100);
    // One that rounds to none has no share.
    expect(agentShares([{agent: "claude", work_seconds: 9999, usd: 0}, {agent: "pi", work_seconds: 1, usd: 0}]).map((share) => share.name)).toEqual(["Claude Code"]);
    // Past four, the rest are one share.
    const many = agentShares([...fullYear().agents, {agent: "custom", work_seconds: 1, usd: 0}]);
    expect(many.map((share) => share.name)).toEqual(["Claude Code", "Codex", "Pi", "Others"]);
    expect(many[3].work_seconds).toBe(fullYear().agents[3].work_seconds + 1);
  });

  test("top projects", () => {
    expect(topProjects(fullYear().projects).map((project) => project.name)).toEqual(["checkout-api", "billing-service", "design-system"]);
    expect(topProjects([{name: "a", work_seconds: 0, usd: 1}])).toEqual([]);
  });
});

describe("the hub's answer", () => {
  test("reads the year in the time zone asked for", async () => {
    const calls: string[] = [];
    const wrapped = await fetchWrapped("/hub", 2026, "Asia/Taipei", async (url) => {
      calls.push(url);
      return json(partialYear());
    });
    expect(calls).toEqual(["/hub/api/wrapped?year=2026&tz=Asia%2FTaipei"]);
    expect(wrapped.from).toBe("2026-11-03");
  });

  test("an answer without the year's figures isn't one", async () => {
    expect(parseWrapped(null)).toBeUndefined();
    expect(parseWrapped({year: 2026})).toBeUndefined();
    expect(parseWrapped(fullYear())).toBeDefined();
    await expect(fetchWrapped("/hub", 2026, "UTC", async () => json({}))).rejects.toThrow("no year in review");
  });
});
