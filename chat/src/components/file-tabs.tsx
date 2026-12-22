"use client";

import {useEffect, useRef, useState, type KeyboardEvent, type PointerEvent, type ReactNode} from "react";
import {Ellipsis, Pin, PinOff, X} from "lucide-react";
import {DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuShortcut, DropdownMenuTrigger} from "./ui/dropdown-menu";
import type {FileTabActions} from "./file-viewer";
import {tabLabels, type FileTab, type FileTabs} from "@/lib/file-tabs";
import {cn} from "@/lib/utils";
import {track} from "@/lib/insights";

// The id of a tab's element, for aria-labelledby and the focus.
export const fileTabID = (id: string) => `file-tab-${id}`;

// tabShortcut is the viewer's shortcut a key press is, outside a text
// field: Alt+Shift+P pins or unpins the tab shown, Alt+Shift+W closes it.
// By the key's code: on a Mac, Option changes the character.
export function tabShortcut(event: {altKey: boolean; shiftKey: boolean; ctrlKey: boolean; metaKey: boolean; code: string; target: EventTarget | null}): "pin" | "close" | undefined {
  if (!event.altKey || !event.shiftKey || event.ctrlKey || event.metaKey) return undefined;
  const target = event.target as HTMLElement | null;
  if (target?.closest?.("input, textarea, [contenteditable=true], [role=textbox]")) return undefined;
  if (event.code === "KeyP") return "pin";
  if (event.code === "KeyW") return "close";
  return undefined;
}

// trackedTabActions are actions that record, for the insights, a tab the
// user pins (not one unpinned) and each close the user asks for.
export function trackedTabActions(tabs: FileTabs, actions: FileTabActions): FileTabActions {
  const closed = <A extends unknown[]>(close: (...args: A) => void) => (...args: A) => {
    track("file.tab_close");
    close(...args);
  };
  return {
    ...actions,
    togglePin: (id) => {
      if (!tabs.tabs.find((tab) => tab.id === id)?.pinned) track("file.tab_pin");
      actions.togglePin(id);
    },
    close: closed(actions.close),
    closeOthers: closed(actions.closeOthers),
    closeToTheRight: closed(actions.closeToTheRight),
    closeAll: closed(actions.closeAll),
  };
}

// How long a touch rests on a tab to open its menu.
const LONG_PRESS_MS = 500;

// Where the tab menu opens: at the pointer (a right-click), or under the
// tab or the ⋯ button, in the strip's coordinates. Each open is a new
// menu (key), whose anchor is placed there before the menu measures it:
// the menu doesn't follow an anchor that moves without changing size.
interface MenuAt {
  key: number;
  id: string;
  x: number;
  y: number;
  open: boolean;
}

