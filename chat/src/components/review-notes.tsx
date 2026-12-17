"use client";

import {createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode} from "react";
import TextareaAutosize from "react-textarea-autosize";
import {LoaderCircle, MessageSquareText, Pencil, Send, Trash2} from "lucide-react";
import {toast} from "sonner";
import {Button} from "./ui/button";
import {useChatActions, useChatSelector, type SendResult} from "./chat-provider";
import {useFileViewer} from "./file-viewer-context";
import {isImeComposing} from "@/lib/keys";
import {
  formatNotes,
  noteLines,
  notesForEpoch,
  notesStorageKey,
  parseStoredNotes,
  serializeNotes,
  sortedNotes,
  type ReviewNote,
  type StoredNotes,
} from "@/lib/review-notes";
import {usePersisted} from "@/lib/use-persisted";
import {cn} from "@/lib/utils";

export interface ReviewNotes {
  notes: ReviewNote[];
  add: (note: Omit<ReviewNote, "id" | "createdAt">) => void;
  update: (id: string, body: string) => void;
  remove: (id: string) => void;
  // Sends notes to the agent as one message, queued like any message
  // while it works, and drops them once the server has it.
  send: (notes: ReviewNote[]) => Promise<boolean>;
  sending: boolean;
}

const ReviewNotesContext = createContext<ReviewNotes | null>(null);

// The notes on the changes, or null outside a ReviewNotesProvider.
export function useReviewNotes(): ReviewNotes | null {
  return useContext(ReviewNotesContext);
}

const empty: StoredNotes = {epoch: "", notes: []};

// Holds the notes the user writes in the file viewer, for the server the
// chat shows: in localStorage, so a reload keeps them, until they are sent
// or the conversation is cleared (its epoch changes).
export function ReviewNotesProvider({children}: {children: ReactNode}) {
  const scope = useChatSelector((chat) => chat.storageScope);
  const epoch = useChatSelector((chat) => chat.epoch);
  const {sendMessage} = useChatActions();
  return (
    <ReviewNotesHolder scope={scope} epoch={epoch} sendMessage={sendMessage}>
      {children}
    </ReviewNotesHolder>
  );
}

// ReviewNotesHolder is ReviewNotesProvider given the chat's parts: the
// storage scope (the server), the conversation's epoch and how a message
// is sent.
export function ReviewNotesHolder({
  scope,
  epoch,
  sendMessage,
  children,
}: {
  scope: string;
  epoch: string;
  sendMessage: (message: string) => Promise<SendResult>;
  children: ReactNode;
}) {
  const [stored, setStored] = useState<StoredNotes>(empty);
  const [restored, setRestored] = useState(false);
  const [sending, setSending] = useState(false);
  usePersisted(notesStorageKey(scope), stored, serializeNotes, (value) => {
    setStored(value ? parseStoredNotes(value) : empty);
    setRestored(true);
  });
  useEffect(() => {
    if (restored) setStored((current) => notesForEpoch(current, epoch));
  }, [epoch, restored, stored.epoch]);

  const change = useCallback((next: (notes: ReviewNote[]) => ReviewNote[]) => setStored((current) => ({...current, notes: next(current.notes)})), []);
  const send = useCallback(
    async (notes: ReviewNote[]) => {
      if (notes.length === 0) return false;
      setSending(true);
      try {
        const result = await sendMessage(formatNotes(notes));
        if (result.ok) {
          const sent = new Set(notes.map((note) => note.id));
          change((current) => current.filter((note) => !sent.has(note.id)));
          toast.success(notes.length === 1 ? "Note sent to the agent" : `${notes.length} notes sent to the agent`);
        }
        return result.ok;
      } finally {
        setSending(false);
      }
    },
    [change, sendMessage],
  );
  const value = useMemo<ReviewNotes>(
    () => ({
      notes: stored.notes,
      add: (note) => change((current) => [...current, {...note, id: crypto.randomUUID(), createdAt: Date.now()}]),
      update: (id, body) => change((current) => current.map((note) => (note.id === id ? {...note, body} : note))),
      remove: (id) => change((current) => current.filter((note) => note.id !== id)),
      send,
      sending,
    }),
    [change, send, sending, stored.notes],
  );
  return <ReviewNotesContext.Provider value={value}>{children}</ReviewNotesContext.Provider>;
}

// countNotes says how many notes there are: "1 note", "3 notes".
export function countNotes(count: number): string {
  return count === 1 ? "1 note" : `${count} notes`;
}

