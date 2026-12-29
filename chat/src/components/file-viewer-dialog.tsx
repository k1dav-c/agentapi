"use client";

import {Fragment, memo, useCallback, useEffect, useMemo, useRef, useState, type ReactNode, type SyntheticEvent} from "react";
import {Check, Copy, Eye, FileDiff, FileQuestion, FileText, GitCompare, ImageOff, MessageSquareText, RefreshCw, X} from "lucide-react";
import {Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle} from "./ui/dialog";
import {toast} from "sonner";
import {Tabs, TabsContent, TabsList, TabsTrigger} from "./ui/tabs";
import {Button} from "./ui/button";
import {useChatActions} from "./chat-provider";
import {CopyButton} from "./message-list/message-item";
import {DiffView} from "./diff-view";
import {PathLabel} from "./file-path";
import {MarkdownDocument} from "./processed-message";
import {MermaidDiagram} from "./mermaid-preview";
import {PDFPreview} from "./pdf-preview";
import {lineNotesContainer, lineNumberClass, useLineNotes} from "./line-notes";
import {ReviewNotesPanel, countNotes, useReviewNotes} from "./review-notes";
import {useFileViewer, type FileViewerRequest, type FileViewerTab} from "./file-viewer-context";
import {FileLoadError, LoadError, Loading, Notice} from "./file-viewer-status";
import type {FileContent, FileDiff as FileChanges, FileDiffStatus, FilePreview} from "@/lib/chat-api";
import {isRelativeRef, previewFrameURL, previewKind, previewMessage, resolveRelativeRef, type PreviewKind} from "@/lib/file-preview";
import {highlightCode, languageForPath, type CodeToken} from "@/lib/code-highlight";
import {cn} from "@/lib/utils";
import {track} from "@/lib/insights";
import {useLoaded, type Loaded} from "@/lib/use-loaded";
import {useCopy} from "@/lib/use-copy";
import {formatBytes} from "@/lib/format-size";

// The file viewer: a file the agent works on, with its contents (File), a
// preview of an HTML, Markdown, Mermaid, SVG or PDF file (Preview), and its
// changes (Diff): the change of the tool call it was opened from, and the
// uncommitted changes git sees. Wide on desktops, full screen on phones.
export function FileViewerDialog({
  request,
  open,
  onOpenChange,
}: {
  request: FileViewerRequest & {id: number};
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        // The header has its own close button.
        className="flex h-dvh max-h-dvh w-full max-w-none flex-col gap-0 overflow-hidden rounded-none border-0 p-0 outline-none sm:h-[min(88dvh,64rem)] sm:w-[min(72rem,calc(100vw-3rem))] sm:max-w-none sm:rounded-lg sm:border [&>[data-slot=dialog-close]]:hidden"
        onOpenAutoFocus={(event) => {
          // Focus the dialog rather than its first button, whose tooltip
          // would open; Tab moves on from there.
          event.preventDefault();
          (event.currentTarget as HTMLElement | null)?.focus();
        }}
        onKeyDown={(event) => {
          // ⌘F / Ctrl+F finds text in the file with the browser's search,
          // not in the tasks behind the dialog.
          if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "f") event.stopPropagation();
        }}
      >
        <FileViewerBody key={request.id} request={request} />
      </DialogContent>
    </Dialog>
  );
}

// A tab's panel scrolls by itself; it takes the focus for keyboard
// scrolling, so it shows it.
const panelClass =
  "min-h-0 overflow-auto overscroll-contain pb-[env(safe-area-inset-bottom)] focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring";

