// Where the hub's page is, as the browser's history has it: the agent open
// beside the list (the address's #id), and which of the hub's own pages is
// open (an agent opened from it keeps it open below). None is the Inbox,
// the hub's home; the list of agents is a page only on a phone, where it
// has no room beside the others.
//
// Each agent opened is a page of its own in the history, so Back (a
// phone's back gesture) returns to the agent before, and from the first to
// the page it was opened from. Closing an agent returns there at once,
// past them all; home returns to the Inbox. Each of the hub's pages takes
// the other's place in the history: Back from any is the Inbox. The address
// stays the hub's while one is open, so the agents' (#id) keep working; a
// reload keeps what was open.

// HubPage is a page of the hub's own besides the Inbox.
export type HubPage = "issues" | "tasks" | "usage" | "agents";

const pages: readonly HubPage[] = ["issues", "tasks", "usage", "agents"];

export interface HubRoute {
  // The agent open beside the list, if any.
  agent: string | undefined;
  // The page open, shown or below the agent; none is the Inbox.
  page?: HubPage;
}

// The pages of the history the hub pushes: an agent's names the page below
// it by a key of its own, as every hub has written it.
type HubEntry = {hub: HubPage} | ({hub: "agent"; depth: number} & Partial<Record<HubPage, true>>);

export interface RouteWindow {
  history: Pick<History, "state" | "pushState" | "replaceState" | "go">;
  location: Pick<Location, "hash" | "pathname" | "search">;
}

function hubOf(state: unknown): unknown {
  return typeof state === "object" && state !== null ? (state as {hub?: unknown}).hub : undefined;
}

// agentDepth is how many agents opened from the hub lead to the page of the
// browser's history in state: 0 for a page of the hub's own. A page an older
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
  const page = pages.find((name) => hub === name || (hub === "agent" && (state as Record<string, unknown>)[name] === true));
  return {agent, ...(page && {page})};
}

export interface HubRouter {
  get: () => HubRoute;
  subscribe: (listener: () => void) => () => void;
  // select opens an agent, or closes the one open (undefined).
  select: (id: string | undefined) => void;
  // open shows a page: from an agent opened from it, the one below; from
  // another, past the agents first; in the place of the page open.
  open: (page: HubPage) => void;
  // closePage returns from the page shown (not below an agent) to the Inbox.
  closePage: () => void;
  // home returns to the Inbox: past the agents open and the page below them.
  home: () => void;
  // popped is told of each popstate: Back or Forward, or a go of the
  // router's own.
  popped: () => void;
}

// How long a go may take before the router stops waiting for it, in ms.
const goWait = 300;

export function createHubRouter(win: RouteWindow, wait = goWait): HubRouter {
  const read = () => routeOf(win.history.state, win.location.hash);
  let route = read();
  const listeners = new Set<() => void>();
  const update = () => {
    const next = read();
    if (next.agent === route.agent && next.page === route.page) return;
    route = next;
    for (const listener of listeners) listener();
  };
  const here = () => win.location.pathname + win.location.search;
  const push = (entry: HubEntry, url?: string) => {
    win.history.pushState(entry, "", url);
    update();
  };
  // leaving: a go past the agents (and the page below them, for home) is on
  // its way to the page to; then is what to do there.
  let leaving: {to: HubPage | undefined; then?: () => void; timer: ReturnType<typeof setTimeout>} | undefined;
  const leave = (steps: number, to: HubPage | undefined, then?: () => void) => {
    clearTimeout(leaving?.timer);
    // The browser says nothing of a go it doesn't make: past the start of
    // the history, which keeps only the last 50 pages or so, or within a
    // chat's frame, whose pages count among them.
    leaving = {to, then, timer: setTimeout(arrive, wait)};
    win.history.go(-steps);
  };
  // arrive ends a go where it was meant to: the page the browser is on
  // becomes it, if it is another.
  const arrive = () => {
    if (!leaving) return;
    const {to, then, timer} = leaving;
    leaving = undefined;
    clearTimeout(timer);
    const {state} = win.history;
    if (agentDepth(state) > 0 || routeOf(state, "").page !== to) {
      win.history.replaceState(to ? ({hub: to} satisfies HubEntry) : null, "", here());
    } else if (win.location.hash) {
      // A page opened at an agent's address has it in the page the go
      // lands on: the list replaces it.
      win.history.replaceState(state, "", here());
    }
    update();
    then?.();
  };
  // showPage shows page with no agent open: in the place of the other.
  const showPage = (page: HubPage) => {
    const open = route.page;
    if (open === page) return;
    if (!open) return push({hub: page});
    win.history.replaceState({hub: page} satisfies HubEntry, "", here());
    update();
  };

  const select = (id: string | undefined) => {
    const depth = agentDepth(win.history.state);
    if (id) {
      if (route.agent === id) return;
      const page = route.page;
      push({hub: "agent", depth: depth + 1, ...(page && {[page]: true as const})}, `#${encodeURIComponent(id)}`);
    } else if (!route.agent) {
      return;
    } else if (depth > 0) {
      leave(depth, route.page);
    } else {
      // Opened at the agent's address (a bookmark, a reload of an older
      // hub's page): the list replaces it.
      win.history.replaceState(null, "", here());
      update();
    }
  };

  const openPage = (page: HubPage) => {
    if (!route.agent) return showPage(page);
    if (route.page === page) return select(undefined);
    const depth = agentDepth(win.history.state);
    if (depth > 0) return leave(depth, route.page, () => showPage(page));
    win.history.replaceState(null, "", here());
    update();
    showPage(page);
  };

  const closePage = () => {
    if (route.page && !route.agent) leave(1, undefined);
  };

  const home = () => {
    const depth = agentDepth(win.history.state);
    if (route.agent && depth === 0) {
      // Opened at the agent's address: the list replaces it.
      win.history.replaceState(null, "", here());
      update();
      return;
    }
    // The page open, shown or below the agents, is one more.
    const steps = depth + (route.page ? 1 : 0);
    if (steps > 0) leave(steps, undefined);
  };

  return {
    get: () => route,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    select,
    open: openPage,
    closePage,
    home,
    popped: () => {
      if (leaving) arrive();
      else update();
    },
  };
}
