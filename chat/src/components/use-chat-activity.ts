"use client";

import {useSyncExternalStore} from "react";
import {ChatActivity, type Activity} from "@/lib/chat-activity";
import {frameHidden, onPageVisibility} from "./hub/frame-shown";

// The page's one ChatActivity (lib/chat-activity.ts): whether the hub shows
// the chat (frame-shown.ts) and whether its tab does.
let activity: ChatActivity | undefined;

function chatActivity(): ChatActivity {
  activity ??= new ChatActivity({
    frameHidden,
    documentHidden: () => document.hidden,
    subscribe: onPageVisibility,
    clock: {
      now: () => Date.now(),
      setTimeout: (callback, ms) => window.setTimeout(callback, ms),
      clearTimeout: (timer) => window.clearTimeout(timer as number),
    },
  });
  return activity;
}

const serverActivity: Activity = {suspended: false, frameHidden: false};

// useChatActivity is whether the chat is suspended, and whether the hub
// keeps it out of sight. The stream, the terminal and the polls stop while
// it is suspended, and pick up again when it shows.
export function useChatActivity(): Activity {
  const current = chatActivity();
  return useSyncExternalStore(current.subscribe, () => current.current, () => serverActivity);
}

// useChatSuspended is useChatActivity().suspended.
export function useChatSuspended(): boolean {
  return useChatActivity().suspended;
}
