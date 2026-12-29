"use client";

import {useState, type FormEvent} from "react";
import TextareaAutosize from "react-textarea-autosize";
import {Button} from "@/components/ui/button";
import {isImeComposing} from "@/lib/keys";
import {cn} from "@/lib/utils";

// RedoForm asks what a task's agent should change, for Needs redo in the
// Inbox and on Tasks: name is the agent's, whom onSend tells.
export function RedoForm({name, busy, onSend, onCancel, className}: {name: string; busy: boolean; onSend: (change: string) => void; onCancel: () => void; className?: string}) {
  const [text, setText] = useState("");
  const change = text.trim();
  const send = (event: FormEvent | React.KeyboardEvent) => {
    event.preventDefault();
    if (change && !busy) onSend(change);
  };
  return (
    <form onSubmit={send} className={cn("grid gap-2", className)}>
      <TextareaAutosize
        autoFocus
        minRows={2}
        maxRows={8}
        value={text}
        disabled={busy}
        onChange={(event) => setText(event.target.value)}
        onKeyDown={(event) => {
          if (event.key === "Enter" && (event.metaKey || event.ctrlKey) && !isImeComposing(event)) send(event);
          if (event.key === "Escape") {
            event.stopPropagation();
            onCancel();
          }
        }}
        aria-label={`What ${name} should change`}
        placeholder={`What should change? It goes to ${name}.`}
        className="w-full resize-none rounded-lg border bg-background px-2.5 py-2 text-base leading-6 outline-none focus:border-ring focus:ring-2 focus:ring-ring/20 sm:text-sm sm:leading-5"
      />
      <div className="flex justify-end gap-2">
        <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={onCancel}>
          Cancel
        </Button>
        <Button type="submit" size="sm" disabled={busy || !change}>
          Send back
        </Button>
      </div>
    </form>
  );
}
