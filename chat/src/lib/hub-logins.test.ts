import {describe, expect, test} from "bun:test";
import {daysLeft, expiringLogins, expiryText, machinesText, saveLogin, yearFrom, type HubLogin} from "./hub-logins";
import {parseHubEvent} from "./hub";

const now = Date.parse("2026-12-29T15:00:00Z");
const login = (machines: HubLogin["machines"]): HubLogin => ({id: "1", name: "Team", agent: "claude", machines, updated_at: "2026-12-29T00:00:00Z"});

describe("login tokens", () => {
  test("say when they stop working, the last day whole", () => {
    expect(daysLeft("2026-12-29", now)).toBe(0);
    expect(daysLeft(undefined, now)).toBeUndefined();
    expect([undefined, "2026-12-28", "2026-12-29", "2026-12-30", "2027-01-10", "2027-12-29"].map((day) => expiryText(day, now))).toEqual([
      "no expiry date",
      "expired",
      "expires today",
      "expires tomorrow",
      "expires in 12 days",
      "expires on 2027-12-29",
    ]);
    expect(yearFrom(now)).toBe("2027-12-29");
  });

  test("are reminded of from five days before, the soonest first", () => {
    const of = (id: string, expires_on: string) => ({id, name: id, agent: "codex" as const, expires_on});
    expect(expiringLogins([of("later", "2027-01-04"), of("soon", "2027-01-03"), of("over", "2026-12-01")], now).map((each) => each.id)).toEqual(["over", "soon"]);
  });

  test("say how many machines have them", () => {
    const at = "2026-12-29T00:00:00Z";
    expect(machinesText(login([]))).toBe("given to no machine");
    expect(machinesText(login([{name: "a"}]))).toBe("1 machine, not taken yet");
    expect(machinesText(login([{name: "a", taken_at: at}, {name: "b"}]))).toBe("2 machines, taken by 1");
    expect(machinesText(login([{name: "a", taken_at: at}]))).toBe("1 machine, taken");
  });

  test("a refusal says why", async () => {
    const refuse = async () => new Response(JSON.stringify({error: "that is an API key, not a login token"}), {status: 400});
    await expect(saveLogin("/hub", undefined, {name: "x", agent: "claude", machines: []}, refuse)).rejects.toThrow("that is an API key");
  });

  test("the stream's event has those with a last day", () => {
    const expiring = [{id: "1", name: "Team", agent: "claude", expires_on: "2027-01-01"}, {id: "2"}];
    expect(parseHubEvent("logins", JSON.stringify({expiring}))).toEqual({type: "logins", logins: [expiring[0]]} as never);
    expect(parseHubEvent("logins", "{}")).toBeUndefined();
  });
});
