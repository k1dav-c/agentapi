"use client";

import {useEffect, useMemo, useRef, useState, type ReactNode} from "react";
import dynamic from "next/dynamic";
import {FileViewerContext, type FileViewer, type FileViewerRequest} from "./file-viewer-context";
import {ReviewNotesProvider} from "./review-notes";
import {dialogPart} from "./lazy-part";
import {useChatSelector} from "./chat-provider";
import {previewKind} from "@/lib/file-preview";
import {loadPart} from "@/lib/load-part";
import {track, type InsightsProps} from "@/lib/insights";

// openedAs is how a file opened shows, for the insights: its changes, or
// what kind of file it is.
export function openedAs(path: string, changes: boolean): InsightsProps<"file.open">["variant"] {
  if (changes) return "diff";
  const kind = previewKind(path);
  if (!kind) return "text";
  return kind === "mermaid" ? "other" : kind;
}

// The dialog loads after the page (it isn't needed for the first paint),
// like the Explorer, and is fetched in the background soon after so the
// first file opens without waiting for it.
const loadDialog = () => loadPart(() => import("./file-viewer-dialog").then((module) => module.FileViewerDialog));
const FileViewerDialog = dynamic(dialogPart(loadDialog, (props) => props.open), {ssr: false});

// Lets anything in the chat open a file the agent works on: its contents
// and its changes (useFileViewer().open), and holds the notes the user
// writes on them (useReviewNotes). The viewer shows one file at a time.
export function FileViewerProvider({children}: {children: ReactNode}) {
  const scope = useChatSelector((chat) => chat.storageScope);
  const [request, setRequest] = useState<(FileViewerRequest & {id: number}) | null>(null);
  const [open, setOpen] = useState(false);
  const nextID = useRef(0);
  const viewer = useMemo<FileViewer>(
    () => ({
      open: (next) => {
        // Every open is a new request, so the dialog reads the file again:
        // files change while the agent works.
        nextID.current += 1;
        setRequest({...next, id: nextID.current});
        // The file found for one that wasn't there was counted as that one.
        if (!next.replaces) track("file.open", {variant: openedAs(next.path, Boolean(next.change) || next.tab === "diff")});
        setOpen(true);
      },
    }),
    [],
  );

  // The viewer had tabs until v6.7, kept under this key.
  useEffect(() => {
    try {
      localStorage.removeItem(`agentapi.chat.file-tabs:${scope}`);
    } catch {
      // No storage: nothing was kept.
    }
  }, [scope]);

  useEffect(() => {
    const timer = window.setTimeout(() => void loadDialog().catch(() => undefined), 3000);
    return () => window.clearTimeout(timer);
  }, []);

  return (
    <FileViewerContext.Provider value={viewer}>
      <ReviewNotesProvider>
        {children}
        {request && <FileViewerDialog request={request} open={open} onOpenChange={setOpen} />}
      </ReviewNotesProvider>
    </FileViewerContext.Provider>
  );
}
