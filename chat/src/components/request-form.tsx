"use client";

import {useState, type ReactNode} from "react";
import TextareaAutosize from "react-textarea-autosize";
import {ClipboardList, MessageCircleQuestion, ShieldQuestion} from "lucide-react";
import {toast} from "sonner";
import {
  CardStatus,
  CommandBlock,
  DecisionCardShell,
  MarkdownDetail,
  TONE_CLASS,
  optionRowClass,
  useTitleClamped,
} from "./decision-card";
import {QuestionSteps} from "./question-steps";
import {Kbd} from "./ui/kbd";
import {isImeComposing} from "@/lib/keys";
import {useNumberKeys} from "@/lib/use-number-keys";
import {cn} from "@/lib/utils";
import {
  approvalCommand,
  optionResponse,
  optionTakesFeedback,
  optionTone,
  respondErrorMessage,
  type NativeRequest,
  type RequestOption,
  type RequestResponse,
} from "@/lib/native-requests";
import {ApiError} from "@/lib/http";

const KIND_META = {
  approval: { label: "Approval", icon: ShieldQuestion },
  question: { label: "Question", icon: MessageCircleQuestion },
  plan: { label: "Plan", icon: ClipboardList },
} as const;

// RequestForm is a request the agent waits on, answered in place: an
// approval or a plan by one of its options, a question step by step.
// onRespond sends the answer, and throws when it doesn't get there. total is
// how many wait. keyboard has the number keys pick its options and a question
// take the focus: for the one card a page docks, not for one among others.
export function RequestForm({
  request,
  total,
  onRespond,
  keyboard = true,
}: {
  request: NativeRequest;
  total: number;
  onRespond: (response: RequestResponse) => Promise<unknown>;
  keyboard?: boolean;
}) {
  const [sending, setSending] = useState(false);
  const [error, setError] = useState("");
  const meta = KIND_META[request.kind] ?? KIND_META.approval;

  const respond = async (response: RequestResponse) => {
    if (sending) return;
    setSending(true);
    setError("");
    try {
      await onRespond(response);
    } catch (failure) {
      const message = respondErrorMessage(failure);
      setError(message);
      if (failure instanceof ApiError && (failure.status === 409 || failure.status === 404)) {
        toast.info(message);
      }
      setSending(false);
    }
  };

  // The body scrolls inside the card; the footer (what answers the
  // request, and how sending it went) stays in view.
  const card = (body: ReactNode, footer: ReactNode) => (
    <DecisionCardShell
      data-request-kind={request.kind}
      icon={meta.icon}
      label={meta.label}
      meta={
        <>
          {request.tool_name && <span className="normal-case tracking-normal text-muted-foreground">· {request.tool_name}</span>}
          {total > 1 && <span className="ml-auto normal-case tracking-normal text-muted-foreground">1 of {total} waiting</span>}
        </>
      }
      title={request.title}
      footer={
        <>
          {footer}
          <CardStatus className="px-3.5 pb-3 text-[11px]" status={sending ? "Sending your answer…" : ""} error={error} />
        </>
      }
    >
      {body}
    </DecisionCardShell>
  );

  return request.kind === "question" ? (
    <QuestionSteps request={request} sending={sending} onSubmit={respond} render={card} keyboard={keyboard} />
  ) : (
    <OptionsBody request={request} sending={sending} onRespond={respond} render={card} keyboard={keyboard} />
  );
}

// The command an approval runs, unless the title shows all of it.
function RequestCommand({ request }: { request: NativeRequest }) {
  const command = approvalCommand(request, useTitleClamped());
  return command ? <CommandBlock command={command} /> : null;
}

