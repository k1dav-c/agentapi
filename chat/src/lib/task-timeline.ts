// The transcript's tasks and what they did, as the chat shows them: their
// status, the steps they show and what a search finds in them. The
// transcript is built in timeline-builder.ts.

import type {DraftMessage, Message} from "@/lib/conversation";
import type {ServerStatus} from "@/lib/agent-status";
import type {ServerTask} from "./server-tasks";
import { formatToolInput } from "./tool-format";

export interface ToolCall {
  id: string;
  name: string;
  input?: unknown;
  result?: string;
  // Paths (relative to the AgentAPI URL) of the images in the result.
  images?: string[];
  status?: "running" | "completed" | "failed";
  isError?: boolean;
  timestamp: string;
  resultTimestamp?: string;
}

export interface TaskSection {
  key: string;
  prompt: Message | DraftMessage;
  // The agent's messages, and the user's messages steered into the task
  // (see TimelineBuilder), in order.
  responses: (Message | DraftMessage)[];
  steered: (Message | DraftMessage)[];
  toolCalls: ToolCall[];
  richActivity: TaskActivity[];
}

export type TaskActivity =
  | {
      type: "message";
      key: string;
      message: Message | DraftMessage;
    }
  | {
      type: "tool";
      key: string;
      toolCall: ToolCall;
    }
  | {
      type: "thinking";
      key: string;
      content: string;
      timestamp: string;
    };

// What a task shows, in order (getTaskActivity): its activity, and the
// messages the user steered into it while it ran.
export type TaskStep = TaskActivity | {type: "prompt"; key: string; message: Message | DraftMessage};

// A task's status: limited when a usage limit stopped it (the server says
// so).
export type TaskStatus = "queued" | "running" | "completed" | "failed" | "limited";
export type TaskFilter = "all" | TaskStatus | "tool-error";

// How a task's status shows: its label, and the color of its state.
export const TASK_STATUS_META: Record<TaskStatus, {label: string; className: string}> = {
  queued: {label: "Queued", className: "text-muted-foreground"},
  running: {label: "Working", className: "text-state-working"},
  completed: {label: "Done", className: "text-state-ready"},
  failed: {label: "Failed", className: "text-state-fault"},
  limited: {label: "Limit reached", className: "text-state-needs"},
};

// getTaskStatus returns the status of the task at index. A task the server
// derives (serverTask: the one its prompt started, or was steered into)
// has the server's status, which knows when the agent is done and how the
// turn ended. Without one (a server that doesn't derive tasks), it is
// worked out here: the latest task runs while the agent does, and a task
// failed when its last step did.
export function getTaskStatus(
  task: TaskSection,
  index: number,
  taskCount: number,
  serverStatus: ServerStatus,
  serverTask?: ServerTask,
): TaskStatus {
  if (
    task.prompt.id === undefined &&
    (task.prompt as DraftMessage).deliveryStatus === "failed"
  ) {
    return "failed";
  }
  if (task.prompt.id === undefined) {
    return serverStatus === "running" ? "queued" : "running";
  }
  if (serverTask) return serverTask.status;
  if (index === taskCount - 1 && serverStatus === "running") return "running";
  // Agents often run commands that fail on purpose or recover from one (a
  // grep with no match exits 1), so a failed command only fails the task
  // when it is the task's last step: the agent stopped there.
  const lastStep = task.richActivity.findLast((item) => item.type !== "thinking");
  if (lastStep) return lastStep.type === "tool" && lastStep.toolCall.isError ? "failed" : "completed";
  return task.toolCalls.at(-1)?.isError ? "failed" : "completed";
}

// Whether the task has a structured transcript (text or thinking from the
// agent's JSONL session log) rather than only parsed screen output.
export function hasStructuredTranscript(task: TaskSection): boolean {
  return task.richActivity.some(
    (item) => item.type === "message" || item.type === "thinking",
  );
}

