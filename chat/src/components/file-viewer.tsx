"use client";

import {useEffect, useMemo, useState, type ReactNode} from "react";
import dynamic from "next/dynamic";
import {FileViewerContext, type FileViewer} from "./file-viewer-context";
import {ReviewNotesProvider} from "./review-notes";
import {useChatSelector} from "./chat-provider";
import {
  activateTab,
  closeAllTabs,
  closeOtherTabs,
  closeTab,
  closeTabsToTheRight,
  emptyTabs,
  keepTab,
  openTab,
  parseStoredTabs,
  resolveTab,
  serializeTabs,
  setTabView,
  tabsStorageKey,
  togglePin,
  type FileTabs,
  type FileView,
} from "@/lib/file-tabs";
import {usePersisted} from "@/lib/use-persisted";
import {previewKind} from "@/lib/file-preview";
import {track, type InsightsProps} from "@/lib/insights";

// What the file viewer does to its tabs.
export interface FileTabActions {
  activate: (id: string) => void;
  keep: (id: string) => void;
  togglePin: (id: string) => void;
  close: (id: string) => void;
  closeOthers: (id: string) => void;
  closeToTheRight: (id: string) => void;
  closeAll: () => void;
  setView: (id: string, view: FileView) => void;
  resolve: (id: string, relative: string) => void;
}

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
const loadDialog = () => import("./file-viewer-dialog").then((module) => module.FileViewerDialog);
const FileViewerDialog = dynamic(loadDialog, {ssr: false});

// Lets anything in the chat open a file the agent works on: its contents
// and its changes (useFileViewer().open), and holds the notes the user
// writes on them (useReviewNotes). Each file opened is a tab of the
// viewer (lib/file-tabs), kept for the server in localStorage.
export function FileViewerProvider({children}: {children: ReactNode}) {
  const scope = useChatSelector((chat) => chat.storageScope);
  const [tabs, setTabs] = useState<FileTabs>(emptyTabs);
  const [open, setOpen] = useState(false);
  // The dialog mounts at the first open, and stays for its closing.
  const [opened, setOpened] = useState(false);
  const [notesOpen, setNotesOpen] = useState(false);
  usePersisted(tabsStorageKey(scope), tabs, serializeTabs, (stored) => setTabs(stored ? parseStoredTabs(stored) : emptyTabs));

  const viewer = useMemo<FileViewer>(
    () => ({
      open: ({path, line, change, tab, requestedPath, notes, preview, replaces}) => {
        // Opening a file that has a tab reads it again: files change
        // while the agent works.
        setTabs((current) => openTab(current, {path, line, change, view: tab, requestedPath, preview, replaces}));
        // The file found for one that wasn't there was counted as that one.
        if (!replaces) track("file.open", {variant: openedAs(path, Boolean(change) || tab === "diff")});
        setNotesOpen(Boolean(notes));
        setOpen(true);
        setOpened(true);
      },
    }),
    [],
  );
  const actions = useMemo<FileTabActions>(
    () => ({
      activate: (id) => setTabs((current) => activateTab(current, id)),
      keep: (id) => setTabs((current) => keepTab(current, id)),
      togglePin: (id) => setTabs((current) => togglePin(current, id)),
      close: (id) => setTabs((current) => closeTab(current, id)),
      closeOthers: (id) => setTabs((current) => closeOtherTabs(current, id)),
      closeToTheRight: (id) => setTabs((current) => closeTabsToTheRight(current, id)),
      closeAll: () => setTabs((current) => closeAllTabs(current)),
      setView: (id, view) => setTabs((current) => setTabView(current, id, view)),
      resolve: (id, relative) => setTabs((current) => resolveTab(current, id, relative)),
    }),
    [],
  );

  // Closing the last tab closes the viewer.
  const empty = tabs.tabs.length === 0;
  useEffect(() => {
    if (empty) setOpen(false);
  }, [empty]);

  useEffect(() => {
    const timer = window.setTimeout(() => void loadDialog().catch(() => undefined), 3000);
    return () => window.clearTimeout(timer);
  }, []);

  return (
    <FileViewerContext.Provider value={viewer}>
      <ReviewNotesProvider>
        {children}
        {opened && !empty && (
          <FileViewerDialog
            tabs={tabs}
            actions={actions}
            open={open}
            onOpenChange={setOpen}
            notesOpen={notesOpen}
            onNotesOpenChange={setNotesOpen}
          />
        )}
      </ReviewNotesProvider>
    </FileViewerContext.Provider>
  );
}