// The dialog's content for one request. A new request remounts it, so every
// open reads the file again.
function FileViewerBody({request}: {request: FileViewerRequest}) {
  const {getFileContent, getFileDiff, getFilePreview} = useChatActions();
  const {path, line, change} = request;
  const kind = previewKind(path);
  // A raster image shows on the File tab; SVG is text, so its image is the
  // preview.
  // A Markdown or Mermaid preview renders the file's text.
  const textPreview = kind === "markdown" || kind === "mermaid";
  const hasPreview = kind === "html" || kind === "pdf" || textPreview || (kind === "image" && /\.svg$/i.test(path));
  const [tab, setTab] = useState<FileViewerTab>(() => {
    if (request.tab && (request.tab !== "preview" || hasPreview)) return request.tab;
    if (change) return "diff";
    return textPreview || kind === "pdf" ? "preview" : "file";
  });
  const [file, loadFile] = useLoaded(useCallback(() => getFileContent(path), [getFileContent, path]));
  const [changes, loadChanges] = useLoaded(useCallback(() => getFileDiff(path), [getFileDiff, path]));
  const [page, loadPage] = useLoaded(useCallback(() => getFilePreview(path), [getFilePreview, path]));
  // Bumped to show an image again (Reload): its URL changes.
  const [imageVersion, setImageVersion] = useState(0);
  const reviewNotes = useReviewNotes();
  const [notesOpen, setNotesOpen] = useState(Boolean(request.notes));
  const noteCount = reviewNotes?.notes.length ?? 0;

  // Each tab reads its part when it is first shown.
  // Copy has the file's text at hand on a preview that is made of it, too.
  const needsFile = tab === "file" || (tab === "preview" && kind !== "pdf");
  useEffect(() => {
    if (needsFile && file === null) loadFile();
  }, [needsFile, file, loadFile]);
  useEffect(() => {
    if (tab === "diff" && changes === null) loadChanges();
  }, [tab, changes, loadChanges]);
  useEffect(() => {
    if (tab === "preview" && kind === "html" && page === null) loadPage();
  }, [tab, kind, page, loadPage]);

  // The server's path relative to the agent's working directory, once it
  // answered.
  const shownPath =
    (file?.state === "ready" && file.data.relative) ||
    (page?.state === "ready" && page.data.relative) ||
    (changes?.state === "ready" && changes.data.relative) ||
    path;
  // What the shown tab loads: an SVG preview is an <img> and a PDF's
  // preview reads its file, each by itself.
  const current = tab === "diff" ? changes : tab !== "preview" || textPreview ? file : kind === "html" ? page : null;
  const loading = current?.state === "loading";
  const reload = () => {
    setImageVersion((version) => version + 1);
    if (tab === "diff") loadChanges();
    else if (tab === "preview" && kind === "html") loadPage();
    else if (tab === "file" || textPreview) loadFile();
  };
  const reloadLabel = tab === "diff" ? "Reload the changes" : tab === "preview" ? "Reload the preview" : "Reload the file";

  return (
    <>
      <header className="flex shrink-0 items-center gap-1 border-b pb-1.5 pl-4 pr-2 pt-[calc(env(safe-area-inset-top)+0.375rem)] sm:pt-1.5">
        <FileText aria-hidden="true" className="mr-1 size-4 shrink-0 text-muted-foreground" />
        <DialogTitle className="min-w-0 flex-1 text-[13px] font-medium leading-5 tracking-normal" title={shownPath}>
          <PathLabel path={shownPath} />
        </DialogTitle>
        <DialogDescription className="sr-only">
          The file&apos;s contents and changes in the agent&apos;s working directory.
        </DialogDescription>
        <CopyButton content={shownPath} label="path" />
        {reviewNotes && (
          <Button
            type="button"
            size="sm"
            variant={notesOpen ? "secondary" : "ghost"}
            className="h-9 gap-1 px-2 text-muted-foreground sm:h-8"
            onClick={() => setNotesOpen(!notesOpen)}
            aria-pressed={notesOpen}
            aria-label={noteCount > 0 ? `Notes on the changes: ${countNotes(noteCount)}` : "Notes on the changes"}
            title="Notes on the changes, sent to the agent together"
          >
            <MessageSquareText className="size-4" />
            {noteCount > 0 && <span className="tabular-nums text-xs font-medium text-foreground">{noteCount}</span>}
          </Button>
        )}
        <Button
          type="button"
          size="icon"
          variant="ghost"
          className="size-9 text-muted-foreground sm:size-8"
          onClick={reload}
          disabled={loading}
          aria-label={reloadLabel}
          title="Reload"
        >
          <RefreshCw className={cn("size-4", loading && "motion-safe:animate-spin")} />
        </Button>
        <DialogClose asChild>
          <Button type="button" size="icon" variant="ghost" className="size-9 text-muted-foreground sm:size-8" aria-label="Close" title="Close (Esc)">
            <X className="size-4" />
          </Button>
        </DialogClose>
      </header>
      {request.requestedPath && (
        <p className="shrink-0 border-b bg-muted/40 px-4 py-1.5 text-xs text-muted-foreground" role="note">
          <span className="font-mono">{request.requestedPath}</span> isn&apos;t in the agent&apos;s working directory; this is the file
          found for it.
        </p>
      )}
      <div className="flex min-h-0 flex-1">
        <Tabs value={tab} onValueChange={(value) => setTab(value as FileViewerTab)} className={cn("min-h-0 min-w-0 flex-1 gap-0", notesOpen && "max-sm:hidden")}>
          <div className="flex shrink-0 items-center gap-2 border-b px-3 py-2 sm:px-4">
            <TabsList className={cn("grid w-full sm:inline-flex sm:w-auto", hasPreview ? "grid-cols-3" : "grid-cols-2")}>
              <TabsTrigger value="file" className="sm:px-4">
                <FileText />
                File
              </TabsTrigger>
              {hasPreview && (
                <TabsTrigger value="preview" className="sm:px-4">
                  <Eye />
                  Preview
                </TabsTrigger>
              )}
              <TabsTrigger value="diff" className="sm:px-4">
                <FileDiff />
                Diff
              </TabsTrigger>
            </TabsList>
            {tab !== "diff" && file?.state === "ready" && !file.data.binary && file.data.content && <CopyFile file={file.data} />}
          </div>
          <TabsContent value="file" className={panelClass}>
            <FilePane
              loaded={file}
              path={path}
              line={line}
              kind={kind}
              imageVersion={imageVersion}
              onRetry={loadFile}
              request={request}
              onShowPreview={hasPreview ? () => setTab("preview") : undefined}
            />
          </TabsContent>
          {hasPreview && kind && (
            <TabsContent value="preview" className={cn(panelClass, (kind === "html" || kind === "pdf") && "flex flex-col overflow-hidden pb-0")}>
              <PreviewPane kind={kind} path={path} file={file} page={page} imageVersion={imageVersion} onRetry={kind === "html" ? loadPage : loadFile} request={request} />
            </TabsContent>
          )}
          <TabsContent value="diff" className={panelClass}>
            <DiffPane loaded={changes} change={change} onRetry={loadChanges} />
          </TabsContent>
        </Tabs>
        {notesOpen && reviewNotes && <ReviewNotesPanel path={shownPath} onClose={() => setNotesOpen(false)} className="w-full sm:w-80 sm:shrink-0 sm:border-l" />}
      </div>
    </>
  );
}