// The activity to show for a task, in order.
//
// With a structured transcript, that transcript is the content: it keeps
// the real order of text, thinking and tools, and its Markdown renders
// properly. The agent messages repeat the same answer, so they are left
// out.
//
// Without a transcript, the screen text and the tool calls are shown in
// time order.
//
// transcriptOnly (what the chat shows) never shows the agent messages: they
// are the transcript's text joined, so they would repeat it.
//
// The messages steered into the task show where they came, by their time.
export function getTaskActivity(
  task: TaskSection,
  {transcriptOnly = false}: {transcriptOnly?: boolean} = {},
): TaskStep[] {
  const coveredToolIDs = new Set(
    task.richActivity
      .filter((item): item is Extract<TaskActivity, {type: "tool"}> => item.type === "tool")
      .map((item) => item.toolCall.id),
  );
  const uncoveredTools: TaskActivity[] = task.toolCalls
    .filter((toolCall) => !coveredToolIDs.has(toolCall.id))
    .map((toolCall) => ({type: "tool" as const, key: `tool-${toolCall.id}`, toolCall}));
  const screenText = (message: Message | DraftMessage, index: number): TaskStep => ({
    type: "message" as const,
    key: `response-${message.id ?? index}`,
    message,
  });

  const prompts = task.steered.map((message, index): TaskStep => ({type: "prompt", key: `steered-${message.id ?? index}`, message}));

  if (transcriptOnly) return withPrompts([...task.richActivity, ...uncoveredTools], prompts);
  if (hasStructuredTranscript(task)) return withPrompts([...task.richActivity, ...uncoveredTools], prompts);

  const result: TaskStep[] = [
    ...task.responses.map(screenText),
    ...prompts,
    ...task.richActivity.filter((item) => item.type === "tool"),
    ...uncoveredTools,
  ];
  return result.sort((left, right) => {
    const leftTime = timeOf(left);
    const rightTime = timeOf(right);
    if (!leftTime) return 1;
    if (!rightTime) return -1;
    return Date.parse(leftTime) - Date.parse(rightTime);
  });
}

// When a step happened.
function timeOf(item: TaskStep): string | undefined {
  switch (item.type) {
    case "message":
    case "prompt":
      return item.message.time;
    case "tool":
      return item.toolCall.timestamp;
    case "thinking":
      return item.timestamp;
  }
}

// withPrompts puts each steered prompt before the first activity that
// came after it; the activity is in order already. A prompt nothing came
// after goes last.
function withPrompts(activity: TaskStep[], prompts: TaskStep[]): TaskStep[] {
  if (prompts.length === 0) return activity;
  const result: TaskStep[] = [];
  let next = 0;
  for (const item of activity) {
    const time = Date.parse(timeOf(item) ?? "");
    while (next < prompts.length && Date.parse(timeOf(prompts[next]) ?? "") <= time) result.push(prompts[next++]);
    result.push(item);
  }
  return [...result, ...prompts.slice(next)];
}

export function toSearchableTask(task: TaskSection) {
  const activity = getTaskActivity(task);
  return {
    prompt: task.prompt.content,
    steered: task.steered.map((message) => message.content),
    responses: activity
      .filter(
        (item): item is Extract<TaskStep, {type: "message"}> =>
          item.type === "message",
      )
      .map((item) => item.message.content),
    tools: task.toolCalls.map((tool) => ({
      name: tool.name,
      input: formatToolInput(tool.input),
      result: tool.result,
      isError: tool.isError,
    })),
  };
}

export function countTaskMatches(task: TaskSection, query: string) {
  const normalized = query.trim().toLocaleLowerCase();
  if (!normalized) return 0;
  const searchable = toSearchableTask(task);
  return [
    searchable.prompt,
    ...searchable.steered,
    ...searchable.responses,
    ...searchable.tools.flatMap((tool) => [
      tool.name,
      tool.input ?? "",
      tool.result ?? "",
    ]),
  ].reduce(
    (total, content) =>
      total + content.toLocaleLowerCase().split(normalized).length - 1,
    0,
  );
}