// The dock's card while notes wait to be sent: how many, Review (the file
// viewer on the first note's file, with the notes) and Send all.
export function ReviewNotesDock() {
  const reviewNotes = useReviewNotes();
  const viewer = useFileViewer();
  if (!reviewNotes || reviewNotes.notes.length === 0) return null;
  const {notes, send, sending} = reviewNotes;
  const first = sortedNotes(notes)[0];
  return (
    <section
      data-review-notes
      aria-label="Notes on the changes"
      className="flex min-w-0 items-center gap-2 rounded-xl border bg-card px-3 py-2 text-xs text-muted-foreground shadow-sm"
    >
      <MessageSquareText className="size-3.5 shrink-0" aria-hidden="true" />
      <p className="min-w-0 flex-1">
        {countNotes(notes.length)} on the changes, not sent yet
      </p>
      {viewer && (
        <button
          type="button"
          onClick={() => viewer.open({path: first.path, tab: "diff", notes: true})}
          className="shrink-0 rounded-lg border px-2.5 py-1 font-medium text-foreground outline-none transition hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"
        >
          Review
        </button>
      )}
      <button
        type="button"
        onClick={() => void send(notes)}
        disabled={sending}
        className="flex shrink-0 items-center gap-1 rounded-lg bg-primary px-2.5 py-1 font-medium text-primary-foreground outline-none transition hover:bg-primary/90 focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60"
      >
        {sending ? <LoaderCircle className="size-3 animate-spin" /> : <Send className="size-3" />}
        Send notes
      </button>
    </section>
  );
}

// NoteEditor writes a note: ⌘/Ctrl+Enter saves, Escape cancels (and
// doesn't close the viewer).
export function NoteEditor({
  label,
  initial = "",
  onSave,
  onCancel,
  onChange,
  hint,
}: {
  label: string;
  initial?: string;
  onSave: (body: string) => void;
  onCancel: () => void;
  onChange?: (body: string) => void;
  hint?: string;
}) {
  const [body, setBody] = useState(initial);
  const save = () => {
    if (body.trim()) onSave(body.trim());
  };
  return (
    <div className="grid gap-1.5 rounded-lg border bg-card p-2 font-sans text-foreground shadow-sm" data-note-editor>
      <label className="grid gap-1">
        <span className="text-[11px] font-medium text-muted-foreground">{label}</span>
        <TextareaAutosize
          autoFocus
          minRows={2}
          maxRows={8}
          value={body}
          onChange={(event) => {
            setBody(event.target.value);
            onChange?.(event.target.value);
          }}
          onKeyDown={(event) => {
            if (event.key === "Escape") {
              event.preventDefault();
              event.stopPropagation();
              onCancel();
            } else if (event.key === "Enter" && (event.metaKey || event.ctrlKey) && !isImeComposing(event)) {
              event.preventDefault();
              save();
            }
          }}
          placeholder="What should the agent change here?"
          className="w-full resize-none rounded-md border bg-background px-2.5 py-2 text-[13px] leading-5 outline-none transition focus:border-ring focus:ring-2 focus:ring-ring/20"
        />
      </label>
      {hint && <p className="text-[11px] text-muted-foreground">{hint}</p>}
      <div className="flex justify-end gap-1.5">
        <Button type="button" size="sm" variant="ghost" className="h-8" onClick={onCancel}>
          Cancel
        </Button>
        <Button type="button" size="sm" className="h-8" onClick={save} disabled={!body.trim()} title="Save (⌘/Ctrl+Enter)">
          Save note
        </Button>
      </div>
    </div>
  );
}

