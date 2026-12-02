"use client";

import type {Dispatch} from "react";
import {update, type AgentStatus} from "@/lib/agent-status";
import type {ChatAPI} from "@/lib/chat-api";
import type {RequestResponse} from "@/lib/native-requests";
import type {ConversationAction} from "@/lib/conversation-state";

// useAgentAnswers answers what the agent waits on: a request (its state as
// the answer returned shows at once; a failed answer reads the requests
// again, so the card shows the request as the server has it now, and
// throws), and a login, checked again (when the agent no longer waits for
// one, the status the chat holds is out of date and is read again).
export function useAgentAnswers({
  api,
  dispatch,
  refreshRequests,
  updateAgentStatus,
}: {
  api: Pick<ChatAPI, "respondRequest" | "retryLogin" | "getStatus">;
  dispatch: Dispatch<ConversationAction>;
  refreshRequests: () => Promise<void>;
  updateAgentStatus: (change: (status: AgentStatus) => AgentStatus) => void;
}) {
  const respondToRequest = async (id: string, response: RequestResponse) => {
    try {
      const state = await api.respondRequest(id, response);
      dispatch({type: "requestAnswered", request: state});
      return state;
    } catch (error) {
      void refreshRequests().catch(() => undefined);
      throw error;
    }
  };
  const retryLogin = async () => {
    const outcome = await api.retryLogin();
    if (outcome === "not-waiting") {
      const status = await api.getStatus();
      updateAgentStatus((current) => update(current, {loginRequired: status.login_required}));
    }
  };
  return {respondToRequest, retryLogin};
}
