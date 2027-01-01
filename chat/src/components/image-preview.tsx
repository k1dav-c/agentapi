"use client";

import { useEffect, useState } from "react";
import { ImageOff } from "lucide-react";
import { Dialog, DialogContent, DialogDescription, DialogTitle, DialogTrigger } from "./ui/dialog";
import {useChatSelector} from "./chat-provider";
import {ZoomImage} from "./zoom-image";
import { attachedPaths, uploadedImageURL } from "@/lib/uploads";

// A thumbnail of an uploaded image that opens it in a window, to zoom. Uploads live in
// the server's temp directory, so an old one can be gone (for example after
// the workspace restarted); then it says so instead of a broken image.
export function ImageThumb({ src, name, className = "size-20" }: { src: string; name: string; className?: string }) {
  const [failed, setFailed] = useState(false);
  if (failed) {
    return (
      <span
        className={`grid shrink-0 place-items-center rounded-lg border bg-muted/40 p-1 text-center text-[10px] leading-tight text-muted-foreground ${className}`}
        title={`${name} is no longer available`}
      >
        <ImageOff className="size-4" />
        <span className="sr-only">{name} is no longer available</span>
      </span>
    );
  }
  return (
    <Dialog>
      <DialogTrigger asChild>
        <button
          type="button"
          className={`shrink-0 overflow-hidden rounded-lg border bg-muted/40 outline-none transition hover:opacity-90 focus-visible:ring-2 focus-visible:ring-ring ${className}`}
          aria-label={`Open ${name}`}
          title={name}
        >
          {/* eslint-disable-next-line @next/next/no-img-element -- served by AgentAPI, not optimizable */}
          <img src={src} alt={name} className="size-full object-cover" loading="lazy" onError={() => setFailed(true)} />
        </button>
      </DialogTrigger>
      {/* Centered with inset-x-0 and mx-auto, as the diagram preview is. Its
          size is the window's, whatever the image's: zooming has room. */}
      <DialogContent className="inset-x-0 mx-auto flex h-[90dvh] w-[min(72rem,calc(100vw-1rem))] max-w-none translate-x-0 flex-col gap-0 overflow-hidden p-0 data-[state=closed]:slide-out-to-left-0 data-[state=open]:slide-in-from-left-0 sm:max-w-none">
        <DialogTitle className="shrink-0 truncate border-b py-3.5 pr-12 pl-4 text-sm font-medium">{name}</DialogTitle>
        <DialogDescription className="sr-only">Image preview</DialogDescription>
        <ZoomImage src={src} alt={name} />
      </DialogContent>
    </Dialog>
  );
}

// The preview URL for a file that is still in the browser (being uploaded
// or just pasted), released when it is no longer shown.
export function useObjectURL(file: File | undefined): string | undefined {
  const [url, setURL] = useState<string>();
  useEffect(() => {
    if (!file) return;
    const created = URL.createObjectURL(file);
    setURL(created);
    return () => {
      URL.revokeObjectURL(created);
      setURL(undefined);
    };
  }, [file]);
  return url;
}

// Thumbnails of the uploaded images a message refers to (@"<path>").
export function MessageImages({ content }: { content: string }) {
  const storageScope = useChatSelector((chat) => chat.storageScope);
  const images = attachedPaths(content)
    .map((path) => ({ path, src: uploadedImageURL(storageScope, path) }))
    .filter((image): image is { path: string; src: string } => image.src !== undefined);
  if (images.length === 0) return null;
  return (
    <div className="mt-2.5 flex flex-wrap gap-2" aria-label="Attached images">
      {images.map((image) => (
        <ImageThumb key={image.path} src={image.src} name={image.path.split("/").pop() ?? image.path} className="size-24" />
      ))}
    </div>
  );
}
