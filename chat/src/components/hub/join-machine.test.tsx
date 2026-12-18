import {describe, expect, test} from "bun:test";
import {renderToStaticMarkup} from "react-dom/server";
import {CODE_MASK} from "@/lib/hub-join";
import {JoinSteps} from "./join-machine";

const CODE = "ajc1_9F3A51C0DE7B44E2";
const lan = {url: "http://192.168.9.210:3290/hooks", interface: "eth0"};
const vpn = {url: "http://100.116.90.98:3290/hooks", interface: "tailscale0"};

// The text of html, without its tags.
const text = (html: string) => html.replace(/<[^>]+>/g, " ").replaceAll("&#x27;", "'").replaceAll("&lt;", "<").replaceAll("&gt;", ">").replace(/\s+/g, " ");

describe("JoinSteps", () => {
  test("the hub's URLs to pick from, the first picked, and the code masked", () => {
    const html = renderToStaticMarkup(<JoinSteps root="https://hub.example.com" info={{urls: [lan, vpn]}} code={CODE} />);
    const shown = text(html);
    expect(html).not.toContain(CODE);
    expect(shown).toContain("http://192.168.9.210:3290/hooks · eth0");
    expect(shown).toContain("http://100.116.90.98:3290/hooks · tailscale0");
    expect(shown).toContain(`AGENTAPI_HUB_JOIN_CODE='${CODE_MASK}' agentapi hub join http://192.168.9.210:3290/hooks --public-url 'http://{ip}:{port}'`);
    expect(shown).toContain(`The join code: \`${CODE_MASK}\``);
    expect(shown).toContain("Show the code");
    expect(shown).toContain("The join code works once, within an hour, and gives the machine a key of its own");
    expect(shown).toContain("{ip} is the machine's address on the route to the hub");
    expect(shown).toContain("so the hub follows the machine when it gets another address");
    expect(shown).not.toContain("{port}' --allow-update");
  });

  test("no code from the hub: a placeholder, and where to make one", () => {
    const shown = text(renderToStaticMarkup(<JoinSteps root="" info={{urls: [lan]}} />));
    expect(shown).toContain("AGENTAPI_HUB_JOIN_CODE='<join code>' agentapi hub join");
    expect(shown).toContain("The hub made no join code: make one in Hub settings → Machines.");
    expect(shown).not.toContain("Show the code");
  });

  test("no address found: the page's own, and what it takes", () => {
    const shown = text(renderToStaticMarkup(<JoinSteps root="http://hub.vpn:3290" info={{urls: []}} code={CODE} />));
    expect(shown).toContain("agentapi hub join http://hub.vpn:3290/hooks");
    expect(shown).toContain("The hub found no address of its machine, so this is the page's address: it works only without a sign-in page in front");
  });
});
