import {describe, expect, test} from "bun:test";
import {
  dialogLabel,
  errorLabel,
  eventLabel,
  fetchInsights,
  fetchInsightsCSV,
  formatWait,
  insightsAgent,
  insightsPath,
  noteToastCode,
  noteToastError,
  parseInsightsRange,
  setInsightsSwitch,
  share,
  toastErrorCode,
} from "./hub-insights";
import {insightsBody} from "./hub-fixtures";
import {ApiError, type Fetcher} from "./http";

// A fetcher that records its calls and answers with response.
function answering(response: () => Response) {
  const calls: {url: string; init: RequestInit}[] = [];
  const fetcher: Fetcher = async (url, init) => {
    calls.push({url, init});
    return response();
  };
  return {calls, fetcher};
}

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), {status, headers: {"Content-Type": "application/json"}});

describe("the hub's insights calls", () => {
  test("fetchInsights reads the range's summary, with the session's cookie", async () => {
    const {calls, fetcher} = answering(() => json(insightsBody({range: "7d"})));
    const body = await fetchInsights("/hub", "7d", fetcher);
    expect(calls[0].url).toBe("/hub/api/insights?range=7d");
    expect(calls[0].init.credentials).toBe("same-origin");
    expect(body.range).toBe("7d");
    expect(body.features).toHaveLength(3);
  });

  test("fetchInsights fills in what a hub leaves out, and refuses what isn't a summary", async () => {
    const {fetcher} = answering(() => json({enabled: false, range: "30d", from: "a", to: "b", total: 0, features: []}));
    const body = await fetchInsights("/hub", "30d", fetcher);
    expect(body.unused).toEqual([]);
    expect(body.devices).toEqual({unknown: 0});
    await expect(fetchInsights("/hub", "30d", answering(() => json({})).fetcher)).rejects.toThrow("no insights");
  });

  test("a refusal throws ApiError with its status", async () => {
    const {fetcher} = answering(() => json({error: "range must be 7d, 30d or 90d"}, 400));
    const error = await fetchInsights("/hub", "30d", fetcher).catch((e: unknown) => e);
    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).status).toBe(400);
    expect((error as ApiError).message).toBe("range must be 7d, 30d or 90d");
  });

  test("fetchInsightsCSV reads the CSV with the hub's file name", async () => {
    const {calls, fetcher} = answering(
      () => new Response("date,event\n", {headers: {"Content-Type": "text/csv", "Content-Disposition": 'attachment; filename="tendyard-insights-2026-11-22-2026-12-21.csv"'}}),
    );
    const {blob, name} = await fetchInsightsCSV("/hub", "90d", fetcher);
    expect(calls[0].url).toBe("/hub/api/insights?range=90d&format=csv");
    expect(name).toBe("tendyard-insights-2026-11-22-2026-12-21.csv");
    expect(await blob.text()).toBe("date,event\n");
    const fallback = await fetchInsightsCSV("/hub", "7d", answering(() => new Response("x")).fetcher);
    expect(fallback.name).toBe("tendyard-insights.csv");
  });

  test("setInsightsSwitch puts the switch and returns the hub's answer", async () => {
    const {calls, fetcher} = answering(() => json({enabled: false, time: "2026-12-21T00:00:00Z"}));
    expect(await setInsightsSwitch("/hub", false, fetcher)).toEqual({enabled: false, time: "2026-12-21T00:00:00Z"});
    expect(calls[0].url).toBe("/hub/api/insights/settings");
    expect(calls[0].init.method).toBe("PUT");
    expect(JSON.parse(String(calls[0].init.body))).toEqual({enabled: false});
    await expect(setInsightsSwitch("/hub", true, answering(() => json({})).fetcher)).rejects.toThrow();
  });
});

test("insightsPath and parseInsightsRange", () => {
  expect(insightsPath("30d")).toBe("/api/insights?range=30d");
  expect(insightsPath("7d", "csv")).toBe("/api/insights?range=7d&format=csv");
  expect(parseInsightsRange("90d")).toBe("90d");
  expect(parseInsightsRange("year")).toBe("30d");
  expect(parseInsightsRange(null)).toBe("30d");
});

test("formatWait says a wait as people do", () => {
  expect(formatWait(0)).toBe("–");
  expect(formatWait(400)).toBe("<1 s");
  expect(formatWait(8_000)).toBe("8 s");
  expect(formatWait(150_000)).toBe("2.5 min");
  expect(formatWait(45 * 60_000)).toBe("45 min");
  expect(formatWait(90 * 60_000)).toBe("1.5 h");
  expect(formatWait(3 * 24 * 3600_000)).toBe("3 d");
});

test("labels fall back to the raw name", () => {
  expect(eventLabel("composer.send")).toBe("Send a message");
  expect(eventLabel("brand.new")).toBe("brand.new");
  expect(dialogLabel("hub_wrapped")).toBe("Year in review");
  expect(dialogLabel("other_dialog")).toBe("other_dialog");
  expect(errorLabel("network")).toBe("no answer");
  expect(errorLabel(undefined)).toBe("");
});

test("share, insightsAgent", () => {
  expect(share(30, 120)).toBe(25);
  expect(share(undefined, 10)).toBe(0);
  expect(share(1, 0)).toBeUndefined();
  expect(insightsAgent("codex")).toBe("codex");
  expect(insightsAgent("aider")).toBeUndefined();
  expect(insightsAgent(undefined)).toBeUndefined();
});

test("an error toast's code is kept until read", () => {
  noteToastError("t1", new ApiError("down", 0));
  noteToastCode("t2", "unsupported");
  expect(toastErrorCode("t1")).toBe("network");
  expect(toastErrorCode("t1")).toBe("other");
  expect(toastErrorCode("t2")).toBe("unsupported");
});
