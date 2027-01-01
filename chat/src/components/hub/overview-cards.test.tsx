import {describe, expect, test} from "bun:test";
import {renderToStaticMarkup} from "react-dom/server";
import type {HubInstance, InstanceUpdate} from "@/lib/hub";
import {hubInstance, summary, update} from "@/lib/hub-fixtures";
import {VersionsBody} from "./overview-cards";

const running = (id: string, version: string, hostname: string, overrides: Partial<HubInstance> = {}): HubInstance =>
  hubInstance(id, {server_id: "s", hostname, agentapi_version: version, ...overrides});

// The text of html, without its tags; a machine's name, in an element of
// its own (data-hub-host), reads as part of its sentence.
const text = (html: string) =>
  html
    .replace(/<span data-hub-host(="[^"]*")?>([^<]*)<\/span>/g, "$2")
    .replace(/<[^>]+>/g, " ").replaceAll("&#x27;", "'").replace(/\s+/g, " ");

describe("VersionsBody", () => {
  const instances = [
    running("a", "6.6.1", "dev-2"),
    running("b", "6.6.1", "dev-1"),
    running("c", "7.1.0", "dev-3"),
    running("d", "7.0.0", "dev-3"),
    running("e", "6.2.0", "dev-4", {connection: "stopped", state: "stopped"}),
  ];

  test("counts each version and those older than the hub, and says how to update them", () => {
    const html = renderToStaticMarkup(<VersionsBody root="" instances={instances} hubVersion="7.1.0" />);
    const shown = text(html);
    expect(shown).toContain("the hub runs v7.1.0");
    expect(shown).toContain("Older than the hub 3 of 4 connected agents");
    expect(shown).toContain("v7.1.0 the hub's dev-3 1 v7.0.0 older dev-3 1 v6.6.1 older dev-1, dev-2 2");
    expect(shown).not.toContain("v6.2.0");
    expect(shown).toContain("sudo agentapi update --restart");
    expect(shown).toContain("sudo agentapi update --restart on each machine");
  });

  test("with every agent on the hub's version, there is nothing to update", () => {
    const html = renderToStaticMarkup(<VersionsBody root="" instances={[running("c", "7.1.0", "dev-3")]} hubVersion="7.1.0" />);
    expect(text(html)).toContain("Older than the hub 0 of 1 connected agent");
    expect(html).not.toContain("sudo agentapi update");
  });

  test("a development build of the hub tells no version older", () => {
    const html = renderToStaticMarkup(<VersionsBody root="" instances={instances} hubVersion="0.0.0-dev" />);
    expect(text(html)).toContain("The hub is a development build");
    expect(html).not.toContain("Older than the hub");
    expect(html).not.toContain(">older</span>");
    expect(html).not.toContain("sudo agentapi update");
  });

  // An instance whose summary says how it updates through its API.
  const updating = (id: string, version: string, hostname: string, given: Partial<InstanceUpdate>): HubInstance =>
    running(id, version, hostname, {
      summary: summary({
        instance: {id, server_id: "s", agent_type: "claude", transport: "native", agentapi_version: version},
        update: update(given),
      }),
    });

  test("the older agents it can update get a button; the others, why, and how to update them by hand", () => {
    const html = renderToStaticMarkup(
      <VersionsBody
        root=""
        instances={[
          updating("a", "7.0.0", "dev-1", {}),
          updating("b", "7.0.0", "dev-2", {blocked: "can't replace /usr/local/bin/agentapi"}),
          updating("c", "7.0.0", "dev-3", {allowed: false}),
          running("d", "6.6.1", "dev-4"),
          updating("e", "7.1.0", "dev-5", {}),
        ]}
        hubVersion="7.1.0"
      />,
    );
    const shown = text(html);
    expect(shown).toContain("Update the older ones");
    expect(shown).toContain("1 of 4 can update from here; each waits for its task to finish.");
    expect(shown).toContain(
      "Can't update from here: 1 needs a one-time setup (dev-2); 1 has updates from the hub off (dev-3); 1 runs a version from before updates from the hub.",
    );
    expect(shown).toContain("sudo agentapi update --restart");
  });

  test("with every older agent updating from here, no hint", () => {
    const html = renderToStaticMarkup(<VersionsBody root="" instances={[updating("a", "7.0.0", "dev-1", {}), updating("b", "6.6.1", "dev-1", {state: "failed"})]} hubVersion="7.1.0" />);
    expect(text(html)).toContain("2 of 2 can update from here");
    expect(html).not.toContain("Can't update from here");
    expect(html).not.toContain("sudo agentapi update");
  });

  test("updates under way count, without a button once none is left to ask", () => {
    const html = renderToStaticMarkup(
      <VersionsBody root="" instances={[updating("a", "7.0.0", "dev-1", {state: "waiting"}), updating("b", "7.0.0", "dev-1", {state: "downloading"})]} hubVersion="7.1.0" />,
    );
    expect(text(html)).toContain("2 updating now.");
    expect(html).not.toContain("Update the older ones");
  });
});
