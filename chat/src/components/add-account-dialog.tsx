"use client";

import {useId, useState, type FormEvent} from "react";
import {CircleCheck, Info, LoaderCircle} from "lucide-react";
import {Button} from "./ui/button";
import {Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle} from "./ui/dialog";
import {CopyCommand} from "./copy-command";
import type {CreatedAccount} from "@/lib/chat-api";
import {getErrorMessage} from "@/lib/error-utils";
import {ApiError} from "@/lib/http";
import {accountNameError} from "@/lib/session-settings";
import {useDialogFunnel, type DialogFunnel} from "@/lib/insights-dialog";

export interface AddAccountProps {
  // The agent's name: Claude Code, Codex.
  agentName: string;
  // The accounts there are, default among them.
  existing: readonly string[];
  // The agent works on a turn: it can't switch accounts until it ends.
  busy: boolean;
  // POST /accounts.
  onCreate: (name: string) => Promise<CreatedAccount>;
  // PUT /settings {account}: the agent starts again on the account, and
  // waits for its login. It throws the server's refusal.
  onSwitch: (name: string) => Promise<void>;
  onClose: () => void;
  // The dialog's funnel for the insights: done once the account is made.
  funnel?: DialogFunnel;
}

// AddAccountDialog creates a subscription account for the agent from the
// model menu (POST /accounts), then offers to switch to it, after which
// the login card signs it in.
export function AddAccountDialog({open, onOpenChange, ...props}: Omit<AddAccountProps, "onClose" | "funnel"> & {open: boolean; onOpenChange: (open: boolean) => void}) {
  const funnel = useDialogFunnel("add_account", open);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90dvh] grid-cols-[minmax(0,1fr)] overflow-y-auto sm:max-w-md" data-add-account>
        {/* Empty each time it opens. */}
        {open && <AddAccountForm {...props} funnel={funnel} onClose={() => onOpenChange(false)} />}
      </DialogContent>
    </Dialog>
  );
}

// The line that says a switch waits for the turn to end.
const afterTurn = (name: string) => `The agent is working on a turn. Switch to ${name} from the Account section of this menu once it ends.`;

// AddAccountForm is the dialog's body: the name, then the account made.
export function AddAccountForm({agentName, existing, busy, onCreate, onSwitch, onClose, funnel}: AddAccountProps) {
  const [name, setName] = useState("");
  const [created, setCreated] = useState<CreatedAccount | null>(null);
  const [sending, setSending] = useState(false);
  const [error, setError] = useState("");
  // The switch was refused for a turn that started meanwhile.
  const [refused, setRefused] = useState(false);
  const fieldId = useId();
  const nameError = accountNameError(name, existing);

  const create = async (event: FormEvent) => {
    event.preventDefault();
    if (!name || nameError || sending) return;
    setSending(true);
    setError("");
    try {
      setCreated(await onCreate(name));
      funnel?.done();
    } catch (failure) {
      funnel?.failed(failure);
      setError(getErrorMessage(failure));
    } finally {
      setSending(false);
    }
  };

  const switchTo = async (account: string) => {
    setSending(true);
    setError("");
    try {
      await onSwitch(account);
      onClose();
    } catch (failure) {
      if (failure instanceof ApiError && failure.status === 409) setRefused(true);
      else setError(getErrorMessage(failure));
    } finally {
      setSending(false);
    }
  };

  if (created) {
    const account = created.account.name;
    const waits = busy || refused;
    return (
      <>
        <DialogHeader className="pr-6 text-left">
          <DialogTitle>Account {account} created</DialogTitle>
          <DialogDescription>
            It isn&apos;t signed in yet. Switching restarts {agentName} on it with this session, and the login card
            then runs its login in the terminal.
          </DialogDescription>
        </DialogHeader>
        <p className="flex items-start gap-2 rounded-lg border bg-muted/40 px-3 py-2 text-sm" role="status" data-account-created>
          <CircleCheck className="mt-0.5 size-4 shrink-0 text-state-ready" aria-hidden="true" />
          <span>
            Shares the session logs, history and settings; keeps its own login.
          </span>
        </p>
        <div>
          <p className="text-xs text-muted-foreground">Or sign it in yourself in a terminal on this machine:</p>
          <CopyCommand text={created.login_command} wrap />
        </div>
        {waits && (
          <p className="flex items-start gap-1.5 rounded-md bg-muted/60 px-2 py-1.5 text-xs text-muted-foreground" role="status" data-switch-waits>
            <Info className="mt-px size-3.5 shrink-0" aria-hidden="true" />
            {afterTurn(account)}
          </p>
        )}
        {error && <p className="text-xs text-destructive" role="alert">{error}</p>}
        <DialogFooter className="gap-2 sm:gap-0">
          <Button type="button" variant={waits ? "default" : "ghost"} onClick={onClose} className="min-h-10">
            {waits ? "Done" : "Later"}
          </Button>
          {!waits && (
            <Button type="button" onClick={() => void switchTo(account)} disabled={sending} className="min-h-10" autoFocus>
              {sending && <LoaderCircle className="animate-spin" />}
              Switch and sign in
            </Button>
          )}
        </DialogFooter>
      </>
    );
  }

  return (
    <form onSubmit={(event) => void create(event)} className="grid gap-4" noValidate>
      <DialogHeader className="pr-6 text-left">
        <DialogTitle>Add a {agentName} account</DialogTitle>
        <DialogDescription>
          Another subscription to run {agentName} on. The account keeps its own login, and shares the session logs,
          history and settings with the others, so a session continues on any of them.
        </DialogDescription>
      </DialogHeader>
      <div className="grid gap-1.5">
        <label htmlFor={fieldId} className="text-sm font-medium">Name</label>
        <input
          id={fieldId}
          value={name}
          onChange={(event) => setName(event.target.value)}
          // The dialog's first field: Radix focuses it as it opens.
          placeholder="work"
          maxLength={80}
          autoCapitalize="off"
          autoCorrect="off"
          autoComplete="off"
          spellCheck={false}
          enterKeyHint="done"
          aria-invalid={nameError ? true : undefined}
          aria-describedby={`${fieldId}-hint`}
          className="h-10 w-full rounded-lg border bg-card px-3 font-mono text-base shadow-xs outline-none placeholder:text-muted-foreground/70 focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/40 aria-invalid:border-destructive sm:text-sm"
        />
        <span id={`${fieldId}-hint`} className={nameError ? "text-xs text-destructive" : "text-xs text-muted-foreground"} data-name-hint>
          {nameError || "Letters, digits, '.', '_' and '-'; it names the account's directory."}
        </span>
      </div>
      {error && <p className="text-xs text-destructive" role="alert">{error}</p>}
      <DialogFooter className="gap-2 sm:gap-0">
        <Button type="button" variant="ghost" onClick={onClose} className="min-h-10">
          Cancel
        </Button>
        <Button type="submit" disabled={!name || !!nameError || sending} className="min-h-10">
          {sending && <LoaderCircle className="animate-spin" />}
          Create account
        </Button>
      </DialogFooter>
    </form>
  );
}
