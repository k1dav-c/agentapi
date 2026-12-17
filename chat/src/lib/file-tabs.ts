// The file viewer's tabs, as VS Code's editor tabs: one per file opened,
// pinned tabs first. A file opened from a link takes the preview tab, which
// the next file opened replaces, until it is kept (double-clicked, pinned
// or written a note on). The list is kept in localStorage for each server.

// A file's view in the viewer: its text, its preview, or its changes.
export type FileView = "file" | "preview" | "diff";

export interface FileTab {
  id: string;
  // As it was opened: absolute, or relative to the agent's working
  // directory.
  path: string;
  // The path as the server named it, once it answered: a file opened by
  // its absolute path has the tab it has by its relative one.
  relative?: string;
  pinned: boolean;
  // The preview tab: the next file opened replaces it.
  preview: boolean;
  view?: FileView;
  line?: number;
  // The path the agent named, when it wasn't there and path is the file
  // found for it.
  requestedPath?: string;
  // The clock when the tab was last shown: the tab shown longest ago
  // closes first.
  used: number;
  // Only in memory, not stored: a tool call's change to the file, and how
  // many times it was opened (each open reads the file again).
  change?: string;
  revision: number;
}

export interface FileTabs {
  tabs: FileTab[];
  active: string | null;
  // Counts up with every open and switch: tab ids and FileTab.used.
  clock: number;
}

export const emptyTabs: FileTabs = {tabs: [], active: null, clock: 0};

// How many tabs that aren't pinned stay open; past it the one shown
// longest ago closes.
export const MAX_UNPINNED_TABS = 12;

export interface OpenTab {
  path: string;
  line?: number;
  change?: string;
  view?: FileView;
  requestedPath?: string;
  // false opens a tab that stays (not the preview tab).
  preview?: boolean;
  // The path of the tab this file takes the place of: the file found for
  // a path that wasn't there.
  replaces?: string;
}

const matches = (tab: FileTab, path: string) => tab.path === path || tab.relative === path;

export function findTab(state: FileTabs, path: string): FileTab | undefined {
  return state.tabs.find((tab) => matches(tab, path));
}

export function activeTab(state: FileTabs): FileTab | undefined {
  return state.tabs.find((tab) => tab.id === state.active);
}

const pinnedCount = (tabs: readonly FileTab[]) => tabs.filter((tab) => tab.pinned).length;

// openTab shows a file: its tab if it has one, else a new tab in place of
// the preview tab (a preview open) or after the tab shown.
export function openTab(state: FileTabs, open: OpenTab, max = MAX_UNPINNED_TABS): FileTabs {
  const clock = state.clock + 1;
  const replaced = open.replaces !== undefined ? findTab(state, open.replaces) : undefined;
  const existing = findTab(state, open.path);
  if (existing && existing !== replaced) {
    const tab: FileTab = {
      ...existing,
      line: open.line ?? existing.line,
      change: open.change ?? existing.change,
      view: open.view ?? existing.view,
      preview: existing.preview && open.preview !== false,
      revision: existing.revision + 1,
      used: clock,
    };
    const tabs = state.tabs.filter((each) => each !== replaced).map((each) => (each === existing ? tab : each));
    return {tabs, active: tab.id, clock};
  }
  const fresh: FileTab = {
    id: `t${clock}`,
    path: open.path,
    pinned: false,
    preview: open.preview !== false,
    view: open.view,
    line: open.line,
    change: open.change,
    requestedPath: open.requestedPath,
    used: clock,
    revision: 0,
  };
  if (replaced) {
    const tab = {...fresh, pinned: replaced.pinned, preview: replaced.preview && fresh.preview};
    return {tabs: state.tabs.map((each) => (each === replaced ? tab : each)), active: tab.id, clock};
  }
  const preview = fresh.preview ? state.tabs.find((tab) => tab.preview) : undefined;
  if (preview) {
    return {tabs: state.tabs.map((each) => (each === preview ? fresh : each)), active: fresh.id, clock};
  }
  const tabs = [...state.tabs];
  const after = state.tabs.findIndex((tab) => tab.id === state.active);
  tabs.splice(Math.max(after + 1, pinnedCount(tabs)), 0, fresh);
  return capTabs({tabs, active: fresh.id, clock}, max);
}

