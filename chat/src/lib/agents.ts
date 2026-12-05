// The agents Tendyard runs, as servers report them: one table with what the
// chat shows of each. Adding an agent is adding its entry here.

// A color as the page draws it (a CSS value) and as the tab icon does,
// which can't read the page's CSS variables.
export interface Tint {
  css: string;
  literal: string;
}

// A path of a mark: its fill is a color, or a tint that follows the page.
export interface MarkPath {
  fill: string | Tint;
  d: string;
}

// An agent's logo.
export interface Mark {
  viewBox: string;
  paths: readonly MarkPath[];
}

export interface AgentInfo {
  // name is what people read.
  name: string;
  // mark is the agent's logo; an agent without one is a tinted square.
  mark?: Mark;
  // tint is the square's color (DEFAULT_TINT when unset).
  tint?: Tint;
  // login is the command that logs the agent in, in a terminal, when the
  // agent isn't asking for one (then its login card says).
  login?: string;
  // updatesOnRestart: restarting the agent updates it to its latest
  // release first.
  updatesOnRestart?: boolean;
  // listedAsOther: the hub's list filters it with the agents it doesn't
  // know rather than by a chip of its own.
  listedAsOther?: boolean;
  // program is the name a launcher runs the agent by, and what the hub's
  // Issues call it, where that isn't its type.
  program?: {id: string; name: string};
}

// Claude's orange. Drawn in --agent-claude on the page, which is a shade
// lighter in the dark theme.
const CLAUDE_TINT: Tint = {css: "var(--agent-claude)", literal: "#d97757"};

// The text color, so a one-color mark follows the theme; light on the tab
// icon's dark tile.
const TEXT_TINT: Tint = {css: "currentColor", literal: "#e8eaf0"};

export const DEFAULT_TINT: Tint = {css: "var(--foreground)", literal: "#e8eaf0"};

