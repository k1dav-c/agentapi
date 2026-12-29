import {describe, expect, test} from "bun:test";
import {
  CODE_MASK,
  CODE_PLACEHOLDER,
  fetchJoinInfo,
  newJoinCode,
  joinChoices,
  joinCommand,
  joinPrompt,
  type JoinInfo,
  type JoinOptions,
} from "./hub-join";

const CODE = "ajc1_9F3A51C0DE7B44E2";
const lan = {url: "http://192.168.9.210:3290/hooks", interface: "eth0"};
const vpn = {url: "http://100.116.90.98:3290/hooks", interface: "tailscale0"};
const options = (overrides: Partial<JoinOptions> = {}): JoinOptions => ({hub: lan, others: [vpn], code: CODE, allowUpdate: false, masked: false, ...overrides});

describe("fetchJoinInfo", () => {
  const answer = (status: number, body: unknown) => (async () => new Response(JSON.stringify(body), {status})) as unknown as typeof fetch;

  test("the hub's URLs, never its shared secret", async () => {
    let asked = "";
    const fetcher = (async (url: string) => {
      asked = url;
      return new Response(JSON.stringify({urls: [lan, vpn], secret: "shared", secret_shown: true}));
    }) as unknown as typeof fetch;
    expect(await fetchJoinInfo("http://hub:3290", fetcher)).toEqual({urls: [lan, vpn]});
    expect(asked).toBe("http://hub:3290/api/join");
  });

  test("the hub's reason, when it refuses", async () => {
    await expect(fetchJoinInfo("", answer(401, {error: "sign in to the hub"}))).rejects.toThrow("sign in to the hub");
  });
});

describe("newJoinCode", () => {
  test("a code from the hub, for one machine when named", async () => {
    let asked: RequestInit | undefined;
    const fetcher = (async (_url: string, init: RequestInit) => {
      asked = init;
      return new Response(JSON.stringify({code: CODE, machine: "dev-1", expires_at: "2026-12-18T11:00:00Z"}), {status: 201});
    }) as unknown as typeof fetch;
    expect(await newJoinCode("", "dev-1", fetcher)).toEqual({code: CODE, machine: "dev-1", expires_at: "2026-12-18T11:00:00Z"});
    expect(asked?.method).toBe("POST");
    expect(asked?.body).toBe(JSON.stringify({machine: "dev-1"}));
  });

  test("an error, when the hub refuses without saying why", async () => {
    const fetcher = (async () => new Response("{}", {status: 401})) as unknown as typeof fetch;
    await expect(newJoinCode("", undefined, fetcher)).rejects.toThrow("401");
  });
});

describe("joinChoices", () => {
  test("the hub's URLs, else the page's own address", () => {
    const info: JoinInfo = {urls: [lan, vpn]};
    expect(joinChoices(info, "https://hub.example.com")).toEqual([lan, vpn]);
    expect(joinChoices({urls: []}, "https://hub.example.com")).toEqual([{url: "https://hub.example.com/hooks"}]);
    expect(joinChoices(undefined, "http://hub.vpn:3290")).toEqual([{url: "http://hub.vpn:3290/hooks"}]);
  });
});

describe("joinCommand", () => {
  test("the URL picked, with the code through the environment", () => {
    expect(joinCommand(options())).toBe(
      `AGENTAPI_HUB_JOIN_CODE='${CODE}' agentapi hub join http://192.168.9.210:3290/hooks --public-url 'http://{ip}:{port}'`,
    );
    expect(joinCommand(options({hub: vpn, others: [lan]}))).toContain("agentapi hub join http://100.116.90.98:3290/hooks ");
  });

  test("--allow-update, when the hub may update the machine", () => {
    expect(joinCommand(options({allowUpdate: true}))).toEndWith("--public-url 'http://{ip}:{port}' --allow-update");
    expect(joinCommand(options())).not.toContain("--allow-update");
  });

  test("a placeholder for a code the hub didn't make", () => {
    expect(joinCommand(options({code: undefined}))).toStartWith(`AGENTAPI_HUB_JOIN_CODE='${CODE_PLACEHOLDER}' agentapi hub join`);
  });

  test("a code quoted for the shell", () => {
    expect(joinCommand(options({code: "it's $HOME"}))).toStartWith(`AGENTAPI_HUB_JOIN_CODE='it'\\''s $HOME' agentapi`);
  });

  test("masked, the code never shows", () => {
    const masked = joinCommand(options({masked: true}));
    expect(masked).not.toContain(CODE);
    expect(masked).toStartWith(`AGENTAPI_HUB_JOIN_CODE='${CODE_MASK}' agentapi hub join`);
  });
});

