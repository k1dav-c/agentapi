// Where the hub's page is, as the browser's history has it: the agent open
// beside the list (the address's #id), and whether a page of the hub's own,
// Issues, Tasks or a phone's Inbox, is open (an agent opened from it keeps
// it open below).
//
// Each agent opened is a page of its own in the history, so Back (a
// phone's back gesture) returns to the agent before, and from the first to
// the list or to Issues or Tasks. Closing an agent returns there at once,
// past them all; home returns to the list and its overview, past Issues or
// Tasks too. Each of the two is a page of its own, one in the other's
// place: Back closes it. The address stays the list's while one is open, so
// the agents' (#id) keep working; a reload keeps what was open.

// HubPage is a page of the hub's own, in the overview's place.
export type HubPage = "issues" | "tasks" | "inbox";

export interface HubRoute {
  // The agent open beside the list, if any.
  agent: string | undefined;
  // The Issues page is open: shown, or below the agent.
  issues: boolean;
  // The Tasks page is.
  tasks?: boolean;
  // The Inbox is: what waits for you, where the overview has no room.
  inbox?: boolean;
}

// The pages of the history the hub pushes.
type HubEntry = {hub: HubPage} | {hub: "agent"; depth: number; issues?: true; tasks?: true; inbox?: true};

export interface RouteWindow {
  history: Pick<History, "state" | "pushState" | "replaceState" | "go" | "back">;
  location: Pick<Location, "hash" | "pathname" | "search">;
}

function hubOf(state: unknown): unknown {
  return typeof state === "object" && state !== null ? (state as {hub?: unknown}).hub : undefined;
}

// agentDepth is how many agents opened from the hub lead to the page of the
// browser's history in state: 0 for the list or Issues. A page an older
// hub opened an agent in says no depth; it is one.
export function agentDepth(state: unknown): number {
  if (hubOf(state) !== "agent") return 0;
  const depth = (state as {depth?: unknown}).depth;
  return typeof depth === "number" && Number.isInteger(depth) && depth > 0 ? depth : 1;
}

// routeOf is the route of a page of the history: its state, and its
// address's hash.
export function routeOf(state: unknown, hash: string): HubRoute {
  let agent: string | undefined;
  try {
    agent = decodeURIComponent(hash.slice(1)) || undefined;
  } catch {
    agent = hash.slice(1) || undefined;
  }
  const hub = hubOf(state);
  const open = (page: HubPage) => hub === page || (hub === "agent" && (state as Record<string, unknown>)[page] === true);
  return {agent, issues: open("issues"), ...(open("tasks") && {tasks: true}), ...(open("inbox") && {inbox: true})};
}

// pageOf is the hub's own page route has open, shown or below the agent.
function pageOf(route: HubRoute): HubPage | undefined {
  return route.issues ? "issues" : route.tasks ? "tasks" : route.inbox ? "inbox" : undefined;
}

export interface HubRouter {
  get: () => HubRoute;
  subscribe: (listener: () => void) => () => void;
  // select opens an agent, or closes the one open (undefined).
  select: (id: string | undefined) => void;
  // openIssues shows Issues: from an agent opened from it, the page below;
  // from another, past the agents first; in Tasks' place, when that is open.
  openIssues: () => void;
  // openInbox shows the Inbox.
  openInbox: () => void;
  // closePage closes Issues, Tasks or the Inbox when it shows (not below an agent).
  closePage: () => void;
  // toggleIssues and toggleTasks are the list header's buttons: each closes
  // its page when it shows, shows it otherwise.
  toggleIssues: () => void;
  toggleTasks: () => void;
  // home returns to the list and its overview: past the agents open and
  // Issues or Tasks below them.
  home: () => void;
  // popped is told of each popstate: Back or Forward, or a go of the
  // router's own.
  popped: () => void;
}

export function createHubRouter(win: RouteWindow): HubRouter {
  const read = () => routeOf(win.history.state, win.location.hash);
  let route = read();
  const listeners = new Set<() => void>();
  const update = () => {
    const next = read();
    if (next.agent === route.agent && pageOf(next) === pageOf(route)) return;
    route = next;
    for (const listener of listeners) listener();
  };
  const here = () => win.location.pathname + win.location.search;
  const push = (entry: HubEntry, url?: string) => {
    win.history.pushState(entry, "", url);
    update();
  };
  // closing: a go past the agents is on its way to the page below them;
  // then is what to do there.
  let closing = false;
  let then: (() => void) | undefined;
  const pastAgents = (depth: number, next?: () => void) => {
    closing = true;
    then = next;
    win.history.go(-depth);
  };
  // showPage shows page with no agent open: in the place of the other.
  const showPage = (page: HubPage) => {
    const open = pageOf(route);
    if (open === page) return;
    if (!open) return push({hub: page});
    win.history.replaceState({hub: page} satisfies HubEntry, "", here());
    update();
  };

  const select = (id: string | undefined) => {
    const depth = agentDepth(win.history.state);
    if (id) {
      if (route.agent === id) return;
      const page = pageOf(route);
      push({hub: "agent", depth: depth + 1, ...(page && {[page]: true as const})}, `#${encodeURIComponent(id)}`);
    } else if (!route.agent) {
      return;
    } else if (depth > 0) {
      pastAgents(depth);
    } else {
      // Opened at the agent's address (a bookmark, a reload of an older
      // hub's page): the list replaces it.
      win.history.replaceState(null, "", here());
      update();
    }
  };

  const openPage = (page: HubPage) => {
    if (!route.agent) return showPage(page);
    if (pageOf(route) === page) return select(undefined);
    const depth = agentDepth(win.history.state);
    if (depth > 0) return pastAgents(depth, () => showPage(page));
    win.history.replaceState(null, "", here());
    update();
    showPage(page);
  };

  const closePage = () => {
    if (pageOf(route) && !route.agent) win.history.back();
  };
  const togglePage = (page: HubPage) => (pageOf(route) === page && !route.agent ? closePage() : openPage(page));

  const home = () => {
    const depth = agentDepth(win.history.state);
    if (route.agent && depth === 0) {
      // Opened at the agent's address: the list replaces it.
      win.history.replaceState(null, "", here());
      update();
      return;
    }
    // Issues or Tasks, shown or below the agents, is one page more.
    const pages = depth + (pageOf(route) ? 1 : 0);
    if (pages > 0) pastAgents(pages);
  };

  return {
    get: () => route,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    select,
    openIssues: () => openPage("issues"),
    openInbox: () => openPage("inbox"),
    closePage,
    toggleIssues: () => togglePage("issues"),
    toggleTasks: () => togglePage("tasks"),
    home,
    popped: () => {
      if (closing) {
        closing = false;
        // A page opened at an agent's address has it in the page the close
        // lands on: the list replaces it.
        if (win.location.hash) win.history.replaceState(win.history.state, "", here());
      }
      update();
      const next = then;
      then = undefined;
      next?.();
    },
  };
}
