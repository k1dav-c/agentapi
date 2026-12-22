import {afterEach, describe, expect, spyOn, test} from "bun:test";
import {act} from "react";
import {toast} from "sonner";
import {initialAgentStatus, type AgentStatus} from "@/lib/agent-status";
import type {ConversationAction} from "@/lib/conversation-state";
import type {HistoryPage} from "@/lib/history";
import type {NativeRequest} from "@/lib/native-requests";
import type {ServerTask} from "@/lib/server-tasks";
import {SyncTracker} from "@/lib/session-sync";
import {withDOM} from "@/test/dom";
import {renderHook} from "@/test/render";
import {answerResult, useAgentAnswers} from "./use-agent-answers";
import {recordInsights} from "@/test/insights";
import {ApiError} from "@/lib/http";
import {useEarlierTasks} from "./use-earlier-tasks";
import {useSessionReset} from "./use-session-reset";

withDOM();

let unmount: (() => Promise<void>) | undefined;
afterEach(async () => {
  await unmount?.();
  unmount = undefined;
});

const task = (id: number, number = id) => ({id, number}) as ServerTask;
const page = (before: number, ids: number[], hasMore: boolean): HistoryPage => ({before, tasks: ids.map((id) => task(id)), messages: [], richMessages: [], hasMore});

// A read answered when the test says.
function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return {promise, resolve, reject};
}

describe("useEarlierTasks", () => {
  test("reads the page before the earliest task, and with all, until none are left", async () => {
    const asked: number[] = [];
    const pages = new Map([
      [41, page(41, [21, 22], true)],
      [21, page(21, [1, 2], false)],
    ]);
    const api = {getHistoryPage: async (before: number) => (asked.push(before), pages.get(before)!)};
    const actions: ConversationAction[] = [];
    const hook = await renderHook((args) => useEarlierTasks(args), {api, serverTasks: [task(41)], dispatch: (action: ConversationAction) => void actions.push(action)});
    unmount = hook.unmount;
    expect(hook.result.current.earlier).toBe(40);
    await act(() => hook.result.current.loadEarlier());
    expect(asked).toEqual([41]);
    await act(() => hook.result.current.loadEarlier(true));
    expect(asked).toEqual([41, 41, 21]);
    expect(actions.map((action) => action.type === "earlierLoaded" && action.page.before)).toEqual([41, 41, 21]);
    expect(hook.result.current.loadingEarlier).toBe(false);
  });

  test("one read at a time, none without earlier tasks, and a failure says so", async () => {
    const answer = deferred<HistoryPage>();
    let reads = 0;
    const api = {getHistoryPage: () => (reads++, answer.promise)};
    const hook = await renderHook((args) => useEarlierTasks(args), {api, serverTasks: [task(5)], dispatch: () => {}});
    unmount = hook.unmount;
    let first!: Promise<void>;
    await act(async () => {
      first = hook.result.current.loadEarlier();
    });
    expect(hook.result.current.loadingEarlier).toBe(true);
    await act(() => hook.result.current.loadEarlier());
    expect(reads).toBe(1);
    const shown = spyOn(toast, "error").mockImplementation(() => "toast");
    try {
      await act(async () => {
        answer.reject(new Error("The server didn't answer"));
        await first;
      });
      expect(shown).toHaveBeenCalledWith("Failed to load earlier tasks", {description: "The server didn't answer"});
    } finally {
      shown.mockRestore();
    }
    expect(hook.result.current.loadingEarlier).toBe(false);

    await hook.rerender({api, serverTasks: [task(9, 1)], dispatch: () => {}});
    await act(() => hook.result.current.loadEarlier());
    expect(reads).toBe(1);
  });
});

describe("useSessionReset", () => {
  test("clears the conversation after the change, unless the server started a new epoch meanwhile", async () => {
    const sync = new SyncTracker();
    sync.epoch = "e1";
    const syncRef = {current: sync};
    const actions: ConversationAction[] = [];
    const cleared: string[] = [];
    const hook = await renderHook((args) => useSessionReset(args), {
      agentAPIUrl: "http://agent",
      syncRef,
      dispatch: (action: ConversationAction) => void actions.push(action),
      clear: (url: string) => void cleared.push(url),
    });
    unmount = hook.unmount;

    // The server's session_sync of a new epoch came while DELETE /messages ran.
    await act(() =>
      hook.result.current(async () => {
        sync.epoch = "e2";
      }),
    );
    expect(actions).toEqual([]);
    expect(cleared).toEqual([]);

    // A server that sends none: the chat clears what it holds.
    await act(() => hook.result.current(async () => {}));
    expect(actions).toEqual([{type: "reset"}]);
    expect(cleared).toEqual(["http://agent"]);
    expect(sync.epoch).toBe("");
  });
});