// Tendyard runs Claude Code, Codex, Pi and Antigravity CLI (agy); "custom"
// is native-demo.
export const AGENTS = {
  claude: {
    name: "Claude Code",
    // The Claude logo, the starburst in Claude's orange (simple-icons, CC0).
    mark: {
      viewBox: "0 0 24 24",
      paths: [{fill: CLAUDE_TINT, d: "m4.7144 15.9555 4.7174-2.6471.079-.2307-.079-.1275h-.2307l-.7893-.0486-2.6956-.0729-2.3375-.0971-2.2646-.1214-.5707-.1215-.5343-.7042.0546-.3522.4797-.3218.686.0608 1.5179.1032 2.2767.1578 1.6514.0972 2.4468.255h.3886l.0546-.1579-.1336-.0971-.1032-.0972L6.973 9.8356l-2.55-1.6879-1.3356-.9714-.7225-.4918-.3643-.4614-.1578-1.0078.6557-.7225.8803.0607.2246.0607.8925.686 1.9064 1.4754 2.4893 1.8336.3643.3035.1457-.1032.0182-.0728-.164-.2733-1.3539-2.4467-1.445-2.4893-.6435-1.032-.17-.6194c-.0607-.255-.1032-.4674-.1032-.7285L6.287.1335 6.6997 0l.9957.1336.419.3642.6192 1.4147 1.0018 2.2282 1.5543 3.0296.4553.8985.2429.8318.091.255h.1579v-.1457l.1275-1.706.2368-2.0947.2307-2.6957.0789-.7589.3764-.9107.7468-.4918.5828.2793.4797.686-.0668.4433-.2853 1.8517-.5586 2.9021-.3643 1.9429h.2125l.2429-.2429.9835-1.3053 1.6514-2.0643.7286-.8196.85-.9046.5464-.4311h1.0321l.759 1.1293-.34 1.1657-1.0625 1.3478-.8804 1.1414-1.2628 1.7-.7893 1.36.0729.1093.1882-.0183 2.8535-.607 1.5421-.2794 1.8396-.3157.8318.3886.091.3946-.3278.8075-1.967.4857-2.3072.4614-3.4364.8136-.0425.0304.0486.0607 1.5482.1457.6618.0364h1.621l3.0175.2247.7892.522.4736.6376-.079.4857-1.2142.6193-1.6393-.3886-3.825-.9107-1.3113-.3279h-.1822v.1093l1.0929 1.0686 2.0035 1.8092 2.5075 2.3314.1275.5768-.3218.4554-.34-.0486-2.2039-1.6575-.85-.7468-1.9246-1.621h-.1275v.17l.4432.6496 2.3436 3.5214.1214 1.0807-.17.3521-.6071.2125-.6679-.1214-1.3721-1.9246L14.38 17.959l-1.1414-1.9428-.1397.079-.674 7.2552-.3156.3703-.7286.2793-.6071-.4614-.3218-.7468.3218-1.4753.3886-1.9246.3157-1.53.2853-1.9004.17-.6314-.0121-.0425-.1397.0182-1.4328 1.9672-2.1796 2.9446-1.7243 1.8456-.4128.164-.7164-.3704.0667-.6618.4008-.5889 2.386-3.0357 1.4389-1.882.929-1.0868-.0062-.1579h-.0546l-6.3385 4.1164-1.1293.1457-.4857-.4554.0608-.7467.2307-.2429 1.9064-1.3114Z"}],
    },
    tint: CLAUDE_TINT,
    login: "claude auth login",
    // `claude update`.
    updatesOnRestart: true,
  },
  codex: {
    name: "Codex",
    // The OpenAI logo, as on Codex's own pages, in one color.
    mark: {
      viewBox: "0 0 24 24",
      paths: [{fill: TEXT_TINT, d: "M22.418 9.822a5.903 5.903 0 0 0-.52-4.91 6.1 6.1 0 0 0-2.822-2.513 6.204 6.204 0 0 0-3.78-.389A6.055 6.055 0 0 0 13.232.518 6.129 6.129 0 0 0 10.726 0a6.185 6.185 0 0 0-3.615 1.153A6.052 6.052 0 0 0 4.88 4.187a6.102 6.102 0 0 0-2.344 1.018A6.008 6.008 0 0 0 .828 7.087a5.981 5.981 0 0 0 .754 7.09 5.904 5.904 0 0 0 .52 4.911 6.101 6.101 0 0 0 2.821 2.513 6.205 6.205 0 0 0 3.78.389 6.057 6.057 0 0 0 2.065 1.492 6.13 6.13 0 0 0 2.505.518 6.185 6.185 0 0 0 3.617-1.154 6.052 6.052 0 0 0 2.232-3.035 6.101 6.101 0 0 0 2.343-1.018 6.009 6.009 0 0 0 1.709-1.883 5.981 5.981 0 0 0-.756-7.088Zm-9.143 12.609a4.583 4.583 0 0 1-2.918-1.04c.037-.02.102-.056.144-.081l4.844-2.76a.783.783 0 0 0 .397-.68v-6.738L17.79 12.3a.072.072 0 0 1 .04.055v5.58a4.473 4.473 0 0 1-1.335 3.176 4.596 4.596 0 0 1-3.219 1.321Zm-9.793-4.127a4.432 4.432 0 0 1-.544-3.014c.036.021.099.06.144.085l4.843 2.76a.796.796 0 0 0 .795 0l5.913-3.369V17.1a.071.071 0 0 1-.029.062L9.708 19.95a4.617 4.617 0 0 1-3.458.447 4.556 4.556 0 0 1-2.768-2.093ZM2.208 7.872A4.527 4.527 0 0 1 4.58 5.9l-.002.164v5.52a.768.768 0 0 0 .397.68l5.913 3.369-2.047 1.166a.075.075 0 0 1-.069.006l-4.896-2.792a4.51 4.51 0 0 1-2.12-2.73 4.45 4.45 0 0 1 .452-3.411Zm16.818 3.861-5.913-3.368 2.047-1.166a.074.074 0 0 1 .07-.006l4.896 2.789a4.526 4.526 0 0 1 1.762 1.815 4.448 4.448 0 0 1-.418 4.808 4.556 4.556 0 0 1-2.049 1.494v-5.686a.767.767 0 0 0-.395-.68Zm2.038-3.025a6.874 6.874 0 0 0-.144-.085l-4.843-2.76a.797.797 0 0 0-.796 0L9.368 9.23V6.9a.072.072 0 0 1 .03-.062l4.895-2.787a4.608 4.608 0 0 1 4.885.207 4.51 4.51 0 0 1 1.599 1.955c.333.788.433 1.654.287 2.496ZM8.255 12.865 6.208 11.7a.071.071 0 0 1-.04-.056v-5.58c0-.854.248-1.69.713-2.412a4.54 4.54 0 0 1 1.913-1.658 4.614 4.614 0 0 1 4.85.616c-.037.02-.102.055-.144.08L8.657 5.452a.782.782 0 0 0-.398.68l-.004 6.734ZM9.367 10.5 12.001 9l2.633 1.5v3L12.001 15l-2.634-1.5v-3Z"}],
    },
    // A device code: Tendyard usually runs without a browser of its own.
    login: "codex login --device-auth",
    // `codex update`.
    updatesOnRestart: true,
  },
  pi: {
    name: "Pi",
    // The Pi logo from pi.dev: a block-letter π in coral, blue and amber.
    mark: {
      viewBox: "0 0 469.43 469.43",
      paths: [
        {fill: "#F09082", d: "M0 0H352.07V234.71H234.71V117.36H0Z"},
        {fill: "#4D9ABF", d: "M0 117.36H117.36V234.71H234.71V352.07H117.36V469.43H0Z"},
        {fill: "#F1BE58", d: "M352.07 234.71H469.43V469.43H352.07Z"},
      ],
    },
    // Pi logs in from its own UI: /login once it runs.
    login: "pi",
    // `pi update --self`.
    updatesOnRestart: true,
  },
  agy: {
    name: "Antigravity CLI",
    // The Gemini sparkle in Gemini's violet (simple-icons, CC0), as agy
    // runs Gemini.
    mark: {
      viewBox: "0 0 24 24",
      paths: [{fill: "#8E75B2", d: "M11.04 19.32Q12 21.51 12 24q0-2.49.93-4.68.96-2.19 2.58-3.81t3.81-2.55Q21.51 12 24 12q-2.49 0-4.68-.93a12.3 12.3 0 0 1-3.81-2.58 12.3 12.3 0 0 1-2.58-3.81Q12 2.49 12 0q0 2.49-.96 4.68-.93 2.19-2.55 3.81a12.3 12.3 0 0 1-3.81 2.58Q2.49 12 0 12q2.49 0 4.68.96 2.19.93 3.81 2.55t2.55 3.81"}],
    },
    // A code to paste: Tendyard usually runs without a browser of its own.
    login: "agy acp --login",
    updatesOnRestart: true,
  },
  custom: {
    name: "Custom",
    listedAsOther: true,
    program: {id: "native-demo", name: "Demo"},
  },
} as const satisfies Record<string, AgentInfo>;

