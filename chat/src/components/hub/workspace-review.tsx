"use client";

import {useCallback, useEffect, useState} from "react";
import {DiffView} from "@/components/diff-view";
import {Button} from "@/components/ui/button";
import {createChatAPI} from "@/lib/chat-api";
import {getErrorMessage} from "@/lib/error-utils";
import {useLoaded} from "@/lib/use-loaded";
import {CopyValue} from "./copy-value";
import {filePath, groupChanges} from "@/lib/git-changes";

export function WorkspaceReview({url}: {url: string}) {
  const [open, setOpen] = useState(false);
  return (
    <div className="mt-2 min-w-0 text-xs">
      <Button size="sm" variant="outline" aria-expanded={open} onClick={() => setOpen(!open)}>Review changes</Button>
      {open && <Changes key={url} url={url} />}
    </div>
  );
}

function Changes({url}: {url: string}) {
  const [read, load] = useLoaded(useCallback(() => createChatAPI(url).getGitChanges(), [url]));
  const data = read?.state === "ready" ? read.data : undefined;
  const [path, setPath] = useState("");
  useEffect(load, [load]);
  return (
    <div className="mt-2 grid min-w-0 gap-2 rounded-lg border bg-muted/30 p-3">
      <div className="flex items-center justify-between gap-2">
        <span>Uncommitted changes across this workspace, including work outside this task.</span>
        <Button size="sm" variant="ghost" disabled={read?.state === "loading"} onClick={() => {setPath(""); load();}}>Refresh</Button>
      </div>
      {read?.state === "error" ? <p role="alert">{getErrorMessage(read.error)}</p> : !data ? <p role="status">Reading changes…</p> : !data.repo ? <p>No Git repository here.</p> : (
        <>
          <div className="min-w-0">
            {data.root && <CopyValue label="repository path" value={data.root} />}
            {data.branch ? <CopyValue label="branch" value={data.branch} /> : data.head || "Unknown revision"}
          </div>
          {!data.files?.length && !data.truncated && <p>No uncommitted changes.</p>}
          {data.truncated && <p>Partial file list</p>}
          {groupChanges(data.files ?? []).map(({area, label, files}) => (
            <div key={area} className="min-w-0">
              <p className="font-medium">{label} · {files.length}</p>
              {files.map((file) => (
                <button key={file.path} type="button" className="block w-full rounded px-2 py-1 text-left font-mono break-all hover:bg-muted aria-pressed:bg-accent" aria-pressed={path === file.path}
                  onClick={() => setPath(file.path)}>{file.path}</button>
              ))}
            </div>
          ))}
          {path && <Patch key={path} url={url} path={data.root ? filePath(data.root, path) : path} />}
        </>
      )}
    </div>
  );
}

function Patch({url, path}: {url: string; path: string}) {
  const [read, load] = useLoaded(useCallback(() => createChatAPI(url).getFileDiff(path), [url, path]));
  useEffect(load, [load]);
  if (read?.state === "error") return <p role="alert">{getErrorMessage(read.error)}</p>;
  if (read?.state !== "ready") return <p role="status">Loading diff…</p>;
  const file = read.data;
  return (
    <div className="min-w-0">
      <code className="break-all">{file.relative} · {file.status}</code>
      {file.truncated && <p>Partial diff</p>}
      {file.diff ? <DiffView diff={file.diff} label={file.relative} className="mt-1 max-h-80" /> : <p>No text diff available.</p>}
    </div>
  );
}
