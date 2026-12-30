import {describe, expect, test} from "bun:test";
import {renderToStaticMarkup} from "react-dom/server";
import type {MachinesBody} from "@/lib/hub-machine-keys";
import {MachinesSettingsView} from "./machines-settings";

const text = (html: string) => html.replace(/<[^>]+>/g, " ").replaceAll("&#x27;", "'").replace(/\s+/g, " ");

const body: MachinesBody = {
  shared_secret: "accepted",
  machines: [
    {name: "dev-1", state: "own_key", fingerprint: "0011223344556677", issued_at: "2026-12-18T10:00:00Z", usage_reported_at: "2026-12-18T10:20:00Z"},
    {name: "dev-2", state: "shared_secret", last_used: "2026-12-18T10:05:00Z"},
    {name: "dev-3", state: "revoked", revoked_at: "2026-12-18T10:10:00Z"},
  ],
};

const view = (machines: MachinesBody) =>
  text(
    renderToStaticMarkup(
      <MachinesSettingsView
        machines={{state: "ready", data: machines}}
        onReload={() => {}}
        onRevoke={async () => {}}
        onNewCode={async () => ({code: "c", expires_at: ""})}
        onGiveKeys={async () => {}}
      />,
    ),
  );

describe("MachinesSettingsView", () => {
  test("each machine's state, with who still uses the shared secret", () => {
    const shown = view(body);
    expect(shown).toContain("The hub still accepts its shared secret: 1 machine uses it.");
    expect(shown).toContain("dev-1 Own key");
    expect(shown).toContain("key 0011223344556677");
    expect(shown).toContain("usage reported");
    expect(shown.match(/usage reported/g)?.length).toBe(1);
    expect(shown).toContain("dev-2 Shared secret");
    expect(shown).toContain("dev-3 Revoked");
    // Revoke for every machine but the revoked one.
    expect(shown.match(/Revoke…/g)?.length).toBe(2);
    expect(shown).toContain("New join code");
  });

  test("a hub that refuses the shared secret says so", () => {
    expect(view({shared_secret: "refused", machines: []})).toContain("The hub refuses its shared secret");
    expect(view({shared_secret: "accepted", machines: []})).toContain("start the hub with --refuse-shared-secret");
  });
});
