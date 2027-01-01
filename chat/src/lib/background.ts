// The page's background, a set of neutrals in globals.css, light and dark:
// Gentle is the default, Crisp has the most contrast, Paper is warm. Each
// browser keeps its own, as it keeps the theme, and the hub's page and the
// chats in its frames share it.

import {useSyncExternalStore} from "react";
import {BACKGROUND_KEY} from "./background-script";

export const BACKGROUNDS = [
  {id: "gentle", label: "Gentle"},
  {id: "crisp", label: "Crisp"},
  {id: "paper", label: "Paper"},
] as const;

export type Background = (typeof BACKGROUNDS)[number]["id"];

export function parseBackground(value: unknown): Background {
  return BACKGROUNDS.find(({id}) => id === value)?.id ?? "gentle";
}

const listeners = new Set<() => void>();

const current = () => parseBackground(document.documentElement.dataset.background);

function show(background: Background) {
  document.documentElement.dataset.background = background;
  for (const listener of listeners) listener();
}

export function setBackground(background: Background) {
  show(background);
  try {
    window.localStorage.setItem(BACKGROUND_KEY, background);
  } catch {
    // Storage is unavailable: it lasts as long as the page.
  }
}

// Another tab, or the hub around this frame, picked one.
function onStorage(event: StorageEvent) {
  if (event.key === BACKGROUND_KEY || event.key === null) show(parseBackground(event.newValue));
}

// followBackground keeps the page on what other pages pick.
export function followBackground(): () => void {
  window.addEventListener("storage", onStorage);
  return () => window.removeEventListener("storage", onStorage);
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => void listeners.delete(listener);
}

export function useBackground(): Background {
  return useSyncExternalStore(subscribe, current, () => "gentle");
}