// capTabs closes the tabs that aren't pinned past max, those shown longest
// ago first; never the tab shown.
export function capTabs(state: FileTabs, max = MAX_UNPINNED_TABS): FileTabs {
  const unpinned = state.tabs.filter((tab) => !tab.pinned && tab.id !== state.active);
  const allowed = Math.max(0, max - (activeTab(state)?.pinned === false ? 1 : 0));
  if (unpinned.length <= allowed) return state;
  const closing = new Set(
    [...unpinned]
      .sort((a, b) => a.used - b.used)
      .slice(0, unpinned.length - allowed)
      .map((tab) => tab.id),
  );
  return {...state, tabs: state.tabs.filter((tab) => !closing.has(tab.id))};
}

export function activateTab(state: FileTabs, id: string): FileTabs {
  if (!state.tabs.some((tab) => tab.id === id)) return state;
  const clock = state.clock + 1;
  return {tabs: state.tabs.map((tab) => (tab.id === id ? {...tab, used: clock} : tab)), active: id, clock};
}

const update = (state: FileTabs, id: string, change: (tab: FileTab) => FileTab): FileTabs => ({
  ...state,
  tabs: state.tabs.map((tab) => (tab.id === id ? change(tab) : tab)),
});

// keepTab makes the preview tab one that stays.
export function keepTab(state: FileTabs, id: string): FileTabs {
  const tab = state.tabs.find((each) => each.id === id);
  if (!tab?.preview) return state;
  return update(state, id, (each) => ({...each, preview: false}));
}

export function setTabView(state: FileTabs, id: string, view: FileView): FileTabs {
  const tab = state.tabs.find((each) => each.id === id);
  if (!tab || tab.view === view) return state;
  return update(state, id, (each) => ({...each, view}));
}

// pinTab keeps a tab and moves it to the end of the pinned tabs.
export function pinTab(state: FileTabs, id: string): FileTabs {
  const tab = state.tabs.find((each) => each.id === id);
  if (!tab || tab.pinned) return state;
  const rest = state.tabs.filter((each) => each !== tab);
  rest.splice(pinnedCount(rest), 0, {...tab, pinned: true, preview: false});
  return {...state, tabs: rest};
}

// unpinTab moves a tab to the start of those that aren't pinned.
export function unpinTab(state: FileTabs, id: string): FileTabs {
  const tab = state.tabs.find((each) => each.id === id);
  if (!tab?.pinned) return state;
  const rest = state.tabs.filter((each) => each !== tab);
  rest.splice(pinnedCount(rest), 0, {...tab, pinned: false});
  return {...state, tabs: rest};
}

export function togglePin(state: FileTabs, id: string): FileTabs {
  return state.tabs.find((tab) => tab.id === id)?.pinned ? unpinTab(state, id) : pinTab(state, id);
}

// closeTabs closes the tabs close picks. The tab shown next is show if
// given, else the one shown if it is still open, else the one shown last.
function closeTabs(state: FileTabs, close: (tab: FileTab, index: number) => boolean, show?: string): FileTabs {
  const tabs = state.tabs.filter((tab, index) => !close(tab, index));
  if (show && tabs.some((tab) => tab.id === show)) return activateTab({...state, tabs}, show);
  if (tabs.some((tab) => tab.id === state.active)) return {...state, tabs};
  const next =
    tabs.reduce<FileTab | undefined>((last, tab) => (!last || tab.used > last.used ? tab : last), undefined);
  return next ? activateTab({...state, tabs}, next.id) : {...state, tabs, active: null};
}

export function closeTab(state: FileTabs, id: string): FileTabs {
  return closeTabs(state, (tab) => tab.id === id);
}

// closeOtherTabs closes the tabs but id that aren't pinned, and shows id.
export function closeOtherTabs(state: FileTabs, id: string): FileTabs {
  return closeTabs(state, (tab) => tab.id !== id && !tab.pinned, id);
}

// closeTabsToTheRight closes the tabs after id that aren't pinned, and
// shows id.
export function closeTabsToTheRight(state: FileTabs, id: string): FileTabs {
  const at = state.tabs.findIndex((tab) => tab.id === id);
  if (at < 0) return state;
  return closeTabs(state, (tab, index) => index > at && !tab.pinned, id);
}

// closeAllTabs closes the tabs that aren't pinned.
export function closeAllTabs(state: FileTabs): FileTabs {
  return closeTabs(state, (tab) => !tab.pinned);
}

