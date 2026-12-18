// Joining a machine to the hub from its page (the Add dialog, an empty
// hub's guide): where machines reach the hub (GET /api/join), and, for the
// URL picked, the command to run on the machine and a prompt for an agent
// there.

import type {HubWire} from "./hub";

// JoinURL is a URL machines join the hub by, with the interface of its
// address on the hub's machine; none for the address the hub binds.
export type JoinURL = HubWire["JoinURL"];

// JoinInfo is GET /api/join: the URLs machines reach the hub by. The page
// joins machines with a join code, never the hub's shared secret, which
// the hub still sends for agentapi hub join --secret.
export type JoinInfo = Pick<HubWire["JoinInfo"], "urls">;

// fetchJoinInfo asks the hub where machines reach it, each time the page
// shows the steps.
export async function fetchJoinInfo(root: string, fetcher: typeof fetch = fetch): Promise<JoinInfo> {
  const response = await fetcher(`${root}/api/join`, {credentials: "same-origin", cache: "no-store"});
  if (!response.ok) throw new Error(`The hub answered ${response.status}.`);
  const body = (await response.json()) as {urls?: unknown};
  const urls = Array.isArray(body.urls) ? body.urls.filter((u): u is JoinURL => typeof u?.url === "string" && u.url !== "") : [];
  return {urls};
}

// JoinCode is a join code the hub made (POST /api/machines/join-codes):
// it gives one machine a key of its own, once, within an hour.
export type JoinCode = HubWire["JoinCodeBody"];

// newJoinCode has the hub make a join code, for machine alone when set.
export async function newJoinCode(root: string, machine?: string, fetcher: typeof fetch = fetch): Promise<JoinCode> {
  const response = await fetcher(`${root}/api/machines/join-codes`, {
    method: "POST",
    credentials: "same-origin",
    cache: "no-store",
    headers: {"Content-Type": "application/json"},
    body: JSON.stringify(machine ? {machine} : {}),
  });
  if (!response.ok) throw new Error(`The hub answered ${response.status}.`);
  const body = (await response.json()) as Partial<JoinCode>;
  if (typeof body.code !== "string" || body.code === "") throw new Error("The hub made no join code.");
  return {code: body.code, machine: body.machine, expires_at: String(body.expires_at ?? "")};
}

// joinChoices are the URLs to pick from: the hub's, the likeliest first;
// when it found none (or didn't answer), the page's own address.
export function joinChoices(info: JoinInfo | undefined, root: string): JoinURL[] {
  return info?.urls.length ? info.urls : [{url: `${root}/hooks`}];
}

// PUBLIC_URL is where the hub reaches the machine's AgentAPIs: {ip} is the
// machine's address on the route to the hub, which each AgentAPI looks up
// again while it runs, so the hub follows it when DHCP gives the machine
// another; {port} is each AgentAPI's port.
export const PUBLIC_URL = "http://{ip}:{port}";

// What shows in place of the join code, and what stands for one the hub
// didn't make.
export const CODE_MASK = "••••••••";
export const CODE_PLACEHOLDER = "<join code>";

export type JoinOptions = {
  // The URL the machine joins by; others are the hub's other URLs, for a
  // machine on another network.
  hub: JoinURL;
  others: JoinURL[];
  // The join code; none when the hub didn't make one.
  code?: string;
  // allowUpdate lets the hub update the machine's AgentAPIs.
  allowUpdate: boolean;
  // masked shows CODE_MASK in place of the code, for the screen.
  masked: boolean;
};

