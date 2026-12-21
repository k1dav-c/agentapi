"use client";

import {useRef, useState, type RefObject} from "react";
import {flushSync} from "react-dom";
import {ClipboardPaste} from "lucide-react";
import type {Terminal} from "@xterm/xterm";
import {Button} from "./ui/button";
import {Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle} from "./ui/dialog";
import {track} from "@/lib/insights";
import {useDialogFunnel} from "@/lib/insights-dialog";
import {canReadClipboard, pasteInput, pasteStats, readClipboardText} from "@/lib/terminal-paste";

// focusTerminal gives the terminal the focus without scrolling it sideways
// to the cursor.
export function focusTerminal(term: Terminal | null) {
  if (!term) return;
  if (term.textarea) term.textarea.focus({preventScroll: true});
  else term.focus();
}

// PasteKey is the key bar's Paste: it pastes the clipboard as the
// terminal's own paste does (bracketed when the program asks), or, where
// the page can't read the clipboard (plain http, a frame without
// clipboard-read, refused), opens PasteDialog to paste into.
export function PasteKey(props: PasteProps) {
  const {press, asking, setAsking, send, refocus} = usePaste(props);
  return (
    <>
      <button
        type="button"
        onMouseDown={(event) => event.preventDefault()}
        onClick={press}
        aria-label="Paste"
        title="Paste the clipboard"
        className="flex h-8 shrink-0 items-center gap-1.5 rounded-md border bg-card px-2 text-xs font-medium outline-none transition hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring sm:px-2.5"
      >
        <ClipboardPaste className="size-4" />
        <span className="hidden sm:inline">Paste</span>
      </button>
      <PasteDialog
        open={asking}
        onOpenChange={setAsking}
        onSend={send}
        onCloseAutoFocus={(event) => {
          // Not back to the Paste key: to the terminal, as typing was.
          event.preventDefault();
          refocus();
        }}
      />
    </>
  );
}

export interface PasteProps {
  termRef: RefObject<Terminal | null>;
  touch: boolean;
  keyboardOpen: boolean;
  onKeys: (data: string) => void;
  onModifier: (modifier: null) => void;
}

// usePaste is what Paste does: press reads the clipboard into the terminal
// or asks for the text (asking), and send pastes what was asked for, with
// Enter if enter.
export function usePaste({termRef, touch, keyboardOpen, onKeys, onModifier}: PasteProps) {
  const [asking, setAsking] = useState(false);
  const funnel = useDialogFunnel("terminal_paste", asking);
  // Whether the on-screen keyboard was up at the tap: the dialog takes the
  // focus, and the keyboard comes back after it only if it was.
  const keyboardWas = useRef(false);
  const refocus = () => {
    if (!touch || keyboardWas.current) focusTerminal(termRef.current);
  };
  const ask = () => flushSync(() => setAsking(true));
  const press = () => {
    keyboardWas.current = keyboardOpen;
    onModifier(null);
    const clipboard = typeof navigator === "undefined" ? undefined : navigator.clipboard;
    // Open the dialog from the tap itself where there is nothing to read,
    // so a phone focuses its field.
    if (!canReadClipboard(clipboard)) {
      ask();
      return;
    }
    void readClipboardText(clipboard).then((text) => {
      if (text === null) {
        ask();
        return;
      }
      termRef.current?.paste(text);
      track("terminal.paste", {variant: "key"});
      refocus();
    });
  };
  const send = (text: string, enter: boolean) => {
    const input = pasteInput(text, enter);
    termRef.current?.paste(input.text);
    if (input.enter) onKeys(input.enter);
    track("terminal.paste", {variant: "dialog"});
    funnel.done();
    // Close first, so the dialog lets go of the focus, then focus the
    // terminal from the tap: a phone opens its keyboard only then.
    flushSync(() => setAsking(false));
    refocus();
  };
  return {press, asking, setAsking, send, refocus};
}

// PasteDialog asks for text to paste into the terminal, in a field the
// system's own Paste (a long press on a phone) works in. Send pastes it;
// Send and press Enter runs it too.
export function PasteDialog({
  open,
  onOpenChange,
  onSend,
  onCloseAutoFocus,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSend: (text: string, enter: boolean) => void;
  onCloseAutoFocus?: (event: Event) => void;
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      {/* On a phone it sits at the top of what is visible, above the
          keyboard (ViewportGuard's frame), and scrolls inside. */}
      <DialogContent
        onCloseAutoFocus={onCloseAutoFocus}
        className="top-[calc(var(--viewport-top,0px)+0.75rem)] max-h-[calc(var(--viewport-height,100dvh)-1.5rem)] w-[calc(100%-1.5rem)] translate-y-0 grid-cols-[minmax(0,1fr)] gap-3 overflow-y-auto rounded-lg p-4 sm:top-[50%] sm:max-h-[90dvh] sm:translate-y-[-50%] sm:p-6"
      >
        {open && <PasteForm onSend={onSend} onCancel={() => onOpenChange(false)} />}
      </DialogContent>
    </Dialog>
  );
}

// PasteForm is the dialog's body, empty each time it opens.
export function PasteForm({onSend, onCancel}: {onSend: (text: string, enter: boolean) => void; onCancel: () => void}) {
  const [text, setText] = useState("");
  const {lines, chars} = pasteStats(text);
  return (
    <>
      <DialogHeader className="pr-6 text-left">
        <DialogTitle>Paste into the terminal</DialogTitle>
        <DialogDescription>This page can&apos;t read the clipboard. Paste here, then send it to the terminal.</DialogDescription>
      </DialogHeader>
      <textarea
        value={text}
        onChange={(event) => setText(event.target.value)}
        // The dialog's first field: Radix focuses it as it opens.
        placeholder="Paste here"
        aria-label="Text to paste"
        rows={5}
        autoCapitalize="off"
        autoCorrect="off"
        spellCheck={false}
        className="min-h-28 w-full resize-y rounded-lg border bg-card px-3 py-2 font-mono text-[13px] shadow-xs outline-none placeholder:text-muted-foreground/70 focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/40"
      />
      <p className="text-xs text-muted-foreground tabular-nums" data-paste-stats>
        {lines === 1 ? "1 line" : `${lines} lines`} · {chars === 1 ? "1 character" : `${chars} characters`}
        {lines > 1 && <span className="block pt-0.5">Each line may run as a command.</span>}
      </p>
      <DialogFooter className="gap-2 sm:gap-0">
        <Button type="button" variant="ghost" onClick={onCancel}>
          Cancel
        </Button>
        <Button type="button" variant="outline" disabled={!text} onClick={() => onSend(text, false)}>
          Send
        </Button>
        <Button type="button" disabled={!text} onClick={() => onSend(text, true)}>
          Send and press Enter
        </Button>
      </DialogFooter>
    </>
  );
}
