"use client";

import {useCallback, useEffect, useRef, useState} from "react";
import {LoaderCircle, Pencil, Plus, ShieldCheck, Trash2} from "lucide-react";
import {toast} from "sonner";
import {AgentMark} from "@/components/agent-mark";
import {CopyCommand} from "@/components/copy-command";
import {Button} from "@/components/ui/button";
import {knownAgentName} from "@/lib/agents";
import {getErrorMessage} from "@/lib/error-utils";
import {
  daysLeft,
  deleteLogin,
  expiryText,
  fetchLogins,
  machinesText,
  maxLoginName,
  maxLogins,
  remindDays,
  saveLogin,
  yearFrom,
  type HubLogin,
  type LoginAgent,
  type LoginChange,
} from "@/lib/hub-logins";
import {fetchMachines, type MachineStatus} from "@/lib/hub-machine-keys";
import {useLoaded} from "@/lib/use-loaded";
import {cn} from "@/lib/utils";
import {fieldClass} from "./styles";

// pendingReadEvery is how often the list is read while a machine hasn't
// taken its token yet.
const pendingReadEvery = 10_000;

const agents: LoginAgent[] = ["claude", "codex"];

// AccountsSettings is the Accounts section of the hub's settings: the login
// tokens the hub gives the machines picked for them. A token is write-only.
// editor tells the dialog whether the form or a question is open, and
// closes it.
export function AccountsSettings({
  root,
  editor,
  onSaved,
  headingRef,
}: {
  root: string;
  editor: React.RefObject<{open: boolean; cancel: () => void} | null>;
  onSaved?: () => void;
  headingRef?: React.Ref<HTMLHeadingElement>;
}) {
  const [logins, loadLogins] = useLoaded(useCallback(() => fetchLogins(root), [root]));
  const [machines, loadMachines] = useLoaded(useCallback(() => fetchMachines(root), [root]));
  const [editing, setEditing] = useState<{id?: string} | null>(null);
  const [deleting, setDeleting] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    loadLogins();
    loadMachines();
  }, [loadLogins, loadMachines]);
  useEffect(
    () => () => {
      editor.current = null;
    },
    [editor],
  );
  const close = () => {
    setEditing(null);
    setDeleting(null);
  };
  useEffect(() => {
    editor.current = {open: editing !== null || deleting !== null, cancel: close};
  });

  const list = logins?.data;
  // A machine takes a token at its next sync, within a minute: shown as
  // it does.
  const pending = list?.some((login) => login.machines.some((machine) => !machine.taken_at)) ?? false;
  useEffect(() => {
    if (!pending) return;
    const timer = setInterval(loadLogins, pendingReadEvery);
    return () => clearInterval(timer);
  }, [pending, loadLogins]);
  const run = async (action: () => Promise<unknown>, failed: string) => {
    setSaving(true);
    try {
      await action();
      close();
      onSaved?.();
    } catch (error) {
      toast.error(failed, {description: getErrorMessage(error)});
    } finally {
      setSaving(false);
      loadLogins();
    }
  };
  const form = (login?: HubLogin) => (
    <LoginForm
      login={login}
      others={(list ?? []).filter((each) => each.id !== login?.id)}
      machines={machines?.data?.machines}
      machinesError={machines?.state === "error" ? getErrorMessage(machines.error) : ""}
      saving={saving}
      onSave={(change) => void run(() => saveLogin(root, login?.id, change), "Couldn't save the login token")}
      onCancel={close}
    />
  );
  return (
    <section aria-labelledby="hub-settings-accounts" aria-busy={logins?.state === "loading"} className="space-y-4">
      <div className="flex flex-wrap items-start justify-end gap-x-3 gap-y-2 sm:flex-nowrap">
        <div className="min-w-0 flex-1 max-sm:basis-full">
          <h3 id="hub-settings-accounts" ref={headingRef} tabIndex={-1} className="text-base font-semibold outline-none">
            Accounts
          </h3>
          <p className="text-sm text-pretty text-muted-foreground">
            Login tokens for Claude Code and Codex. The machines you pick get one within a minute, and an agent that isn&apos;t logged in there starts on it. An agent with a login of its own keeps it.
          </p>
        </div>
        {list && list.length > 0 && (
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="h-9 shrink-0"
            disabled={saving || list.length >= maxLogins || (editing !== null && !editing.id)}
            onClick={() => {
              setDeleting(null);
              setEditing({});
            }}
          >
            <Plus /> Add
          </Button>
        )}
      </div>

      {!list && logins?.state === "error" && (
        <p role="alert" className="text-sm text-destructive">
          Couldn&apos;t read the login tokens: {getErrorMessage(logins.error)}
        </p>
      )}
      {!list && logins?.state !== "error" && <div aria-label="Loading the login tokens" className="h-[68px] animate-pulse rounded-2xl border bg-muted/40" />}

      {list?.length === 0 && !editing && (
        <div className="rounded-2xl border border-dashed px-6 py-8 text-center">
          <p className="text-sm font-medium">No login tokens yet</p>
          <p className="mx-auto mt-1 max-w-sm text-sm text-pretty text-muted-foreground">Make a token once on your own computer, and log agents in on other machines without a terminal there.</p>
          <Button type="button" size="sm" className="mt-5 h-9" onClick={() => setEditing({})}>
            <Plus /> Add a login token
          </Button>
        </div>
      )}

      {list && list.length > 0 && (
        <ul aria-label="Login tokens" className="space-y-2">
          {list.map((login) =>
            editing?.id === login.id ? (
              <li key={login.id} className="rounded-2xl border bg-card p-4 shadow-xs">
                {form(login)}
              </li>
            ) : deleting === login.id ? (
              <li key={login.id} role="group" aria-label={`Delete ${login.name}`} className="flex flex-wrap items-center justify-end gap-2 rounded-2xl border border-destructive/30 bg-destructive/5 p-3">
                <p className="min-w-0 flex-1 basis-60 text-sm">
                  Stop giving out <span className="font-medium">{login.name}</span>? Agents running on it keep it until they restart. The token itself still works: revoke it at{" "}
                  {login.agent === "claude" ? "Anthropic" : "OpenAI"} if it leaked.
                </p>
                <Button type="button" variant="ghost" size="sm" onClick={() => setDeleting(null)}>
                  Cancel
                </Button>
                <Button autoFocus type="button" variant="destructive" size="sm" disabled={saving} onClick={() => void run(() => deleteLogin(root, login.id), "Couldn't delete the login token")}>
                  Delete
                </Button>
              </li>
            ) : (
              <LoginRow
                key={login.id}
                login={login}
                onEdit={() => {
                  setDeleting(null);
                  setEditing({id: login.id});
                }}
                onDelete={() => {
                  setEditing(null);
                  setDeleting(login.id);
                }}
              />
            ),
          )}
        </ul>
      )}

      {editing && !editing.id && <div className="rounded-2xl border bg-card p-4 shadow-xs">{form()}</div>}

      <p className="flex gap-2 text-xs leading-5 text-pretty text-muted-foreground">
        <ShieldCheck className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
        <span>A token travels sealed with the machine&apos;s own key. The agent that runs on it can read it, so pick only machines whose agents you trust with the account.</span>
      </p>
    </section>
  );
}