const shellQuote = (text: string) => `'${text.replaceAll("'", `'\\''`)}'`;
// shellWord is text as one word of a shell command, quoted if it must be.
const shellWord = (text: string) => (/^[\w@%+=:,./~-]+$/.test(text) ? text : shellQuote(text));

function codeText({code, masked}: JoinOptions): string | undefined {
  if (code === undefined) return undefined;
  return masked ? CODE_MASK : code;
}

// joinCommand is the command to run on the machine. The code goes in
// through the environment, where agentapi hub join takes it from.
export function joinCommand(options: JoinOptions): string {
  const code = shellQuote(codeText(options) ?? CODE_PLACEHOLDER);
  const update = options.allowUpdate ? " --allow-update" : "";
  return `AGENTAPI_HUB_JOIN_CODE=${code} agentapi hub join ${shellWord(options.hub.url)} --public-url ${shellQuote(PUBLIC_URL)}${update}`;
}

const named = (url: JoinURL) => (url.interface ? `${url.url} (${url.interface})` : url.url);

// joinPrompt is what an agent on the machine needs to join it, as the
// agentapi-hub-join skill asks for it, with the steps for an agent without
// the skill and what it must not do: restart an AgentAPI (one runs it), or
// show the code or the key it gets.
export function joinPrompt(options: JoinOptions): string {
  const {hub, others, allowUpdate} = options;
  const url = shellWord(hub.url);
  const code = codeText(options);
  const alternatives = others.map(named);
  const otherURL = alternatives.length === 1 ? alternatives[0] : `the one it reaches of ${alternatives.join(", ")}`;
  const lines = [
    "Join this machine's Tendyard instances to my Tendyard hub (agentapi hub join). If the agentapi-hub-join skill is available, follow it; here are the values it asks for:",
    `- The hub's webhook URL: ${hub.url}${hub.interface ? ` (the hub's ${hub.interface})` : ""}.` +
      (alternatives.length > 0 ? ` If this machine isn't on that network, use ${otherURL} instead, in the steps below too.` : ""),
    code === undefined
      ? "- The join code: ask me for one (Hub settings → Machines → New join code). It works once, within an hour. Pass it to agentapi hub join only through the environment; never print it, or write it to a file or a commit."
      : `- The join code: \`${code}\`. It works once, within an hour. Pass it to agentapi hub join only through the environment; never print it, or write it to a file or a commit.`,
    `- Where the hub reaches this machine: --public-url '${PUBLIC_URL}', exactly as written. Don't look up the IP: each instance fills in {ip} with this machine's address on the route to the hub, and follows it when the address changes, and {port} with its port.`,
    allowUpdate ? "- Updates from the hub: yes, join with --allow-update (see Updates below)." : "- Updates from the hub: no, join without --allow-update.",
    "",
    "Steps:",
    "1. Check that this machine reaches the hub; it must answer 401:",
    `   curl -s -o /dev/null -w '%{http_code}\\n' -X POST ${url}`,
    alternatives.length > 0
      ? "   000 or a timeout: no route to the hub, so try the other URL above. 302, 303 or an HTML page: a sign-in page is in the way. If none answers 401, stop and tell me."
      : "   000 or a timeout: no route to the hub. 302, 303 or an HTML page: a sign-in page is in the way. Then stop and tell me.",
    "2. Join. It trades the code for this machine's own key and sends the hub a signed test event; if that fails, follow its message, and don't use --no-check. A used or expired code needs a new one from me:",
    `   AGENTAPI_HUB_JOIN_CODE=${shellQuote(code ?? CODE_PLACEHOLDER)} agentapi hub join ${url} --public-url ${shellQuote(PUBLIC_URL)}${allowUpdate ? " --allow-update" : ""}`,
    "   It prints the address {ip} stands for now.",
    `3. agentapi hub status: each running instance should report to ${hub.url}.`,
  ];
  if (allowUpdate) {
    lines.push(
      "",
      "Updates: if join prints that the hub can't update them yet because it can't replace its binary, explain the one-time setup it prints (it copies the binary to ~/.local/bin and leaves a symlink in its place, with sudo) and ask me before you run it.",
    );
  }
  lines.push(
    "",
    "Rules: don't restart or stop any instance (one of them runs this conversation); list the ones that need a restart and let me decide. Don't print, log or commit the join code, or the key join writes to ~/.agentapi/config.yaml.",
    "",
    `Report: the hub URL you used, the address join printed for {ip}, agentapi --version, each instance's join result, ${allowUpdate ? "whether the hub can update them, " : ""}and which ones need a restart.`,
  );
  return lines.join("\n");
}