// CopyFile copies the file's whole text, on a preview its source. A diff
// has a copy button per part instead.
export function CopyFile({file}: {file: FileContent}) {
  const {copied, copy} = useCopy();
  return (
    <Button
      type="button"
      size="sm"
      variant="outline"
      className="ml-auto h-9 shrink-0"
      title={file.truncated ? "Copy the first 1 MiB of the file" : "Copy the file's text"}
      aria-label={copied ? "Copied the file's text" : "Copy the file's text"}
      onClick={async () => {
        if (!(await copy(file.content))) {
          toast.error("Could not copy the file's text", {description: "Clipboard access may be blocked in this browser context."});
        } else if (file.truncated) {
          toast.info("Copied the first 1 MiB", {description: `The file has ${formatBytes(file.size)}.`});
        }
      }}
    >
      {copied ? <Check /> : <Copy />}
      <span className="max-sm:sr-only">{copied ? "Copied" : "Copy"}</span>
    </Button>
  );
}

function FilePane({
  loaded,
  path,
  line,
  kind,
  imageVersion,
  onRetry,
  request,
  onShowPreview,
}: {
  loaded: Loaded<FileContent> | null;
  path: string;
  line?: number;
  kind?: PreviewKind;
  imageVersion: number;
  onRetry: () => void;
  request: FileViewerRequest;
  onShowPreview?: () => void;
}) {
  if (!loaded || loaded.state === "loading") return <Loading>Loading the file…</Loading>;
  if (loaded.state === "error") return <FileLoadError error={loaded.error} subject="file" request={request} onRetry={onRetry} />;
  const file = loaded.data;
  if (file.binary && kind === "image") return <ImageView path={file.relative} size={file.size} version={imageVersion} />;
  if (file.binary && kind === "pdf" && onShowPreview) {
    return (
      <div className="flex flex-col items-center gap-3 px-6 py-16 text-center" role="status">
        <p className="flex items-center gap-2 text-sm font-medium">
          <FileText className="size-4 shrink-0 text-muted-foreground" />
          PDF file, {formatBytes(file.size)}
        </p>
        <Button type="button" size="sm" variant="outline" onClick={onShowPreview}>
          <Eye />
          Show its pages
        </Button>
      </div>
    );
  }
  if (file.binary) return <Notice icon={FileQuestion} title={`Binary file, ${formatBytes(file.size)}`} text="It isn't text, so it can't be shown here." />;
  if (!file.content) return <Notice icon={FileText} title={file.size === 0 ? "Empty file" : "No text to show"} />;
  return (
    <>
      {file.truncated && (
        <p className="sticky left-0 border-b border-status-warning/30 bg-status-warning/10 px-4 py-1.5 text-xs text-status-warning" role="note">
          Showing the first 1 MiB of {formatBytes(file.size)}.
        </p>
      )}
      <CodeView code={file.content} path={file.relative || path} line={line} />
    </>
  );
}

