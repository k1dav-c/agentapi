// Reporting this hub's daily figures to its person's organization, which
// they turn on with the link the organization gave them (lib/hub/orgreport).

import type {HubWire} from "./hub";
import {hubCall} from "./hub-api";
import {jsonInit, type Fetcher} from "./http";

export type OrgReport = HubWire["OrgReport"];
export type OrgReportOffer = HubWire["OrgReportOffer"];
export type OrgDay = HubWire["OrgStatsDay"];

export function createOrgReportAPI(root: string, fetcher?: Fetcher) {
  const call = hubCall(root, fetcher);
  const read = async <T>(path: string, init?: RequestInit): Promise<T> => (await call(path, init)).json() as Promise<T>;
  return {
    state: () => read<OrgReport>("/api/org-report"),
    // The day before today (UTC) as the hub reports it.
    day: () => read<OrgDay>("/api/org-report/day"),
    // Where a link leads and what would go there: turns nothing on.
    lookUp: (link: string) => read<OrgReportOffer>("/api/org-report/look-up", jsonInit("POST", {link} satisfies HubWire["OrgReportLink"])),
    turnOn: (link: string) => read<OrgReport>("/api/org-report", jsonInit("PUT", {link} satisfies HubWire["OrgReportLink"])),
    turnOff: (erase: boolean) => read<OrgReport>(`/api/org-report${erase ? "?erase=true" : ""}`, {method: "DELETE"}),
  };
}

export type OrgReportAPI = ReturnType<typeof createOrgReportAPI>;