// The file viewer's tabs, as VS Code's editor tabs: a tab per file, the
// pinned ones first with a pin, the preview tab's name in italics. A tab
// closes with its ×, a middle-click or Delete; its menu (right-click, a
// long press, the ⋯ button, Shift+F10) pins it and closes it, the others,
// those to its right or all; double-clicking the preview tab keeps it.
// The arrow keys, Home and End move between the tabs.
export function FileTabStrip({tabs, actions: given, panelID}: {tabs: FileTabs; actions: FileTabActions; panelID: string}) {
  const actions = trackedTabActions(tabs, given);
  const labels = tabLabels(tabs.tabs.map((tab) => tab.relative ?? tab.path));
  const stripRef = useRef<HTMLDivElement>(null);
  const [menu, setMenu] = useState<MenuAt | null>(null);
  // Set by the keyboard: the tab shown next takes the focus.
  const focusNext = useRef(false);
  const press = useRef<{timer: number; x: number; y: number; fired: boolean} | null>(null);

  // The tab shown scrolls into view, smoothly unless motion is reduced.
  useEffect(() => {
    if (!tabs.active) return;
    const element = document.getElementById(fileTabID(tabs.active));
    if (!element) return;
    if (focusNext.current) {
      focusNext.current = false;
      element.focus();
    }
    const reduced = window.matchMedia?.("(prefers-reduced-motion: reduce)").matches ?? true;
    element.scrollIntoView?.({block: "nearest", inline: "nearest", behavior: reduced ? "auto" : "smooth"});
  }, [tabs.active, tabs.tabs.length]);

  useEffect(() => () => window.clearTimeout(press.current?.timer), []);

  const openMenu = (id: string, at?: {x: number; y: number}) => {
    const strip = stripRef.current?.getBoundingClientRect();
    const tab = document.getElementById(fileTabID(id))?.getBoundingClientRect();
    if (!strip) return;
    const point = at ?? (tab ? {x: tab.left, y: tab.bottom} : {x: strip.right, y: strip.bottom});
    setMenu((current) => ({key: (current?.key ?? 0) + 1, id, x: point.x - strip.left, y: point.y - strip.top, open: true}));
  };

  const move = (from: number, to: number) => {
    const target = tabs.tabs[Math.max(0, Math.min(tabs.tabs.length - 1, to))];
    if (!target || to === from) return;
    focusNext.current = true;
    if (target.id === tabs.active) document.getElementById(fileTabID(target.id))?.focus();
    else actions.activate(target.id);
  };

  const onKeyDown = (event: KeyboardEvent, tab: FileTab, index: number) => {
    if (event.target !== event.currentTarget) return;
    const last = tabs.tabs.length - 1;
    const keys: Record<string, () => void> = {
      ArrowLeft: () => move(index, index === 0 ? last : index - 1),
      ArrowRight: () => move(index, index === last ? 0 : index + 1),
      Home: () => move(index, 0),
      End: () => move(index, last),
      Enter: () => actions.activate(tab.id),
      " ": () => actions.activate(tab.id),
      Delete: () => {
        focusNext.current = true;
        actions.close(tab.id);
      },
      ContextMenu: () => openMenu(tab.id),
    };
    const run = event.key === "F10" && event.shiftKey ? keys.ContextMenu : !event.altKey && !event.ctrlKey && !event.metaKey ? keys[event.key] : undefined;
    if (!run) return;
    event.preventDefault();
    run();
  };

  // A long press on a touch screen opens the tab's menu.
  const onPointerDown = (event: PointerEvent, tab: FileTab) => {
    if (event.pointerType === "mouse") return;
    window.clearTimeout(press.current?.timer);
    const {clientX: x, clientY: y} = event;
    press.current = {
      x,
      y,
      fired: false,
      timer: window.setTimeout(() => {
        if (press.current) press.current.fired = true;
        openMenu(tab.id, {x, y});
      }, LONG_PRESS_MS),
    };
  };
  const onPointerMove = (event: PointerEvent) => {
    const current = press.current;
    if (current && !current.fired && Math.hypot(event.clientX - current.x, event.clientY - current.y) > 10) {
      window.clearTimeout(current.timer);
      press.current = null;
    }
  };
  const endPress = () => {
    if (press.current && !press.current.fired) {
      window.clearTimeout(press.current.timer);
      press.current = null;
    }
  };

  const menuTab = tabs.tabs.find((tab) => tab.id === menu?.id);
  const menuIndex = menuTab ? tabs.tabs.indexOf(menuTab) : -1;
  const active = tabs.tabs.find((tab) => tab.id === tabs.active);

  return (
    <div ref={stripRef} className="relative flex min-w-0 flex-1 items-stretch">
      <div
        role="tablist"
        aria-label="Open files"
        className="flex min-w-0 flex-1 items-stretch overflow-x-auto overscroll-x-contain [scrollbar-width:thin]"
      >
        {tabs.tabs.map((tab, index) => {
          const selected = tab.id === tabs.active;
          const {name, directory} = labels[index];
          const path = tab.relative ?? tab.path;
          return (
            <div
              key={tab.id}
              id={fileTabID(tab.id)}
              role="tab"
              aria-label={`${name}${directory ? ` (${directory})` : ""}${tab.pinned ? ", pinned" : ""}${tab.preview ? ", preview" : ""}`}
              aria-selected={selected}
              aria-controls={selected ? panelID : undefined}
              tabIndex={selected ? 0 : -1}
              title={tab.preview ? `${path} (preview: the next file opened replaces it; double-click to keep it)` : path}
              data-pinned={tab.pinned || undefined}
              data-preview={tab.preview || undefined}
              onClick={() => {
                if (press.current?.fired) {
                  press.current = null;
                  return;
                }
                actions.activate(tab.id);
              }}
              onDoubleClick={() => actions.keep(tab.id)}
              onMouseDown={(event) => {
                // A middle-click closes, rather than scrolls.
                if (event.button === 1) event.preventDefault();
              }}
              onAuxClick={(event) => {
                if (event.button !== 1) return;
                event.preventDefault();
                actions.close(tab.id);
              }}
              onContextMenu={(event) => {
                event.preventDefault();
                openMenu(tab.id, {x: event.clientX, y: event.clientY});
              }}
              onKeyDown={(event) => onKeyDown(event, tab, index)}
              onPointerDown={(event) => onPointerDown(event, tab)}
              onPointerMove={onPointerMove}
              onPointerUp={endPress}
              onPointerCancel={endPress}
              className={cn(
                "group relative flex h-10 max-w-[15rem] shrink-0 cursor-default select-none items-center gap-1 border-r pl-3 pr-1 text-[13px] outline-none [-webkit-touch-callout:none] focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring sm:h-9",
                selected
                  ? "bg-background text-foreground after:absolute after:inset-x-0 after:top-0 after:h-0.5 after:bg-primary"
                  : "bg-muted/40 text-muted-foreground hover:bg-muted/70 hover:text-foreground",
              )}
            >
              {/* Italics lean past the box: room for them. */}
              <span className={cn("min-w-0 truncate", tab.preview && "pr-0.5 italic")}>{name}</span>
              {directory && <span className="min-w-0 shrink truncate text-xs text-muted-foreground">{directory}</span>}
              {tab.pinned ? (
                <TabButton label={`Unpin ${name}`} onClick={() => actions.togglePin(tab.id)} visible>
                  <Pin className="size-3.5 fill-current" />
                </TabButton>
              ) : (
                <>
                  <TabButton
                    label={`Pin ${name}`}
                    onClick={() => actions.togglePin(tab.id)}
                    // On the tab shown, and on another on hover.
                    className={selected ? undefined : "hidden group-hover:flex"}
                    visible={selected}
                  >
                    <Pin className="size-3.5" />
                  </TabButton>
                  <TabButton label={`Close ${name}`} onClick={() => actions.close(tab.id)} visible={selected}>
                    <X className="size-3.5" />
                  </TabButton>
                </>
              )}
            </div>
          );
        })}
      </div>
      {active && (
        <button
          type="button"
          className="flex w-10 shrink-0 items-center justify-center border-l text-muted-foreground outline-none hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring sm:w-9"
          aria-label={`Tab actions for ${labels[tabs.tabs.indexOf(active)].name}`}
          title="Tab actions"
          aria-haspopup="menu"
          onClick={(event) => {
            const rect = event.currentTarget.getBoundingClientRect();
            openMenu(active.id, {x: rect.left, y: rect.bottom});
          }}
        >
          <Ellipsis className="size-4" />
        </button>
      )}
      {menu && (
        <DropdownMenu key={menu.key} open={menu.open && Boolean(menuTab)} onOpenChange={(open) => setMenu((current) => current && {...current, open})} modal={false}>
          <DropdownMenuTrigger asChild>
            <span aria-hidden="true" tabIndex={-1} className="pointer-events-none absolute size-0" style={{left: menu.x, top: menu.y}} />
          </DropdownMenuTrigger>
          {menuTab && (
            <DropdownMenuContent
              align="start"
              className="min-w-52"
              onCloseAutoFocus={(event) => {
                event.preventDefault();
                // Back to the tab the menu was for, or the one shown if
                // it closed.
                (document.getElementById(fileTabID(menuTab.id)) ?? document.getElementById(fileTabID(tabs.active ?? "")))?.focus();
              }}
            >
              <DropdownMenuItem onSelect={() => actions.togglePin(menuTab.id)}>
                {menuTab.pinned ? <PinOff /> : <Pin />}
                {menuTab.pinned ? "Unpin" : "Pin"}
                <DropdownMenuShortcut className="[@media(hover:none)]:hidden">Alt+Shift+P</DropdownMenuShortcut>
              </DropdownMenuItem>
              {menuTab.preview && <DropdownMenuItem onSelect={() => actions.keep(menuTab.id)}>Keep open</DropdownMenuItem>}
              <DropdownMenuSeparator />
              <DropdownMenuItem onSelect={() => actions.close(menuTab.id)}>
                Close
                <DropdownMenuShortcut className="[@media(hover:none)]:hidden">Alt+Shift+W</DropdownMenuShortcut>
              </DropdownMenuItem>
              <DropdownMenuItem onSelect={() => actions.closeOthers(menuTab.id)} disabled={tabs.tabs.every((tab) => tab === menuTab || tab.pinned)}>
                Close others
              </DropdownMenuItem>
              <DropdownMenuItem
                onSelect={() => actions.closeToTheRight(menuTab.id)}
                disabled={tabs.tabs.slice(menuIndex + 1).every((tab) => tab.pinned)}
              >
                Close to the right
              </DropdownMenuItem>
              <DropdownMenuItem onSelect={() => actions.closeAll()} disabled={tabs.tabs.every((tab) => tab.pinned)}>
                Close all
              </DropdownMenuItem>
            </DropdownMenuContent>
          )}
        </DropdownMenu>
      )}
    </div>
  );
}

// A button on a tab: the mouse and touch reach it; the keyboard has Delete,
// the menu and the shortcuts instead.
function TabButton({
  label,
  onClick,
  visible = false,
  className,
  children,
}: {
  label: string;
  onClick: () => void;
  visible?: boolean;
  className?: string;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      tabIndex={-1}
      aria-label={label}
      title={label}
      onClick={(event) => {
        event.stopPropagation();
        onClick();
      }}
      onDoubleClick={(event) => event.stopPropagation()}
      onPointerDown={(event) => event.stopPropagation()}
      className={cn(
        "flex h-full w-7 shrink-0 items-center justify-center rounded-sm text-muted-foreground hover:text-foreground sm:h-7 sm:w-6 sm:hover:bg-muted",
        // Room kept; shown on hover, and always on a touch screen.
        !visible && "opacity-0 group-hover:opacity-100 group-focus-within:opacity-100 [@media(hover:none)]:opacity-100",
        className,
      )}
    >
      {children}
    </button>
  );
}