// resolveTab notes the path the server named a tab's file by. When another
// tab has that file already, that tab takes this one's place: it is shown
// at this one's line, and pinned or kept if this one was.
export function resolveTab(state: FileTabs, id: string, relative: string): FileTabs {
  const tab = state.tabs.find((each) => each.id === id);
  if (!tab || tab.relative === relative) return state;
  const other = state.tabs.find((each) => each !== tab && matches(each, relative));
  if (!other) return update(state, id, (each) => ({...each, relative}));
  let merged: FileTabs = {
    ...state,
    tabs: state.tabs
      .filter((each) => each !== tab)
      .map((each) =>
        each === other
          ? {
              ...other,
              relative,
              line: tab.line ?? other.line,
              change: tab.change ?? other.change,
              view: tab.view ?? other.view,
              preview: other.preview && tab.preview,
              revision: other.revision + 1,
            }
          : each,
      ),
  };
  if (tab.pinned) merged = pinTab(merged, other.id);
  return state.active === id ? activateTab(merged, other.id) : merged;
}

// tabLabels names each tab by its file name, and tabs that share one by as
// much of their directory as tells them apart ("…/lib" or "src/lib").
export function tabLabels(paths: readonly string[]): {name: string; directory?: string}[] {
  const split = paths.map((path) => {
    const parts = path.split("/").filter(Boolean);
    return {name: parts.pop() ?? path, directories: parts};
  });
  return split.map(({name, directories}, index) => {
    const twins = split.filter((other, at) => at !== index && other.name === name);
    if (twins.length === 0) return {name};
    let depth = 1;
    const suffix = (dirs: string[], n: number) => dirs.slice(Math.max(0, dirs.length - n)).join("/");
    while (depth < directories.length && twins.some((twin) => suffix(twin.directories, depth) === suffix(directories, depth))) depth++;
    const shown = suffix(directories, depth);
    if (!shown) return {name, directory: paths[index].startsWith("/") ? "/" : "."};
    return {name, directory: depth < directories.length ? `…/${shown}` : shown};
  });
}

// The localStorage key of a server's tabs.
export function tabsStorageKey(scope: string): string {
  return `agentapi.chat.file-tabs:${scope}`;
}

const views: readonly string[] = ["file", "preview", "diff"];

// serializeTabs is what tabsStorageKey keeps: the tabs without what is
// only in memory, or nothing without tabs.
export function serializeTabs(state: FileTabs): string | null {
  if (state.tabs.length === 0) return null;
  return JSON.stringify({
    active: state.active,
    clock: state.clock,
    tabs: state.tabs.map((tab) => ({
      id: tab.id,
      path: tab.path,
      relative: tab.relative,
      pinned: tab.pinned,
      preview: tab.preview,
      view: tab.view,
      line: tab.line,
      requestedPath: tab.requestedPath,
      used: tab.used,
    })),
  });
}

// parseStoredTabs reads what tabsStorageKey holds, leaving out tabs it
// doesn't understand; it throws on anything else, which usePersisted then
// removes.
export function parseStoredTabs(stored: string): FileTabs {
  const value = JSON.parse(stored) as {tabs?: unknown; active?: unknown; clock?: unknown} | null;
  if (!value || !Array.isArray(value.tabs)) throw new Error("not stored tabs");
  const seen = new Set<string>();
  const tabs: FileTab[] = [];
  for (const raw of value.tabs as Partial<FileTab>[]) {
    if (!raw || typeof raw.id !== "string" || typeof raw.path !== "string" || !raw.path || seen.has(raw.id)) continue;
    seen.add(raw.id);
    tabs.push({
      id: raw.id,
      path: raw.path,
      relative: typeof raw.relative === "string" ? raw.relative : undefined,
      pinned: raw.pinned === true,
      preview: raw.preview === true && raw.pinned !== true,
      view: typeof raw.view === "string" && views.includes(raw.view) ? raw.view : undefined,
      line: Number.isInteger(raw.line) && raw.line! >= 1 ? raw.line : undefined,
      requestedPath: typeof raw.requestedPath === "string" ? raw.requestedPath : undefined,
      used: typeof raw.used === "number" ? raw.used : 0,
      revision: 0,
    });
  }
  // Pinned tabs first, and one preview tab at most.
  const ordered = [...tabs.filter((tab) => tab.pinned), ...tabs.filter((tab) => !tab.pinned)];
  let previews = 0;
  for (const tab of ordered) if (tab.preview && previews++ > 0) tab.preview = false;
  const clock = Math.max(typeof value.clock === "number" ? value.clock : 0, ...ordered.map((tab) => tab.used), ...ordered.map((tab) => Number(tab.id.slice(1)) || 0));
  const active = ordered.find((tab) => tab.id === value.active)?.id ?? ordered[0]?.id ?? null;
  return {tabs: ordered, active, clock};
}