// A file with line numbers, highlighted for its type; line is scrolled to
// and marked. The numbers stay in view while long lines scroll sideways;
// each starts a note on its line (useLineNotes).
// Memoized: the chat re-renders the dialog while the agent streams.
const CodeView = memo(function CodeView({code, path, line}: {code: string; path: string; line?: number}) {
  const lines = useMemo(() => highlightCode(code, languageForPath(path)), [code, path]);
  const notes = useLineNotes(path, (n) => lines[n - 1]?.map((token) => token.text).join(""));
  const target = line !== undefined && line >= 1 && line <= lines.length ? line : undefined;
  const targetRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    targetRef.current?.scrollIntoView({block: "center"});
  }, [target, lines]);
  const gutterWidth = `calc(${String(lines.length).length}ch + 1.5rem)`;
  return (
    <div className="min-h-full min-w-max bg-term py-2 font-mono text-[12.5px] leading-5 text-term-foreground [tab-size:4]" {...lineNotesContainer}>
      {lines.map((tokens, index) => {
        const number = index + 1;
        const isTarget = number === target;
        const gutterClass = cn(
          "sticky left-0 shrink-0 select-none bg-term px-3 text-right tabular-nums text-term-dim",
          isTarget && "bg-[color-mix(in_oklab,var(--state-working)_20%,var(--term))] text-term-foreground shadow-[inset_3px_0_0_var(--state-working)]",
        );
        return (
          <Fragment key={number}>
            <div ref={isTarget ? targetRef : undefined} className={cn("flex", isTarget && "bg-state-working/20", notes?.picked(number) && "bg-state-working/15")}>
              {notes ? (
                <button {...notes.numberProps(number)} style={{width: gutterWidth}} className={cn(gutterClass, lineNumberClass(notes, number))}>
                  {number}
                </button>
              ) : (
                <span aria-hidden="true" style={{width: gutterWidth}} className={gutterClass}>
                  {number}
                </span>
              )}
              <span className="whitespace-pre pl-1 pr-6">{tokens.length > 0 ? tokens.map(renderToken) : " "}</span>
            </div>
            {notes?.after(number)}
          </Fragment>
        );
      })}
    </div>
  );
});

function renderToken(token: CodeToken, index: number): ReactNode {
  const content = token.classes.reduceRight<ReactNode>(
    (child, className) => <span className={className}>{child}</span>,
    token.text,
  );
  return <Fragment key={index}>{content}</Fragment>;
}

