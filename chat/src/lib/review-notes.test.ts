import {describe, expect, test} from "bun:test";
import {
  excerptOf,
  formatNote,
  formatNotes,
  MAX_EXCERPT,
  noteLines,
  notesForEpoch,
  notesStorageKey,
  parseStoredNotes,
  serializeNotes,
  sortedNotes,
  type ReviewNote,
} from "./review-notes";

const note = (fields: Partial<ReviewNote>): ReviewNote => ({id: "n", path: "lib/foo.go", body: "fix it", createdAt: 1, ...fields});

describe("excerptOf", () => {
  test("the line trimmed", () => {
    expect(excerptOf("\tfunc foo() {  ")).toBe("func foo() {");
  });
  test("none for a blank line", () => {
    expect(excerptOf("   ")).toBeUndefined();
    expect(excerptOf(undefined)).toBeUndefined();
  });
  test("cut short", () => {
    const excerpt = excerptOf("x".repeat(500))!;
    expect(excerpt).toHaveLength(MAX_EXCERPT);
    expect(excerpt.endsWith("…")).toBe(true);
  });
});

describe("noteLines", () => {
  test("a line, a range, the file", () => {
    expect(noteLines({startLine: 12, endLine: 12})).toBe("Line 12");
    expect(noteLines({startLine: 12})).toBe("Line 12");
    expect(noteLines({startLine: 12, endLine: 18})).toBe("Lines 12-18");
    expect(noteLines({})).toBe("Whole file");
  });
});

describe("formatNote", () => {
  test("lines with their excerpt", () => {
    expect(formatNote(note({startLine: 12, endLine: 18, excerpt: "func foo() {", body: "rename this and add a test"}))).toBe(
      "File: lib/foo.go\nLines: 12-18\nExcerpt: func foo() {\nNote: rename this and add a test",
    );
  });
  test("one line", () => {
    expect(formatNote(note({startLine: 3, endLine: 3}))).toBe("File: lib/foo.go\nLine: 3\nNote: fix it");
  });
  test("the whole file", () => {
    expect(formatNote(note({body: "split this file"}))).toBe("File: lib/foo.go\nScope: whole file\nNote: split this file");
  });
  test("a note of several lines stays one block", () => {
    expect(formatNote(note({body: "first\r\nsecond\n\nthird\n"}))).toBe("File: lib/foo.go\nScope: whole file\nNote: first\n  second\n\n  third");
  });
});

describe("formatNotes", () => {
  test("grouped by file in the order they were written, by line within one", () => {
    const notes = [
      note({id: "a", path: "b.go", startLine: 9, endLine: 9, createdAt: 1}),
      note({id: "b", path: "a.go", startLine: 2, endLine: 2, createdAt: 2}),
      note({id: "c", path: "b.go", startLine: 1, endLine: 4, createdAt: 3}),
      note({id: "d", path: "b.go", createdAt: 4, body: "whole"}),
    ];
    expect(sortedNotes(notes).map((n) => n.id)).toEqual(["d", "c", "a", "b"]);
    expect(formatNotes(notes)).toBe(
      [
        "Notes on the changes:",
        "File: b.go\nScope: whole file\nNote: whole",
        "File: b.go\nLines: 1-4\nNote: fix it",
        "File: b.go\nLine: 9\nNote: fix it",
        "File: a.go\nLine: 2\nNote: fix it",
      ].join("\n\n"),
    );
  });
});

describe("storage", () => {
  test("a key per server", () => {
    expect(notesStorageKey("http://localhost:3284")).toBe("agentapi.chat.review-notes:http://localhost:3284");
  });
  test("round trip, nothing kept without notes", () => {
    const stored = {epoch: "e1", notes: [note({startLine: 2, endLine: 3})]};
    expect(parseStoredNotes(serializeNotes(stored)!)).toEqual(stored);
    expect(serializeNotes({epoch: "e1", notes: []})).toBeNull();
  });
  test("broken notes are dropped, a broken value throws", () => {
    const stored = JSON.stringify({epoch: "e1", notes: [note({}), {id: 1}, null, note({id: "bad", startLine: 0}), note({id: "bad2", startLine: 5, endLine: 2})]});
    expect(parseStoredNotes(stored).notes.map((n) => n.id)).toEqual(["n"]);
    expect(() => parseStoredNotes("[]")).toThrow();
    expect(() => parseStoredNotes("{")).toThrow();
  });
});

describe("notesForEpoch", () => {
  const notes = [note({})];
  test("kept in the same conversation", () => {
    const stored = {epoch: "e1", notes};
    expect(notesForEpoch(stored, "e1")).toBe(stored);
  });
  test("kept while the epoch is unknown", () => {
    const stored = {epoch: "e1", notes};
    expect(notesForEpoch(stored, "")).toBe(stored);
  });
  test("notes written before the chat knew the epoch take it on", () => {
    expect(notesForEpoch({epoch: "", notes}, "e2")).toEqual({epoch: "e2", notes});
  });
  test("dropped when the conversation is another", () => {
    expect(notesForEpoch({epoch: "e1", notes}, "e2")).toEqual({epoch: "e2", notes: []});
  });
});