describe("joinPrompt", () => {
  test("the values the skill asks for, and the steps with the URL picked", () => {
    const prompt = joinPrompt(options());
    expect(prompt).toStartWith("Join this machine's Tendyard instances to my Tendyard hub (agentapi hub join). If the agentapi-hub-join skill is available, follow it");
    expect(prompt).toContain(
      "- The hub's webhook URL: http://192.168.9.210:3290/hooks (the hub's eth0). If this machine isn't on that network, use http://100.116.90.98:3290/hooks (tailscale0) instead",
    );
    expect(prompt).toContain(`- The join code: \`${CODE}\`. It works once, within an hour. Pass it to agentapi hub join only through the environment`);
    expect(prompt).toContain("- Where the hub reaches this machine: --public-url 'http://{ip}:{port}', exactly as written. Don't look up the IP:");
    expect(prompt).toContain("follows it when the address changes");
    expect(prompt).not.toContain("hostname -I");
    expect(prompt).not.toContain("<IP>");
    expect(prompt).not.toContain("run sudo agentapi update first");
    expect(prompt).toContain("curl -s -o /dev/null -w '%{http_code}\\n' -X POST http://192.168.9.210:3290/hooks\n");
    expect(prompt).toContain(`AGENTAPI_HUB_JOIN_CODE='${CODE}' agentapi hub join http://192.168.9.210:3290/hooks --public-url 'http://{ip}:{port}'\n`);
    expect(prompt).toContain("It prints the address {ip} stands for now.");
    expect(prompt).toContain("3. agentapi hub status: each running instance should report to http://192.168.9.210:3290/hooks.");
    expect(prompt).not.toContain("allowed-hosts");
    expect(prompt).toContain("the address join printed for {ip}");
    expect(prompt).toContain("Rules: don't restart or stop any instance");
    expect(prompt).toContain("Don't print, log or commit the join code");
  });

  test("one URL: nothing else to try", () => {
    const prompt = joinPrompt(options({hub: {url: "http://hub.vpn:3290/hooks"}, others: []}));
    expect(prompt).toContain("- The hub's webhook URL: http://hub.vpn:3290/hooks.\n");
    expect(prompt).toContain("Then stop and tell me.");
    expect(prompt).not.toContain("try the other URL");
  });

  test("several others: the one the machine reaches", () => {
    const wlan = {url: "http://10.0.0.5:3290/hooks", interface: "wlan0"};
    expect(joinPrompt(options({others: [wlan, vpn]}))).toContain(
      "use the one it reaches of http://10.0.0.5:3290/hooks (wlan0), http://100.116.90.98:3290/hooks (tailscale0) instead",
    );
  });

  test("updates from the hub: --allow-update and the one-time setup, asked first", () => {
    const prompt = joinPrompt(options({allowUpdate: true}));
    expect(prompt).toContain("- Updates from the hub: yes, join with --allow-update");
    expect(prompt).not.toContain("run sudo agentapi update first");
    expect(prompt).toContain("--public-url 'http://{ip}:{port}' --allow-update\n");
    expect(prompt).toContain("explain the one-time setup it prints");
    expect(prompt).toContain("ask me before you run it");
    expect(prompt).not.toContain("state-db");
    expect(prompt).toContain("whether the hub can update them");

    const without = joinPrompt(options());
    expect(without).toContain("- Updates from the hub: no, join without --allow-update.");
    expect(without).not.toContain("state-db");
    expect(without).not.toContain(" --allow-update\n");
  });

  test("no code: the agent asks for one", () => {
    const prompt = joinPrompt(options({code: undefined}));
    expect(prompt).toContain("- The join code: ask me for one (Hub settings → Machines → New join code).");
    expect(prompt).toContain(`AGENTAPI_HUB_JOIN_CODE='${CODE_PLACEHOLDER}' agentapi hub join`);
  });

  test("masked, the code never shows", () => {
    for (const allowUpdate of [false, true]) {
      const masked = joinPrompt(options({allowUpdate, masked: true}));
      expect(masked).not.toContain(CODE);
      expect(masked).toContain(`- The join code: \`${CODE_MASK}\`.`);
      expect(masked).toContain(`AGENTAPI_HUB_JOIN_CODE='${CODE_MASK}'`);
    }
  });
});
