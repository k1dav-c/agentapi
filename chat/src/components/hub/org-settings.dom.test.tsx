import {afterEach, describe, expect, test} from "bun:test";
import {withDOM} from "@/test/dom";
import {json, restoreFetch, routeFetch} from "@/test/fetch";
import {click, mount, settle, type} from "@/test/render";
import type {OrgReport, OrgReportOffer} from "@/lib/org-report";
import {OrgSettings, reportStatus} from "./org-settings";

withDOM();
afterEach(() => {
  restoreFetch();
  document.body.innerHTML = "";
});

const off = {enabled: false} as OrgReport;
const on = {enabled: true, organization: "Acme", person: "Robin", address: "https://stats.example.com", since: "2027-01-05"} as OrgReport;
const day = {day: "2027-01-04", usage: [], work: [{agent: "claude", seconds: 60}], tasks: [], features: []};
const offer = {organization: "Acme", person: "Robin", address: "http://stats.example.com", example: day} as unknown as OrgReportOffer;
const link = "http://stats.example.com/join#tds_x";

const button = (name: string) => [...document.querySelectorAll("button")].find((b) => b.textContent?.trim() === name)!;

describe("the settings' Organization section", () => {
  test("nothing is turned on before the person saw who gets what", async () => {
    const calls = routeFetch({
      "GET /hub/api/org-report": () => json(off),
      "POST /hub/api/org-report/look-up": () => json(offer),
      "PUT /hub/api/org-report": () => json(on),
    });
    const section = await mount(<OrgSettings root="/hub" />);
    await settle();
    await type(document.querySelector("#org-link"), link);
    await click(button("Look first"));
    await settle();
    const text = section.container.textContent;
    expect(text).toContain("Acme would get this hub's numbers every day, under the name Robin");
    expect(text).toContain("isn't encrypted");
    expect(text).toContain("Your questions and the answers, projects, repositories, files");
    expect(text).toContain('"seconds": 60');
    expect(calls.some((call) => call.init.method === "PUT")).toBe(false);
    await click(button("Report to Acme"));
    await settle();
    expect(JSON.parse(String(calls.at(-1)?.init.body))).toEqual({link});
    expect(section.container.textContent).toContain("Acme gets this hub's numbers every day");
    await section.unmount();
  });

  test("declining sends nothing", async () => {
    const calls = routeFetch({"GET /hub/api/org-report": () => json(off), "POST /hub/api/org-report/look-up": () => json(offer)});
    const section = await mount(<OrgSettings root="/hub" />);
    await settle();
    await type(document.querySelector("#org-link"), link);
    await click(button("Look first"));
    await settle();
    await click(button("Don't"));
    expect(calls).toHaveLength(2);
    expect(document.querySelector("#org-link")).not.toBeNull();
    await section.unmount();
  });

  test("on, it stops with or without erasing, and says what failed", async () => {
    let refuse = true;
    const calls = routeFetch({
      "GET /hub/api/org-report": () => json({...on, error: "the collector answered 502"}),
      "DELETE /hub/api/org-report": () => (refuse ? json({error: "couldn't erase"}, 502) : json(off)),
    });
    const section = await mount(<OrgSettings root="/hub" />);
    await settle();
    expect(section.container.textContent).toContain("The last report failed: the collector answered 502");
    await click(button("Stop and erase what was sent"));
    await settle();
    expect(section.container.textContent).toContain("couldn't erase");
    expect(button("Stop")).toBeDefined();
    refuse = false;
    await click(button("Stop"));
    await settle();
    expect(calls.map((call) => call.url.split("/api")[1])).toEqual(["/org-report", "/org-report?erase=true", "/org-report"]);
    expect(document.querySelector("#org-link")).not.toBeNull();
    await section.unmount();
  });
});

test("reportStatus", () => {
  expect(reportStatus(on)).toBe("Since 2027-01-05; the first report goes once that day is over (UTC).");
  expect(reportStatus({...on, sent_through: "2027-01-06", sent_at: "2027-01-07T00:10:00Z"})).toStartWith("Since 2027-01-05 · sent through 2027-01-06, ");
});