// A note as the viewer shows it, with Edit and Delete; path shows its file
// (in the notes panel, which lists every file's).
export function NoteCard({note, path, onOpenFile}: {note: ReviewNote; path?: boolean; onOpenFile?: () => void}) {
  const reviewNotes = useReviewNotes();
  const [editing, setEditing] = useState(false);
  if (!reviewNotes) return null;
  const where = noteLines(note);
  // What the buttons name: the file too where several files' notes show.
  const named = path ? `${note.path}, ${where.toLowerCase()}` : where.toLowerCase();
  if (editing) {
    return (
      <NoteEditor
        label={`Edit the note on ${named}`}
        initial={note.body}
        onSave={(body) => {
          reviewNotes.update(note.id, body);
          setEditing(false);
        }}
        onCancel={() => setEditing(false)}
      />
    );
  }
  return (
    <article className="grid gap-1 rounded-lg border bg-card px-2.5 py-2 font-sans text-[13px] text-foreground shadow-sm" data-review-note={note.id}>
      <header className="flex min-w-0 items-center gap-1.5 text-[11px] text-muted-foreground">
        {path &&
          (onOpenFile ? (
            <button type="button" onClick={onOpenFile} className="min-w-0 truncate font-mono underline-offset-2 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring" title={`Open ${note.path}`}>
              {note.path}
            </button>
          ) : (
            <span className="min-w-0 truncate font-mono">{note.path}</span>
          ))}
        <span className="shrink-0 font-medium">{where}</span>
        <span className="ml-auto flex shrink-0 items-center">
          <Button type="button" size="icon" variant="ghost" className="size-8 sm:size-7" aria-label={`Edit the note on ${named}`} title="Edit" onClick={() => setEditing(true)}>
            <Pencil className="size-3.5" />
          </Button>
          <Button
            type="button"
            size="icon"
            variant="ghost"
            className="size-8 sm:size-7"
            aria-label={`Delete the note on ${named}`}
            title="Delete"
            onClick={() => reviewNotes.remove(note.id)}
          >
            <Trash2 className="size-3.5" />
          </Button>
        </span>
      </header>
      {note.excerpt && <p className="truncate font-mono text-[11px] text-muted-foreground">{note.excerpt}</p>}
      <p className="whitespace-pre-wrap break-words">{note.body}</p>
    </article>
  );
}

// The file viewer's notes panel: every note, the file shown's first, a
// note on the whole file, and sending this file's notes or all of them.
export function ReviewNotesPanel({path, onClose, className}: {path: string; onClose: () => void; className?: string}) {
  const reviewNotes = useReviewNotes();
  const viewer = useFileViewer();
  const [adding, setAdding] = useState(false);
  if (!reviewNotes) return null;
  const {notes, send, sending, add} = reviewNotes;
  const sorted = sortedNotes(notes);
  const here = sorted.filter((note) => note.path === path);
  const elsewhere = sorted.filter((note) => note.path !== path);
  return (
    <aside aria-label="Notes on the changes" className={cn("flex min-h-0 flex-col bg-muted/20", className)}>
      <div className="flex shrink-0 items-center gap-2 border-b px-3 py-2">
        <h3 className="text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">Notes</h3>
        <span className="text-xs text-muted-foreground">{countNotes(notes.length)}</span>
        <Button type="button" size="sm" variant="ghost" className="ml-auto h-8" onClick={onClose}>
          Done
        </Button>
      </div>
      <div className="min-h-0 flex-1 space-y-2 overflow-auto overscroll-contain p-3">
        {adding ? (
          <NoteEditor
            label={`Note on the whole file ${path}`}
            onSave={(body) => {
              add({path, body});
              setAdding(false);
            }}
            onCancel={() => setAdding(false)}
          />
        ) : (
          <Button type="button" size="sm" variant="outline" className="h-8 w-full" onClick={() => setAdding(true)}>
            <MessageSquareText />
            Note on the whole file
          </Button>
        )}
        {notes.length === 0 && (
          <p className="px-1 py-2 text-[13px] text-muted-foreground">
            Click a line number in the Diff or File tab to write a note on that line; shift-click or drag for several lines.
            Notes are sent to the agent together.
          </p>
        )}
        {here.map((note) => (
          <NoteCard key={note.id} note={note} path />
        ))}
        {elsewhere.length > 0 && <h4 className="px-1 pt-2 text-[11px] font-medium text-muted-foreground">Other files</h4>}
        {elsewhere.map((note) => (
          <NoteCard
            key={note.id}
            note={note}
            path
            onOpenFile={viewer ? () => viewer.open({path: note.path, line: note.startLine, tab: "diff", notes: true}) : undefined}
          />
        ))}
      </div>
      {notes.length > 0 && (
        <div className="flex shrink-0 flex-wrap justify-end gap-1.5 border-t px-3 py-2 pb-[calc(env(safe-area-inset-bottom)+0.5rem)]">
          {here.length > 0 && elsewhere.length > 0 && (
            <Button type="button" size="sm" variant="outline" className="h-8" disabled={sending} onClick={() => void send(here)}>
              Send this file&apos;s ({here.length})
            </Button>
          )}
          <Button type="button" size="sm" className="h-8" disabled={sending} onClick={() => void send(notes)}>
            {sending ? <LoaderCircle className="animate-spin" /> : <Send />}
            {notes.length === 1 ? "Send the note" : `Send all ${notes.length} notes`}
          </Button>
        </div>
      )}
    </aside>
  );
}