// LoginRow is a login token in the list: its agent, when it expires and
// the machines that get it.
function LoginRow({login, onEdit, onDelete}: {login: HubLogin; onEdit: () => void; onDelete: () => void}) {
  // The settings aren't open for days: the time they opened is enough.
  const [now] = useState(() => Date.now());
  const left = daysLeft(login.expires_on, now);
  return (
    <li data-login={login.id} className="flex items-center gap-3 rounded-2xl border bg-card py-3 pr-2 pl-3">
      <AgentMark agentType={login.agent} className="size-5 shrink-0" />
      <div className="min-w-0 flex-1 space-y-0.5">
        <p className="text-sm font-medium [overflow-wrap:anywhere]">{login.name}</p>
        <p className="text-xs text-muted-foreground">
          {knownAgentName(login.agent)} ·{" "}
          <span className={cn(left !== undefined && left <= remindDays && (left < 0 ? "text-destructive" : "text-amber-700 dark:text-amber-400"))}>{expiryText(login.expires_on, now)}</span> ·{" "}
          {machinesText(login)}
        </p>
        {login.machines.length > 0 && <p className="text-xs text-muted-foreground [overflow-wrap:anywhere]">{login.machines.map((machine) => machine.name).join(", ")}</p>}
      </div>
      <Button type="button" variant="ghost" size="icon" aria-label={`Edit ${login.name}`} onClick={onEdit}>
        <Pencil />
      </Button>
      <Button type="button" variant="ghost" size="icon" aria-label={`Delete ${login.name}`} onClick={onDelete}>
        <Trash2 />
      </Button>
    </li>
  );
}

