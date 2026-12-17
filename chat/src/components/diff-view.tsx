"use client";

import {Fragment, memo, useMemo} from "react";
import {classifyDiffLines, diffLineNumbers, type DiffLineKind} from "@/lib/diff";
import {cn} from "@/lib/utils";
import {lineNotesContainer, lineNumberClass, useLineNotes} from "./line-notes";

const LINE_CLASS: Record<DiffLineKind, string> = {
  header: "font-semibold",
  hunk: "bg-white/[0.04] text-term-dim",
  add: "bg-diff-add/12 text-diff-add",
  del: "bg-diff-del/12 text-diff-del",
  context: "",
  meta: "italic text-term-dim",
};

// A unified diff in the terminal's colors: added and removed lines colored,
// hunk headers dimmed. Long lines scroll sideways rather than wrap, so the
// columns stay aligned; the box is focusable so the keyboard can scroll it.
// With notesPath (the file's path) the lines of the file as it is now
// (added and unchanged, numbered from the hunks' headers) have their
// number, which starts a note on the changes (useLineNotes).
// Memoized: the chat re-renders its parents while the agent streams.
export const DiffView = memo(function DiffView({diff, label, className, notesPath}: {diff: string; label: string; className?: string; notesPath?: string}) {
  const lines = useMemo(() => classifyDiffLines(diff), [diff]);
  const numbers = useMemo(() => (notesPath ? diffLineNumbers(lines) : []), [lines, notesPath]);
  const textByLine = useMemo(() => {
    const text = new Map<number, string>();
    numbers.forEach((number, index) => {
      if (number.new !== undefined) text.set(number.new, lines[index].text.slice(1));
    });
    return text;
  }, [lines, numbers]);
  const firstLine = numbers.find((number) => number.new !== undefined)?.new;
  const notes = useLineNotes(firstLine === undefined ? undefined : notesPath, (n) => textByLine.get(n), firstLine);
  let last = 0;
  for (const n of textByLine.keys()) last = Math.max(last, n);
  const width = `calc(${String(last).length}ch + 1rem)`;
  return (
    <div
      role="region"
      aria-label={label}
      tabIndex={0}
      className={cn(
        "overflow-auto overscroll-x-contain rounded-md bg-term font-mono text-xs leading-5 text-term-foreground outline-none [tab-size:4] focus-visible:ring-2 focus-visible:ring-ring",
        className,
      )}
    >
      <div className="min-w-max py-1.5" {...(notes ? lineNotesContainer : {})}>
        {lines.map((line, index) => {
          if (!notes) {
            return (
              <div key={index} data-diff-line={line.kind} className={cn("whitespace-pre px-3", LINE_CLASS[line.kind])}>
                {line.text || " "}
              </div>
            );
          }
          const number = numbers[index].new;
          const gutter = "sticky left-0 shrink-0 select-none bg-term px-2 text-right tabular-nums text-term-dim";
          return (
            <Fragment key={index}>
              <div data-diff-line={line.kind} className={cn("flex", LINE_CLASS[line.kind], number !== undefined && notes.picked(number) && "bg-state-working/15")}>
                {number === undefined ? (
                  <span aria-hidden="true" style={{width}} className={gutter} />
                ) : (
                  <button {...notes.numberProps(number)} style={{width}} className={cn(gutter, lineNumberClass(notes, number))}>
                    {number}
                  </button>
                )}
                <span className="whitespace-pre pl-1 pr-3">{line.text || " "}</span>
              </div>
              {number !== undefined && notes.after(number)}
            </Fragment>
          );
        })}
      </div>
    </div>
  );
});