// The Preview tab: an HTML page in a sandboxed iframe, a Markdown document,
// a Mermaid diagram, an SVG image or a PDF's pages.
function PreviewPane({
  kind,
  path,
  file,
  page,
  imageVersion,
  onRetry,
  request,
}: {
  kind: PreviewKind;
  path: string;
  file: Loaded<FileContent> | null;
  page: Loaded<FilePreview> | null;
  imageVersion: number;
  onRetry: () => void;
  request: FileViewerRequest;
}) {
  // A preview the tab shows: a PDF, an HTML page, a Mermaid diagram.
  useEffect(() => {
    if (kind === "pdf" || kind === "html" || kind === "mermaid") track("preview.open", {variant: kind});
  }, [kind, path]);
  if (kind === "image") return <ImageView path={path} version={imageVersion} />;
  if (kind === "pdf") return <PDFPreview path={path} version={imageVersion} />;
  if (kind === "html") {
    if (!page || page.state === "loading") return <Loading>Loading the preview…</Loading>;
    if (page.state === "error") return <FileLoadError error={page.error} subject="preview" request={request} onRetry={onRetry} />;
    return <HTMLPreview page={page.data} />;
  }
  if (!file || file.state === "loading") return <Loading>Loading the file…</Loading>;
  if (file.state === "error") return <FileLoadError error={file.error} subject="file" request={request} onRetry={onRetry} />;
  if (file.data.binary) return <Notice icon={FileQuestion} title="Not a text file" text={`It can't be shown as ${kind === "mermaid" ? "a diagram" : "Markdown"}.`} />;
  if (kind === "mermaid") return <MermaidDiagram source={file.data.content} />;
  return <MarkdownPreview file={file.data} />;
}

// An HTML page with what it refers to inlined, in an iframe sandboxed
// without allow-same-origin: its scripts run without an origin, so they
// can't reach the chat, its cookie or the API with them; and under a
// policy that fetches nothing (withPreviewCSP). The page loads in a frame
// of its own (previewFrameURL), which writes what it is posted into
// itself: a srcdoc would inherit the chat's policy, which runs no inline
// script but the chat's own.
const HTMLPreview = memo(function HTMLPreview({page}: {page: FilePreview}) {
  const sent = useRef(false);
  // A new page loads a new frame: each takes one page.
  const key = useMemo(() => previewKey(page), [page]);
  const onLoad = useCallback(
    (event: SyntheticEvent<HTMLIFrameElement>) => {
      // The frame loads again once it wrote the page.
      if (sent.current) return;
      sent.current = true;
      event.currentTarget.contentWindow?.postMessage(previewMessage(page.html), "*");
    },
    [page],
  );
  useEffect(() => {
    sent.current = false;
  }, [key]);
  return (
    <>
      {page.missing.length > 0 && (
        <p
          className="shrink-0 border-b border-status-warning/30 bg-status-warning/10 px-4 py-1.5 text-xs text-status-warning"
          role="note"
          title={page.missing.map((item) => `${item.ref}: ${item.reason}`).join("\n")}
        >
          Not included: {page.missing.slice(0, 3).map((item) => `${item.ref} (${item.reason})`).join(", ")}
          {page.missing.length > 3 && `, and ${page.missing.length - 3} more`}
        </p>
      )}
      <iframe
        key={key}
        title={`Preview of ${page.relative}`}
        src={previewFrameURL()}
        onLoad={onLoad}
        sandbox="allow-scripts allow-forms allow-modals"
        referrerPolicy="no-referrer"
        className="min-h-0 w-full flex-1 border-0 bg-white"
      />
    </>
  );
});

// previewKey numbers each page an HTML preview shows.
const previewKeys = new WeakMap<FilePreview, number>();
let previews = 0;
function previewKey(page: FilePreview): number {
  let key = previewKeys.get(page);
  if (key === undefined) {
    key = ++previews;
    previewKeys.set(page, key);
  }
  return key;
}

// A Markdown file as a document. Relative images load from the working
// directory, and relative links open in the file viewer.
const MarkdownPreview = memo(function MarkdownPreview({file}: {file: FileContent}) {
  const {fileImageURL} = useChatActions();
  const viewer = useFileViewer();
  const imageURL = useCallback(
    (ref: string) => {
      const target = resolveRelativeRef(file.relative, ref);
      return target ? fileImageURL(target.path) : undefined;
    },
    [file.relative, fileImageURL],
  );
  const openLink = useCallback(
    (ref: string) => {
      // A heading anchor: headings have no ids here.
      if (ref.startsWith("#")) return true;
      if (!isRelativeRef(ref)) return false;
      const target = resolveRelativeRef(file.relative, ref);
      if (target) viewer?.open({path: target.path, line: target.line});
      return true;
    },
    [file.relative, viewer],
  );
  return (
    <div className="mx-auto max-w-[52rem] px-4 py-5 sm:px-8 sm:py-6">
      {file.truncated && (
        <p className="mb-4 rounded-md border border-status-warning/30 bg-status-warning/10 px-3 py-1.5 text-xs text-status-warning" role="note">
          Showing the first 1 MiB of {formatBytes(file.size)}.
        </p>
      )}
      <MarkdownDocument content={file.content} imageURL={imageURL} openLink={openLink} />
    </div>
  );
});

