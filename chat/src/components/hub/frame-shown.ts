"use client";

// Whether the hub shows the chat in its frame (FrameBar takes it from its
// messages): the hub keeps the chats of the agents opened last loaded
// behind the open one, and a chat it keeps there doesn't mark its tasks
// seen or alert, as if its tab were in the background. A chat shows until
// the hub says otherwise; one without the hub always does.
let shown = true;
const listeners = new Set<() => void>();

export function setFrameShown(next: boolean) {
  if (next === shown) return;
  shown = next;
  for (const listener of listeners) listener();
}

// frameHidden is whether the hub keeps the chat out of sight.
export function frameHidden(): boolean {
  return !shown;
}

// mayTakeFocus is whether the chat may move the keyboard focus to itself
// (its composer, once the agent is done): not while the hub keeps it out of
// sight, nor while the user is in another of the hub's chats. A chat the
// hub keeps loaded behind the open one would otherwise take what the user
// types there when its own agent finishes; one that loads before the hub
// says it is hidden is caught by the second check.
export function mayTakeFocus(): boolean {
  if (!shown) return false;
  if (window.self === window.top) return true;
  try {
    const active = window.top?.document.activeElement;
    return !(active instanceof HTMLIFrameElement) || active.contentWindow === window;
  } catch {
    // A page of another origin frames the chat: it isn't the hub's.
    return true;
  }
}

// pageHidden is whether nobody sees the chat: its tab is in the background,
// or the hub keeps it out of sight.
export function pageHidden(): boolean {
  return document.hidden || !shown;
}

// onPageVisibility calls listener when pageHidden may have changed; it
// returns what stops it.
export function onPageVisibility(listener: () => void): () => void {
  listeners.add(listener);
  document.addEventListener("visibilitychange", listener);
  return () => {
    listeners.delete(listener);
    document.removeEventListener("visibilitychange", listener);
  };
}