// LoginForm edits a login token, or a new one: no machine is picked until
// the user picks it. The token is write-only: empty keeps the one the hub
// has. Only a machine with a key of its own that has no other token of the
// agent can be picked.
function LoginForm({
  login,
  others,
  machines,
  machinesError,
  saving,
  onSave,
  onCancel,
}: {
  login?: HubLogin;
  others: HubLogin[];
  machines: MachineStatus[] | undefined;
  machinesError: string;
  saving: boolean;
  onSave: (change: LoginChange) => void;
  onCancel: () => void;
}) {
  const [agent, setAgent] = useState<LoginAgent>(login?.agent ?? "claude");
  const [name, setName] = useState(login?.name ?? "");
  const [token, setToken] = useState("");
  const [year] = useState(() => yearFrom(Date.now()));
  // Claude Code's tokens work for a year; Codex's as long as was chosen.
  const [expires, setExpires] = useState(login ? (login.expires_on ?? "") : year);
  const [picked, setPicked] = useState<ReadonlySet<string>>(() => new Set(login?.machines.map((machine) => machine.name)));
  const nameField = useRef<HTMLInputElement>(null);
  useEffect(() => nameField.current?.focus({preventScroll: true}), []);

  const choose = (next: LoginAgent) => {
    if (next === agent) return;
    setAgent(next);
    // The day and the machines were for the other agent's.
    if (expires === year || expires === "") setExpires(next === "claude" ? year : "");
    setPicked(new Set());
  };
  const taken = new Map(others.filter((each) => each.agent === agent).flatMap((each) => each.machines.map((machine) => [machine.name, each.name] as const)));
  const known = (machines ?? []).filter((machine) => machine.state !== "revoked");
  const why = (machine: MachineStatus) =>
    machine.state !== "own_key" ? "signs with the shared secret: join it again with a join code" : taken.has(machine.name) ? `gets ${taken.get(machine.name)}` : undefined;
  const free = known.filter((machine) => !why(machine));
  const all = free.length > 0 && free.every((machine) => picked.has(machine.name));
  const ready = name.trim() !== "" && (!!login || token.trim() !== "") && !saving;
  return (
    <form
      className="space-y-4"
      autoComplete="off"
      onSubmit={(event) => {
        event.preventDefault();
        if (!ready) return;
        onSave({agent, name: name.trim(), machines: [...picked], ...(expires && {expires_on: expires}), ...(token.trim() && {token})});
      }}
    >
      {!login && (
        <div role="radiogroup" aria-label="Agent" className="flex gap-2">
          {agents.map((each) => (
            <button
              key={each}
              type="button"
              role="radio"
              aria-checked={agent === each}
              onClick={() => choose(each)}
              className="flex h-10 flex-1 items-center justify-center gap-2 rounded-lg border text-sm font-medium outline-none hover:bg-muted/50 focus-visible:ring-[3px] focus-visible:ring-ring/40 aria-checked:border-foreground aria-checked:bg-muted/50"
            >
              <AgentMark agentType={each} className="size-4" /> {knownAgentName(each)}
            </button>
          ))}
        </div>
      )}
      {agent === "claude" ? (
        <div className="space-y-1.5 text-sm">
          <p>On your own computer, make a token that works for a year, with a Pro, Max, Team or Enterprise plan:</p>
          <CopyCommand text="claude setup-token" />
          <p className="text-xs text-muted-foreground">On it, Claude Code has no claude.ai connectors or Remote Control, and Tendyard may not see the account&apos;s usage limits.</p>
        </div>
      ) : (
        <CodexGuide />
      )}
      <div className="grid gap-3 sm:grid-cols-2">
        <label className="block space-y-1.5 text-sm font-medium">
          <span className="block">Name</span>
          <input ref={nameField} className={fieldClass} value={name} maxLength={maxLoginName} placeholder="Team account" onChange={(event) => setName(event.target.value)} />
        </label>
        <label className="block space-y-1.5 text-sm font-medium">
          <span className="block">Last day it works</span>
          <input type="date" className={fieldClass} value={expires} onChange={(event) => setExpires(event.target.value)} />
        </label>
      </div>
      <label className="block space-y-1.5 text-sm font-medium">
        <span className="block">Token</span>
        <input
          type="password"
          autoComplete="new-password"
          spellCheck={false}
          className={cn(fieldClass, "font-mono")}
          value={token}
          placeholder={login ? "Unchanged" : agent === "claude" ? "sk-ant-oat01-…" : "at-…"}
          onChange={(event) => {
            setToken(event.target.value);
          }}
        />
        <span className="block text-xs font-normal text-muted-foreground">
          {login ? "A new token goes to agents as they start again." : "It can't be read back here."} {!expires && "Without a last day the hub can't remind you."}
        </span>
      </label>
      <fieldset className="space-y-1.5">
        <legend className="flex w-full items-center justify-between gap-2 text-sm font-medium">
          Machines
          {free.length > 1 && (
            <button type="button" className="text-xs font-medium underline-offset-2 hover:underline" onClick={() => setPicked(all ? new Set() : new Set(free.map((machine) => machine.name)))}>
              {all ? "Pick none" : `Pick all ${free.length}`}
            </button>
          )}
        </legend>
        {machinesError && <p className="text-sm text-destructive">Couldn&apos;t read the machines: {machinesError}</p>}
        {machines && known.length === 0 && <p className="text-sm text-muted-foreground">No machine joined the hub yet.</p>}
        {known.length > 0 && (
          <ul className="max-h-56 divide-y overflow-y-auto rounded-lg border">
            {known.map((machine) => {
              const reason = why(machine);
              return (
                <li key={machine.name}>
                  <label className={cn("flex min-h-10 items-center gap-2.5 px-3 py-1.5 text-sm", reason ? "text-muted-foreground" : "cursor-pointer hover:bg-muted/40")}>
                    <input
                      type="checkbox"
                      className="size-4 shrink-0 accent-foreground"
                      disabled={!!reason && !picked.has(machine.name)}
                      checked={picked.has(machine.name)}
                      onChange={(event) => {
                        const next = new Set(picked);
                        if (event.target.checked) next.add(machine.name);
                        else next.delete(machine.name);
                        setPicked(next);
                      }}
                    />
                    <span className="min-w-0 flex-1 [overflow-wrap:anywhere]">
                      {machine.name}
                      {reason && <span className="block text-xs">{reason}</span>}
                    </span>
                  </label>
                </li>
              );
            })}
          </ul>
        )}
      </fieldset>
      <div className="flex justify-end gap-2">
        <Button type="button" variant="ghost" size="sm" className="h-9" onClick={onCancel}>
          Cancel
        </Button>
        <Button type="submit" size="sm" className="h-9" disabled={!ready}>
          {saving && <LoaderCircle className="animate-spin" />}
          {login ? "Save" : picked.size === 0 ? "Add, for no machine yet" : `Add, for ${picked.size === 1 ? "1 machine" : `${picked.size} machines`}`}
        </Button>
      </div>
    </form>
  );
}

