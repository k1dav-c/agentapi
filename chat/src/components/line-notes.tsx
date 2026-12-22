"use client";

import {useEffect, useMemo, useRef, useState, type HTMLAttributes, type KeyboardEvent, type ReactNode} from "react";
import {NoteCard, NoteEditor, useReviewNotes} from "./review-notes";
import {excerptOf, noteLines, type ReviewNote} from "@/lib/review-notes";
import {cn} from "@/lib/utils";
import {track} from "@/lib/insights";

// A note being written: the lines it is on (the line first picked, and the
// range to the last) and its text so far.
interface Draft {
  anchor: number;
  start: number;
  end: number;
  body: string;
}

export interface LineNotes {
  // The props of line n's number, a button that starts a note there.
  numberProps: (n: number) => HTMLAttributes<HTMLButtonElement> & {"data-note-line": number; type: "button"};
  // Whether line n is in the note being written, or in a note.
  picked: (n: number) => boolean;
  noted: (n: number) => boolean;
  // What follows line n: the notes that end there, and the note being
  // written when it ends there.
  after: (n: number) => ReactNode;
}

// The props of the element around a view's line numbers, which the arrow
// keys move between.
export const lineNotesContainer = {"data-note-lines": ""};

// useLineNotes lets the user write notes on the lines of the file at path
// in a view of it (its diff or its text): a click on a line number starts
// a note on that line; shift-click, a drag over the numbers, or on a touch
// screen a tap on another number while the note is empty, makes it a
// range. The numbers are one tab stop: the arrow keys move between them,
// Enter starts a note and Shift+Enter extends it. lineText is a line's
// text, for the note's excerpt. Null without notes (outside their
// provider) or without a path.
export function useLineNotes(path: string | undefined, lineText: (n: number) => string | undefined, firstLine = 1): LineNotes | null {
  const reviewNotes = useReviewNotes();
  const [draft, setDraft] = useState<Draft | null>(null);
  const [focusLine, setFocusLine] = useState<number | null>(null);
  const dragFrom = useRef<number | null>(null);
  const dragged = useRef(false);
  const pointerType = useRef("mouse");
  useEffect(() => {
    const up = () => {
      dragFrom.current = null;
    };
    window.addEventListener("pointerup", up);
    window.addEventListener("pointercancel", up);
    return () => {
      window.removeEventListener("pointerup", up);
      window.removeEventListener("pointercancel", up);
    };
  }, []);
  const notes = reviewNotes?.notes;
  const {byEnd, covered} = useMemo(() => {
    const byEnd = new Map<number, ReviewNote[]>();
    const covered = new Set<number>();
    for (const note of notes ?? []) {
      if (note.path !== path || note.startLine === undefined) continue;
      const end = note.endLine ?? note.startLine;
      byEnd.set(end, [...(byEnd.get(end) ?? []), note]);
      for (let line = note.startLine; line <= end && line - note.startLine < 10_000; line++) covered.add(line);
    }
    return {byEnd, covered};
  }, [notes, path]);
  if (!reviewNotes || !path) return null;

  const pick = (n: number, extend: boolean) =>
    setDraft((current) => {
      if (current && extend) return {...current, start: Math.min(current.anchor, n), end: Math.max(current.anchor, n)};
      // A second click on the same empty note closes it.
      if (current && !current.body.trim() && current.start === n && current.end === n) return null;
      return {anchor: n, start: n, end: n, body: current?.body ?? ""};
    });
  const moveFocus = (event: KeyboardEvent<HTMLButtonElement>, step: number) => {
    const numbers = Array.from(event.currentTarget.closest("[data-note-lines]")?.querySelectorAll<HTMLButtonElement>("[data-note-line]") ?? []);
    const next = numbers[numbers.indexOf(event.currentTarget) + step];
    if (next) {
      event.preventDefault();
      next.focus();
      next.scrollIntoView({block: "nearest"});
    }
  };
  const tabStop = focusLine ?? draft?.start ?? firstLine;

  return {
    numberProps: (n) => ({
      type: "button",
      "data-note-line": n,
      tabIndex: n === tabStop ? 0 : -1,
      "aria-label": `Line ${n}: write a note`,
      title: "Write a note on this line (shift-click or drag for several)",
      onFocus: () => setFocusLine(n),
      onPointerDown: (event) => {
        pointerType.current = event.pointerType;
        dragged.current = false;
        if (event.pointerType === "mouse" && event.button === 0 && !event.shiftKey) dragFrom.current = n;
      },
      onPointerEnter: (event) => {
        const from = dragFrom.current;
        if (from === null || from === n || (event.buttons & 1) === 0) return;
        dragged.current = true;
        setDraft((current) => ({anchor: from, start: Math.min(from, n), end: Math.max(from, n), body: current?.body ?? ""}));
      },
      onClick: (event) => {
        if (dragged.current) {
          dragged.current = false;
          return;
        }
        const tapToExtend = pointerType.current !== "mouse" && event.detail > 0 && draft !== null && !draft.body.trim() && draft.anchor !== n;
        pick(n, event.shiftKey || tapToExtend);
      },
      onKeyDown: (event) => {
        if (event.key === "ArrowDown") moveFocus(event, 1);
        else if (event.key === "ArrowUp") moveFocus(event, -1);
        else if (event.key === "Enter" || event.key === " ") {
          event.preventDefault();
          pick(n, event.shiftKey && draft !== null);
        }
      },
    }),
    picked: (n) => draft !== null && n >= draft.start && n <= draft.end,
    noted: (n) => covered.has(n),
    after: (n) => {
      const ending = byEnd.get(n);
      const editing = draft?.end === n;
      if (!ending && !editing) return null;
      return (
        <div className="sticky left-0 grid w-[min(40rem,calc(100vw-2rem))] gap-1.5 px-2 py-1.5 sm:w-[min(40rem,calc(100vw-6rem))]">
          {ending?.map((note) => <NoteCard key={note.id} note={note} />)}
          {editing && draft && (
            <NoteEditor
              key={`${draft.anchor}`}
              label={`Note on ${noteLines({startLine: draft.start, endLine: draft.end}).toLowerCase()} of ${path}`}
              initial={draft.body}
              hint={
                draft.start === draft.end
                  ? "Shift-click or drag line numbers for several lines; on a touch screen, tap the last line's number."
                  : undefined
              }
              onChange={(body) => setDraft((current) => (current ? {...current, body} : current))}
              onCancel={() => setDraft(null)}
              onSave={(body) => {
                reviewNotes.add({path, startLine: draft.start, endLine: draft.end, excerpt: excerptOf(lineText(draft.start)), body});
                track("diff.note_add");
                setDraft(null);
              }}
            />
          )}
        </div>
      );
    },
  };
}

// The class of a line number that is a LineNotes button: as the plain
// number looks, marked when its line has a note or is being noted.
export function lineNumberClass(notes: LineNotes, n: number): string {
  return cn(
    "cursor-pointer rounded-sm outline-none hover:text-term-foreground hover:underline focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring",
    notes.noted(n) && "font-semibold text-state-working",
    notes.picked(n) && "bg-state-working/30 text-term-foreground",
  );
}
