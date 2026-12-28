import {expect, test} from "bun:test";
import {hubInstance, summary} from "./hub-fixtures";
import {cardOf, inboxOf} from "./hub-inbox";
import type {TaskSummary} from "./hub-tasks";

const request = (at: string) => ({id: "r", kind: "approval", title: "Run it", created_at: at}) as never;
const task = (id: number, ended: string) => ({id, status: "completed", prompt: "Ask", started_at: "2026-12-28T09:00:00.123456Z", ended_at: ended}) as never;

test("what waits the longest first, one without a time last; then the latest finished first", () => {
  const inbox = inboxOf([
    hubInstance("late", {state: "needs-you", summary: summary({attention: "request", request: request("2026-12-28T10:00:00Z")})}),
    hubInstance("login", {state: "needs-you", summary: summary({attention: "login"})}),
    hubInstance("early", {state: "needs-you", summary: summary({attention: "request", request: request("2026-12-28T09:00:00Z")})}),
    hubInstance("muted", {state: "muted"}),
    hubInstance("first", {state: "unread", summary: summary({task: task(1, "2026-12-28T09:10:00Z")})}),
    hubInstance("second", {state: "unread", summary: summary({task: task(1, "2026-12-28T09:20:00Z")})}),
  ]);
  expect(inbox.waiting.map(({id}) => id)).toEqual(["early", "late", "login"]);
  expect(inbox.finished.map(({id}) => id)).toEqual(["second", "first"]);
});

test("an instance's card is its latest task's, not an earlier conversation's or a deleted one", () => {
  const instance = hubInstance("a", {summary: summary({task: task(0, "2026-12-28T09:10:00Z")})});
  const card = (over: Partial<TaskSummary>) => ({id: "c", instance: "a", message_id: 0, started_at: "2026-12-28T09:00:00.123Z", ...over}) as TaskSummary;
  expect(cardOf(instance, [card({instance: "b"}), card({started_at: "2026-12-27T09:00:00Z"}), card({id: "it"})])?.id).toBe("it");
  expect(cardOf(instance, [card({deleted_at: "2026-12-28T11:00:00Z"})])).toBeUndefined();
  expect(cardOf(hubInstance("a"), [card({})])).toBeUndefined();
});