// CodexGuide is how to make a Codex access token, in ChatGPT's own words
// for its buttons (learn.chatgpt.com/docs/enterprise/access-tokens).
function CodexGuide() {
  return (
    <div className="space-y-2 text-sm">
      <p>In ChatGPT, make an access token for your Business or Enterprise workspace:</p>
      <ol className="list-decimal space-y-1 pl-5 marker:text-muted-foreground">
        <li>
          Open <ChatGPTLink href="https://chatgpt.com/admin/access-tokens">Access tokens</ChatGPTLink>, in the workspace whose account the agents should use, and select <strong className="font-medium">Create</strong>.
        </li>
        <li>
          Name it. If it asks for scopes, pick only <strong className="font-medium">Codex</strong>.
        </li>
        <li>Choose how long it works, and enter its last day below.</li>
        <li>
          Select <strong className="font-medium">Create</strong>, copy the token at once (ChatGPT shows it only then) and paste it below.
        </li>
      </ol>
      <details className="text-xs text-muted-foreground">
        <summary className="cursor-pointer rounded outline-none focus-visible:ring-[3px] focus-visible:ring-ring/40">The page doesn&apos;t open, or has no Create?</summary>
        <p className="mt-1.5">
          A workspace owner has to allow it first, in <ChatGPTLink href="https://chatgpt.com/admin/permissions">Permissions &amp; roles</ChatGPTLink>: turn on “Allow users to create personal access tokens” (or “Allow members to use
          Codex access tokens”), and “Allow members to use Codex locally” (or “…Codex and Work Locally”). Other plans have no access tokens: log in on each machine instead.
        </p>
      </details>
    </div>
  );
}

function ChatGPTLink({href, children}: {href: string; children: string}) {
  return (
    <a href={href} target="_blank" rel="noopener noreferrer" className="font-medium text-foreground underline underline-offset-2">
      {children}
    </a>
  );
}