describe("useAgentAnswers", () => {
  const request = {id: "r1", state: "answered"} as unknown as NativeRequest;

  test("an answer shows the request's new state; a failed one reads the requests again and throws", async () => {
    const actions: ConversationAction[] = [];
    let refreshed = 0;
    let fail = false;
    const api = {
      respondRequest: async () => {
        if (fail) throw new Error("request is resolved, not pending");
        return request;
      },
      retryLogin: async () => "checking" as const,
      getStatus: async () => ({login_required: null}),
    };
    const hook = await renderHook((args) => useAgentAnswers(args), {
      api,
      dispatch: (action: ConversationAction) => void actions.push(action),
      refreshRequests: async () => void refreshed++,
      updateAgentStatus: () => {},
    });
    unmount = hook.unmount;
    expect(await hook.result.current.respondToRequest("r1", {} as never)).toBe(request);
    expect(actions).toEqual([{type: "requestAnswered", request}]);
    fail = true;
    await expect(hook.result.current.respondToRequest("r1", {} as never)).rejects.toThrow("request is resolved, not pending");
    expect(refreshed).toBe(1);
  });

  test("a login checked again reads the status when the agent no longer waits for one", async () => {
    let outcome: "checking" | "not-waiting" = "checking";
    let statusReads = 0;
    let status: AgentStatus = {...initialAgentStatus, loginRequired: {agent: "claude", command: "claude auth login", message: "Log in"}};
    const api = {
      respondRequest: async () => request,
      retryLogin: async () => outcome,
      getStatus: async () => (statusReads++, {login_required: null}),
    };
    const hook = await renderHook((args) => useAgentAnswers(args), {
      api,
      dispatch: () => {},
      refreshRequests: async () => {},
      updateAgentStatus: (change: (current: AgentStatus) => AgentStatus) => void (status = change(status)),
    });
    unmount = hook.unmount;
    await hook.result.current.retryLogin();
    expect(statusReads).toBe(0);
    outcome = "not-waiting";
    await hook.result.current.retryLogin();
    expect(statusReads).toBe(1);
    expect(status.loginRequired).toBeNull();
  });
});

describe("the insights of an answer", () => {
  const options = [
    {id: "yes", kind: "allow", label: "Yes"},
    {id: "always", kind: "allow_always", label: "Always"},
    {id: "no", kind: "deny", label: "No"},
    {id: "other", kind: "other", label: "Other"},
  ] as NonNullable<NativeRequest["options"]>;

  test("an option that allows approves, one that refuses denies, the rest answer", () => {
    expect(answerResult({options, response: {option_id: "yes"}})).toBe("approve");
    expect(answerResult({options, response: {option_id: "always"}})).toBe("approve");
    expect(answerResult({options, response: {option_id: "no"}})).toBe("deny");
    expect(answerResult({options, response: {option_id: "other"}})).toBe("answer");
    expect(answerResult({response: {answers: {q: ["a"]}}})).toBe("answer");
  });

  test("an answer counts by its kind and result; a failed one as an error with its code", async () => {
    const insights = recordInsights();
    let fail = false;
    const answered = {id: "r1", kind: "plan", options, response: {option_id: "no"}} as unknown as NativeRequest;
    const hook = await renderHook((args) => useAgentAnswers(args), {
      api: {
        respondRequest: async () => {
          if (fail) throw new ApiError("gone", 409);
          return answered;
        },
        retryLogin: async () => "checking" as const,
        getStatus: async () => ({login_required: null}),
      },
      dispatch: () => {},
      refreshRequests: async () => {},
      updateAgentStatus: () => {},
      requestKind: () => "approval" as const,
    });
    unmount = hook.unmount;
    await hook.result.current.respondToRequest("r1", {option_id: "no"});
    fail = true;
    await expect(hook.result.current.respondToRequest("r1", {option_id: "yes"})).rejects.toThrow("gone");
    expect(await insights.events()).toEqual([
      {name: "request.answer", variant: "plan", result: "deny"},
      {name: "request.answer", variant: "approval", result: "error", error: "conflict"},
    ]);
    insights.stop();
  });
});
