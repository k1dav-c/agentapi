"use client";

import type {Dispatch} from "react";
import {update, type AgentStatus} from "@/lib/agent-status";
import type {ChatAPI} from "@/lib/chat-api";
import type {NativeRequest, RequestKind, RequestResponse} from "@/lib/native-requests";
import type {ConversationAction} from "@/lib/conversation-state";
import {errorCode, statusOf, track, type InsightsProps} from "@/lib/insights";

// answerResult is how an answered request ended, for the insights: an
// option that allows approves, one that refuses or cancels denies, and the
// rest (a question's answers, another option) answer.
export function answerResult(request: Pick<NativeRequest, "options" | "response">): InsightsProps<"request.answer">["result"] {
  const option = request.options?.find((candidate) => candidate.id === request.response?.option_id);
  switch (option?.kind) {
    case "allow":
    case "allow_always":
      return "approve";
    case "deny":
    case "cancel":
      return "deny";
    default:
      return "answer";
  }
}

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
  requestKind,
}: {
  api: Pick<ChatAPI, "respondRequest" | "retryLogin" | "getStatus">;
  dispatch: Dispatch<ConversationAction>;
  refreshRequests: () => Promise<void>;
  updateAgentStatus: (change: (status: AgentStatus) => AgentStatus) => void;
  // The kind of the request id the chat holds, for the insights of a
  // failed answer.
  requestKind?: (id: string) => RequestKind | undefined;
}) {
  const respondToRequest = async (id: string, response: RequestResponse) => {
    try {
      const state = await api.respondRequest(id, response);
      dispatch({type: "requestAnswered", request: state});
      track("request.answer", {variant: state.kind, result: answerResult(state)});
      return state;
    } catch (error) {
      track("request.answer", {variant: requestKind?.(id), result: "error", error: errorCode(statusOf(error))});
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
