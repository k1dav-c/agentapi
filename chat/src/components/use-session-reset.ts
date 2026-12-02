"use client";

import type {Dispatch, RefObject} from "react";
import type {ConversationAction} from "@/lib/conversation-state";
import {clearSession} from "@/lib/session-cache";
import type {SyncTracker} from "@/lib/session-sync";

// useSessionReset returns startOver, which starts the conversation over
// after change (DELETE /messages, resuming a session). The server's reset
// arrives as a session_sync of a new epoch, with what the new session sent
// since (a restart can take minutes): clearing then would drop both. Only
// a server that doesn't send it needs clearing here.
export function useSessionReset({
  agentAPIUrl,
  syncRef,
  dispatch,
  clear = clearSession,
}: {
  agentAPIUrl: string;
  syncRef: RefObject<SyncTracker>;
  dispatch: Dispatch<ConversationAction>;
  // clear forgets the conversation the browser keeps for the server.
  clear?: (agentAPIUrl: string) => Promise<unknown> | void;
}) {
  return async (change: () => Promise<unknown>) => {
    const epoch = syncRef.current.epoch;
    await change();
    if (syncRef.current.epoch !== epoch) return;
    syncRef.current.reset();
    void clear(agentAPIUrl);
    dispatch({type: "reset"});
  };
}