export type KnownAgent = keyof typeof AGENTS;

export type AgentType = KnownAgent | "unknown";

// ListedAgent is an agent the hub's list has a filter chip for.
export type ListedAgent = {[K in KnownAgent]: (typeof AGENTS)[K] extends {listedAsOther: true} ? never : K}[KnownAgent];

// listedAgents are those agents in the table's order.
export const listedAgents = (Object.keys(AGENTS) as KnownAgent[]).filter(
  (agent): agent is ListedAgent => !(AGENTS[agent] as AgentInfo).listedAsOther,
);

// agentInfo is the entry of an agent type; undefined for one this build
// doesn't know.
export function agentInfo(type: string): AgentInfo | undefined {
  return Object.hasOwn(AGENTS, type) ? (AGENTS as Record<string, AgentInfo>)[type] : undefined;
}

// knownAgentName names an agent by its type or the program a launcher runs
// it as (native-demo); undefined for one this build doesn't know, which
// each caller names in its own way.
export function knownAgentName(agent: string): string | undefined {
  const info = agentInfo(agent);
  if (info) return info.name;
  return Object.values(AGENTS as Record<string, AgentInfo>).find((entry) => entry.program?.id === agent)?.program?.name;
}

// parseAgentType is the agent type a server reports: "unknown" for none,
// and "custom" for one this build of the chat doesn't know (a newer
// server), so looking up its name can't fail.
export function parseAgentType(value: string | undefined): AgentType {
  if (!value) return "unknown";
  return agentInfo(value) ? (value as AgentType) : "custom";
}

// updatesOnRestart reports whether restarting the agent updates it to its
// latest release first.
export function updatesOnRestart(type: AgentType): boolean {
  return agentInfo(type)?.updatesOnRestart === true;
}

// loginCommand is the command that logs the agent in, in a terminal.
export function loginCommand(type: AgentType): string | undefined {
  return agentInfo(type)?.login;
}

// agentDisplayName names an agent type, or says fallback for "unknown".
export function agentDisplayName(type: AgentType, fallback: string): string {
  return type === "unknown" ? fallback : (agentInfo(type)?.name ?? fallback);
}
