import {afterEach, describe, expect, test} from "bun:test";
import {withDOM} from "@/test/dom";
import {json, restoreFetch, routeFetch} from "@/test/fetch";
import {click, mount, settle} from "@/test/render";
import type {HubDriftEntry, HubInstance} from "@/lib/hub";
import {hubInstance, insightsBody} from "@/lib/hub-fixtures";
import {MaintenanceCard} from "./maintenance-card";

withDOM();

afterEach(() => {
  restoreFetch();
  localStorage.clear();
});

const on = (id: string, version: string) => hubInstance(id, {hostname: "dev-1", agentapi_version: version});
const drift: HubDriftEntry = {instance_id: "a", kind: "unknown", agent: "claude", version: "2.1.346", key: "rate_limit_event_v2", count: 1, first_seen: "2026-12-18T09:00:00Z", last_seen: "2026-12-18T09:00:00Z"};
const view = (instances: HubInstance[], kept: HubDriftEntry[] = []) => <MaintenanceCard root="/hub" instances={instances} hubVersion="8.0.0" drift={kept} onOpen={() => {}} />;
const line = (container: HTMLElement, id: string) => container.querySelector(`[data-maintenance="${id}"] h4 button`);

describe("the Maintenance card", () => {
  test("a line each, closed, says where things stand; one opened stays open", async () => {
    routeFetch({"/hub/api/insights": () => json(insightsBody())});
    const card = await mount(view([on("a", "8.0.0"), on("b", "6.11.0")], [drift]));
    await settle();
    expect(line(card.container, "versions")?.textContent).toBe("Versions1 of 2 older than the hub");
    expect(line(card.container, "drift")?.textContent).toBe("Protocol drift1 thing not understood");
    expect(line(card.container, "insights")?.textContent).toBe("Insights120 events in 30 days");
    const body = card.container.querySelector<HTMLElement>("#hub-versions-body")!;
    expect(body.hidden).toBe(true);
    await click(line(card.container, "versions"));
    expect(body.hidden).toBe(false);
    expect(localStorage.getItem("agentapi.hub.maintenance-open")).toBe(JSON.stringify(["versions"]));
    await card.unmount();
  });

  test("with nothing to look at, it says so, and has no drift", async () => {
    routeFetch({"/hub/api/insights": () => json(insightsBody())});
    const card = await mount(view([on("a", "8.0.0")]));
    await settle();
    expect(line(card.container, "versions")?.textContent).toBe("Versions1 agent up to date");
    expect(line(card.container, "drift")).toBeNull();
    await card.unmount();
  });
});
