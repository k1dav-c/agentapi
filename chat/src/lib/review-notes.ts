// Notes on the changes: what the user writes on a file's lines (or on the
// whole file) in the file viewer, queued in the browser and sent to the
// agent as one message.

export interface ReviewNote {
  id: string;
  // The file's path as the server shows it: relative to the agent's
  // working directory, or absolute in the temporary directory.
  path: string;
  // The lines (1-based, on the file as it is now, the diff's new side),
  // or none for a note on the whole file.
  startLine?: number;
  endLine?: number;
  // The first line noted, trimmed and cut short, so the agent finds it
  // after the lines moved.
  excerpt?: string;
  body: string;
  createdAt: number;
}

// What is kept in localStorage for a server: the conversation's epoch the
// notes were written in, and the notes.
export interface StoredNotes {
  epoch: string;
  notes: ReviewNote[];
}

export const MAX_EXCERPT = 120;

// excerptOf is the text a note quotes of its first line: trimmed and cut at
// MAX_EXCERPT characters.
export function excerptOf(line: string | undefined): string | undefined {
  const text = line?.trim();
  if (!text) return undefined;
  return text.length > MAX_EXCERPT ? `${text.slice(0, MAX_EXCERPT - 1)}…` : text;
}

// noteLines names a note's lines: "Line 12", "Lines 12-18", or "Whole file".
export function noteLines(note: Pick<ReviewNote, "startLine" | "endLine">): string {
  if (note.startLine === undefined) return "Whole file";
  const end = note.endLine ?? note.startLine;
  return end === note.startLine ? `Line ${note.startLine}` : `Lines ${note.startLine}-${end}`;
}

// sortedNotes orders notes by file, the files in the order their first
// note was written, and within a file the whole-file note first, then by
// line.
export function sortedNotes(notes: readonly ReviewNote[]): ReviewNote[] {
  const fileOrder = new Map<string, number>();
  for (const note of [...notes].sort((a, b) => a.createdAt - b.createdAt)) {
    if (!fileOrder.has(note.path)) fileOrder.set(note.path, fileOrder.size);
  }
  return [...notes].sort(
    (a, b) =>
      fileOrder.get(a.path)! - fileOrder.get(b.path)! ||
      (a.startLine ?? 0) - (b.startLine ?? 0) ||
      (a.endLine ?? 0) - (b.endLine ?? 0) ||
      a.createdAt - b.createdAt,
  );
}

// formatNote is one note as the message has it. A note of several lines
// keeps them, indented under its first.
export function formatNote(note: ReviewNote): string {
  const lines = [`File: ${note.path}`];
  if (note.startLine === undefined) {
    lines.push("Scope: whole file");
  } else {
    const end = note.endLine ?? note.startLine;
    lines.push(end === note.startLine ? `Line: ${note.startLine}` : `Lines: ${note.startLine}-${end}`);
    if (note.excerpt) lines.push(`Excerpt: ${note.excerpt}`);
  }
  const body = note.body.trim().replace(/\r\n?/g, "\n").split("\n");
  lines.push(`Note: ${body[0]}`, ...body.slice(1).map((line) => (line ? `  ${line}` : "")));
  return lines.join("\n");
}

// formatNotes is the message that sends notes to the agent, in
// sortedNotes's order.
export function formatNotes(notes: readonly ReviewNote[]): string {
  return ["Notes on the changes:", ...sortedNotes(notes).map(formatNote)].join("\n\n");
}

// The localStorage key of a server's notes.
export function notesStorageKey(scope: string): string {
  return `agentapi.chat.review-notes:${scope}`;
}

// parseStoredNotes reads what notesStorageKey holds; it throws on anything
// else, which usePersisted then removes.
export function parseStoredNotes(stored: string): StoredNotes {
  const value = JSON.parse(stored) as Partial<StoredNotes> | null;
  if (!value || typeof value.epoch !== "string" || !Array.isArray(value.notes)) throw new Error("not stored notes");
  const notes = value.notes.filter(
    (note): note is ReviewNote =>
      Boolean(note) &&
      typeof note.id === "string" &&
      typeof note.path === "string" &&
      typeof note.body === "string" &&
      typeof note.createdAt === "number" &&
      (note.startLine === undefined || (Number.isInteger(note.startLine) && note.startLine >= 1)) &&
      (note.endLine === undefined || (Number.isInteger(note.endLine) && note.endLine >= (note.startLine ?? 1))),
  );
  return {epoch: value.epoch, notes};
}

// serializeNotes is what notesStorageKey keeps: nothing without notes.
export function serializeNotes(stored: StoredNotes): string | null {
  return stored.notes.length > 0 ? JSON.stringify(stored) : null;
}

// notesForEpoch is stored once the conversation's epoch is epoch: notes
// written before the chat knew an epoch take it on; notes of another
// epoch were on a conversation that was cleared or rewritten, so they go.
// An unknown epoch ("", before the chat connects) changes nothing.
export function notesForEpoch(stored: StoredNotes, epoch: string): StoredNotes {
  if (!epoch || stored.epoch === epoch) return stored;
  if (!stored.epoch) return {epoch, notes: stored.notes};
  return {epoch, notes: []};
}