// An approval or a plan: the context, the options and optional feedback.
function OptionsBody({
  request,
  sending,
  onRespond,
  render,
  keyboard,
}: {
  request: NativeRequest;
  sending: boolean;
  onRespond: (response: RequestResponse) => void;
  render: (body: ReactNode, footer: ReactNode) => ReactNode;
  keyboard: boolean;
}) {
  const [feedback, setFeedback] = useState("");
  const options = request.options ?? [];
  const feedbackOption = options.find((option) => optionTakesFeedback(request, option));
  const [confirm, setConfirm] = useState<{requestId: string; optionId: string}>();
  const pending = confirm?.requestId === request.id ? options.find((option) => option.id === confirm.optionId && option.kind === "allow_always") : undefined;
  const choose = (option: RequestOption) => {
    if (option.kind === "allow_always") {
      setConfirm({requestId: request.id, optionId: option.id});
      return;
    }
    setConfirm(undefined);
    onRespond(optionResponse(request, option, feedback));
  };
  useNumberKeys(keyboard ? options.length : 0, (index) => choose(options[index]));

  const body = (
    // Hidden when there is nothing in it.
    <div className="grid gap-2 px-3.5 pb-1 pt-1 empty:hidden max-sm:px-3">
      {request.kind === "approval" && <RequestCommand request={request} />}
      {request.detail && <MarkdownDetail content={request.detail} tall={request.kind === "plan"} data-request-detail />}
    </div>
  );
  return render(body, (
    <div className="grid gap-2 px-3.5 pb-2 pt-2 max-sm:px-3">
      <div className={`grid gap-1.5 ${options.length <= 3 ? "sm:grid-flow-col sm:auto-cols-fr" : ""}`}>
        {options.map((option, index) => {
          const tone = optionTone(option.kind);
          const withFeedback = optionTakesFeedback(request, option) && feedback.trim() !== "";
          return (
            <button
              key={option.id}
              type="button"
              disabled={sending}
              onClick={() => choose(option)}
              title={option.description}
              data-option-kind={option.kind}
              className={`${optionRowClass} ${TONE_CLASS[tone]}`}
            >
              {keyboard && <Kbd inverted={tone === "primary"}>{index + 1}</Kbd>}
              <span className="min-w-0 flex-1">
                <span className="block font-medium [overflow-wrap:anywhere]">{withFeedback ? `${option.label} with feedback` : option.label}</span>
                {option.description && (
                  // Clamped: a permission rule can list long paths, which
                  // stretched every button of the row. The title shows it all.
                  // On a phone the feedback option has none: the field below
                  // says what it is for.
                  <span
                    className={cn(
                      "line-clamp-2 text-[11.5px] [overflow-wrap:anywhere] max-sm:line-clamp-1",
                      tone === "primary" ? "text-primary-foreground/75" : "text-muted-foreground",
                      option === feedbackOption && "max-sm:hidden",
                    )}
                  >
                    {option.description}
                  </span>
                )}
              </span>
            </button>
          );
        })}
      </div>
      {pending && (
        <div className="flex flex-wrap items-center gap-2 rounded-lg border p-2 text-sm">
          <span className="flex-1 break-words">{pending.label}?</span>
          <button type="button" className="rounded border px-3 py-2" disabled={sending} onClick={() => setConfirm(undefined)}>Cancel</button>
          <button type="button" className="rounded bg-primary px-3 py-2 text-primary-foreground" disabled={sending} onClick={() => {
            setConfirm(undefined);
            onRespond(optionResponse(request, pending, feedback));
          }}>Confirm permission</button>
        </div>
      )}
      {feedbackOption && (
        <label className="grid gap-1">
          <span className="sr-only">Feedback for the agent</span>
          <TextareaAutosize
            minRows={1}
            maxRows={4}
            value={feedback}
            disabled={sending}
            onChange={(event) => setFeedback(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Enter" && !event.shiftKey && !isImeComposing(event) && feedback.trim()) {
                event.preventDefault();
                choose(feedbackOption);
              }
            }}
            placeholder={
              request.kind === "plan"
                ? `What should change? Sent with “${feedbackOption.label}”`
                : "What to do instead (optional)"
            }
            className="w-full resize-none rounded-lg border bg-card px-2.5 py-2 text-[13px] leading-5 outline-none transition focus:border-ring focus:ring-2 focus:ring-ring/20"
          />
        </label>
      )}
    </div>
  ));
}