// An image file from the working directory, fitted to the panel.
function ImageView({path, size, version}: {path: string; size?: number; version: number}) {
  const {fileImageURL} = useChatActions();
  const [failed, setFailed] = useState<number | null>(null);
  if (failed === version) {
    return <Notice alert icon={ImageOff} title="Couldn't show the image" text="It may have been deleted, or it isn't an image the browser can show." />;
  }
  return (
    <div className="flex min-h-full flex-col items-center justify-center gap-2 bg-muted/30 p-4">
      {/* eslint-disable-next-line @next/next/no-img-element -- served by AgentAPI, not optimizable */}
      <img
        src={fileImageURL(path, version)}
        alt={path}
        onError={() => setFailed(version)}
        className="max-h-[calc(100dvh-12rem)] max-w-full rounded-sm bg-[repeating-conic-gradient(var(--muted)_0_25%,transparent_0_50%)] bg-[length:16px_16px] object-contain sm:max-h-[min(70dvh,52rem)]"
      />
      {size !== undefined && <p className="text-xs text-muted-foreground">{formatBytes(size)}</p>}
    </div>
  );
}

const STATUS_LABEL: Partial<Record<FileDiffStatus, {label: string; title: string}>> = {
  modified: {label: "Modified", title: "Changed since the last commit"},
  added: {label: "Added", title: "Added to git (staged) but not committed"},
  deleted: {label: "Deleted", title: "Deleted since the last commit"},
  untracked: {label: "Untracked", title: "Not in git yet; shown as added"},
};

function DiffPane({loaded, change, onRetry}: {loaded: Loaded<FileChanges> | null; change?: string; onRetry: () => void}) {
  const changes = loaded?.state === "ready" ? loaded.data : undefined;
  const status = changes ? STATUS_LABEL[changes.status] : undefined;
  let uncommitted: ReactNode;
  if (!loaded || loaded.state === "loading") {
    uncommitted = <Loading compact>Loading the changes…</Loading>;
  } else if (loaded.state === "error") {
    uncommitted = <LoadError error={loaded.error} subject="changes" onRetry={onRetry} compact />;
  } else if (loaded.data.status === "not_in_repo") {
    uncommitted = <Notice compact icon={GitCompare} title="Not in a git repository" text="There is no commit to compare the file with." />;
  } else if (loaded.data.status === "unchanged") {
    uncommitted = <Notice compact icon={GitCompare} title="No uncommitted changes" text="The file is as it was in the last commit." />;
  } else if (!loaded.data.diff) {
    uncommitted = <Notice compact icon={GitCompare} title="No changes to show" />;
  } else {
    uncommitted = (
      <>
        <DiffView diff={loaded.data.diff} label="Uncommitted changes" notesPath={loaded.data.relative} />
        {loaded.data.truncated && <p className="text-xs text-status-warning">The diff is cut at 1 MiB.</p>}
      </>
    );
  }
  return (
    <div className="space-y-6 px-3 py-3 sm:px-4">
      {change && (
        <section className="space-y-1.5" aria-label="This change">
          <SectionHeading title="This change" note="from the tool call" copy={change} />
          <DiffView diff={change} label="This change" />
        </section>
      )}
      <section className="space-y-1.5" aria-label="Uncommitted changes">
        <SectionHeading
          title="Uncommitted changes"
          badge={
            status && (
              <span className="rounded-[4px] border px-1.5 font-mono text-[11px] leading-[18px] text-muted-foreground" title={status.title}>
                {status.label}
              </span>
            )
          }
          copy={changes?.diff || undefined}
        />
        {uncommitted}
      </section>
    </div>
  );
}

function SectionHeading({title, note, badge, copy}: {title: string; note?: string; badge?: ReactNode; copy?: string}) {
  return (
    <div className="flex min-h-9 items-center gap-2">
      <h3 className="text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">{title}</h3>
      {note && <span className="text-xs text-muted-foreground">{note}</span>}
      {badge}
      {copy && (
        <span className="ml-auto">
          <CopyButton content={copy} label="diff" />
        </span>
      )}
    </div>
  );
}

