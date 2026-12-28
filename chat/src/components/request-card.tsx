"use client";

import {useMemo, useState} from "react";
import {MessageCircleQuestion, X} from "lucide-react";
import {useChatActions, useChatSelector} from "./chat-provider";
import {RequestForm} from "./request-form";
import {answerByMessageHint, pendingRequests} from "@/lib/native-requests";

// The request the agent waits on, docked above the composer. One request
// shows at a time, oldest first.
export function RequestCard() {
  const {respondToRequest} = useChatActions();
  const requests = useChatSelector((chat) => chat.requests);
  const lastMessageTime = useChatSelector((chat) => chat.currentTask?.time);
  const pending = useMemo(() => pendingRequests(requests), [requests]);
  const [dismissedHint, setDismissedHint] = useState("");
  const request = pending[0];
  if (request) return <RequestForm key={request.id} request={request} total={pending.length} onRespond={(response) => respondToRequest(request.id, response)} />;

  const hint = answerByMessageHint(requests, lastMessageTime);
  if (!hint || hint.id === dismissedHint) return null;
  return (
    <div className="flex items-start gap-2 rounded-xl border border-dashed px-3 py-2 text-xs text-muted-foreground" role="status">
      <MessageCircleQuestion className="mt-0.5 size-3.5 shrink-0 text-state-needs" />
      <p className="min-w-0 flex-1">
        The agent stopped waiting for an answer to <span className="font-medium text-foreground">{hint.title}</span>.
        You can still answer it in a normal message.
      </p>
      <button
        type="button"
        onClick={() => setDismissedHint(hint.id)}
        className="grid size-6 shrink-0 place-items-center rounded outline-none transition hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
        aria-label="Dismiss"
      >
        <X className="size-3.5" />
      </button>
    </div>
  );
}
