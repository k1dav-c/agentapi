"use client";

import {useEffect} from "react";
import {BellOff, KeyRound, MonitorX, RefreshCw, TriangleAlert} from "lucide-react";
import {Button} from "@/components/ui/button";
import {Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle} from "@/components/ui/dialog";
import {useAction} from "@/lib/use-action";
import {Note} from "./github-dialogs";

// SignOutEverywhereDialog asks before the hub ends every browser's session
// (POST /api/session/revoke-all), this one's too, with what that ends and
// what it leaves: the hub token stays as it is.
export function SignOutEverywhereDialog({open, onClose, onConfirm}: {open: boolean; onClose: () => void; onConfirm: () => Promise<void>}) {
  const {busy, error, run, reset} = useAction();
  useEffect(() => {
    if (open) reset();
  }, [open, reset]);
  const confirm = () =>
    run(async () => {
      await onConfirm();
      onClose();
    });
  return (
    <Dialog open={open} onOpenChange={(next) => !next && !busy && onClose()}>
      <DialogContent role="alertdialog" className="grid-cols-[minmax(0,1fr)] sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Sign out everywhere?</DialogTitle>
          <DialogDescription>Every browser signed in to the hub is signed out, this one too, such as one you lost or a copied cookie.</DialogDescription>
        </DialogHeader>
        <ul className="divide-y rounded-xl border bg-card">
          <Note icon={<MonitorX />}>Pages open elsewhere lose the hub at once, with the agents they show.</Note>
          <Note icon={<BellOff />}>Phones and browsers stop getting push until they sign in again.</Note>
          <Note icon={<KeyRound />}>The hub token stays the same: sign in again with it. Scripts that send it keep working.</Note>
        </ul>
        {error && (
          <p role="alert" className="flex items-start gap-1.5 text-sm text-destructive">
            <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" /> Couldn&apos;t sign out everywhere: {error}
          </p>
        )}
        <DialogFooter>
          <Button type="button" variant="outline" className="h-10" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="button" variant="destructive" className="h-10" onClick={() => void confirm()} disabled={busy}>
            {busy ? <RefreshCw className="animate-spin" /> : <MonitorX />} Sign out everywhere
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
