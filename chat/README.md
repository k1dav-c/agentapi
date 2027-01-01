# Tendyard chat interface

Develop the Tendyard chat by running its development server against a Tendyard server. The chat
groups work by task and shows tool activity, attachments and a terminal through the
[HTTP API](../docs/api.md).

<a id="development-setup"></a>

## Run the backend and development UI as separate servers

1. Start the Tendyard backend on `localhost:3284`. From the repository root, run:

   ```bash
   go run main.go server -- claude
   ```

2. In the `chat/` directory, install dependencies:

   ```bash
   bun install
   ```

3. Start the development server:

   ```bash
   bun run dev
   ```

4. Open <http://localhost:3000/chat/?url=http://localhost:3284> in your browser.

<a id="developing-the-hubs-page"></a>

### Develop the hub's page against a running hub

The hub's page (`src/app/hub/`, `src/components/hub-view.tsx`) talks to `agentapi hub serve` on the
same origin, so build the chat into the binary (`make embed` from the repository root), run a hub
and join a demo instance to it:

```bash
go run main.go hub serve --token dev --state /tmp/hub-dev.json &
# A join code, as the hub's + button makes one.
code=$(curl -s -X POST -H 'Authorization: Bearer dev' -d '{}' http://localhost:3290/api/machines/join-codes | jq -r .code)
# A config file of its own: hub join would otherwise change ~/.agentapi/config.yaml.
go run main.go hub join http://localhost:3290/hooks --code "$code" --public-url 'http://localhost:{port}' --config /tmp/hub-dev.yaml
go run main.go server --config /tmp/hub-dev.yaml -- native-demo
```

Then open <http://localhost:3290/> and sign in with `dev`.

<a id="developing-without-an-agent"></a>

### Use native-demo to develop without a real agent

`native-demo` simulates an agent for developing request cards, steering, interrupts, and queue
controls without installing or paying for a real agent. Select it with this exact program name:

```bash
go run main.go server -- native-demo
```

Each turn streams thinking, a simulated tool call, and a reply. Include these keywords in a message
to try specific interactions:

- `approve`: a command that needs approval (allow, always allow, or deny with
  feedback)
- `ask`: a question request with a single-choice, a multiple-choice and a
  free-text question; add `secret` for a hidden answer
- `plan`: a Markdown plan to approve or send back with feedback
- `long`: a turn that keeps working for about half a minute, to try steering,
  Stop, Interrupt & send and reordering the queue
- `login`: the agent loses its login, so the login card docks above the
  composer. Check again restarts the demo, but its first start still finds no
  login: the card stays and now says Tendyard checks by itself. The next start
  (about 5 seconds later, or Check again) works
- `limit`: the account reaches its 5-hour limit after the message's requests,
  so the usage limit card docks above the composer and queued tasks wait
- `gateway`: the API's gateway answers 502 after the message's requests, so
  the retry card docks above the composer and counts down to the retry; the
  retry (Continue from where you left off.) works
- `cold`: the turn leaves a large context whose prompt cache already expired,
  for the note that suggests compacting
- `delegate`: the agent hands a task to a subagent with an Agent tool call
- `drift`: the agent sends a notification of an unknown type and a field of
  another type, as a changed CLI would: the Session tab's drift note and the
  hub's Protocol drift card show them (CLI version `0.0.0-demo`)
- `crash`: the agent's process exits mid-turn. Tendyard shows the error and
  starts it again on its session 2 seconds later
- `crashloop`: the same, and the session can't be resumed: each start fails,
  so after the attempts at 2, 10 and 30 seconds Tendyard gives up and shows the
  agent failed. Restart starts a new session that works

To try earlier sessions, costs and Lineage, run the demo as Claude Code with
`--type claude -- native-demo`, or use the Codex or Pi type. Tendyard reads that agent's log
directories and shows the sessions, subagents and model calls it finds. The demo writes no session
log, so its own tasks have no cost.

Its settings can change from the composer's menus or slash commands: models Swift, Deep, and Plain
(which has no effort setting) and all four permission modes. In ask mode every turn's first command
needs approval; in plan mode every turn ends with a plan, whose approval switches back to
bypass. Every turn reports simulated context and rate-limit usage that grows with each turn, and
`/compact` empties the context. The terminal button opens a real shell in the working directory, as
for any agent.

Steering appends to the reply, and Stop ends the turn as interrupted. The adapter lives in
`lib/native/demo`.

The demo has no [model providers](../docs/providers.md), even posing as Claude Code: the
model menu's provider groups need a real Claude Code or Codex. The hub's Providers tab works with
the hub above.

<a id="code-layout"></a>

## The code separates rendering, state and generated API types

- `src/app/`: the routes: the chat (`/chat/`), its embeddable version (`/chat/embed`) and the hub's
  page (`/chat/hub/`).
- `src/components/chat-provider.tsx`: the chat's state and actions, read with `useChatSelector`
  and `useChatActions`. The conversation is one reducer, `lib/conversation-state.ts`; the hooks
  beside the provider (`use-event-stream.ts`, `use-drafts.ts`, `use-queue.ts`,
  `use-session-cache.ts`, `use-transcript.ts`, `use-session-cost.ts`, `use-earlier-tasks.ts`,
  `use-session-reset.ts`, `use-agent-answers.ts`) feed it. A chat nobody sees suspends (`lib/chat-activity.ts`, read with `use-chat-activity.ts`):
  3 s after the hub hides its frame, 30 s after its tab goes to the background. Anything that holds
  a connection or reads on a timer takes `suspended` and stops until the chat shows again: the
  event stream resumes from its watermark, the terminal reconnects, and the polls read once more.
  A new poll or stream should do the same, or the hub's frames take the browser's connections to
  the hub's origin again.
- `src/components/message-input.tsx` with `message-input/` (the buttons in
  `composer-actions.tsx`, attachments, slash command suggestions, favorites) is the composer;
  `message-list/` the transcript; `hub-view.tsx` with `hub/` the hub's page.
- `session-settings.tsx` is the composer's permission mode, model and effort menus; the model menu
  lists the agent's accounts when it has more than one (`lib/session-settings.ts`).
- `file-viewer.tsx` holds the file the viewer shows and opens `file-viewer-dialog.tsx`: the PDF
  preview (`pdf-preview.tsx`, `lib/pdf.ts`) and
  notes on a file's lines (`line-notes.tsx`, `review-notes.tsx`, `lib/review-notes.ts`), which go
  to the agent as one message. `explorer.tsx` is the Explorer; its Changes tab is
  `git-changes.tsx` with `lib/git-changes.ts`.
- The look is in `src/app/globals.css`: the colors of each background (`lib/background.ts`), light and
  dark, with the same tokens in every set; `tokens.test.ts` checks that and the contrast of text.
  `bg-primary` is for what you press and what is picked; the state colors only for state.
  `hub/creature.tsx` draws the hub's states; the chat has none.
- `src/lib/`: the logic as plain modules with bun tests beside them, and the API client
  (`chat-api.ts`, its types and routes from the generated `api-schema.ts`), with what it shares
  with the hub's clients in `http.ts` (`ApiError`, `refusal`, `jsonInit`). `lib/` never imports
  from `components/`.
- Hooks: one that reads the chat's state, or serves one component, sits beside what uses it in
  `src/components/`; one that knows nothing of the chat (`use-loaded.ts`, `use-copy.ts`,
  `use-persisted.ts`) in `src/lib/`.
- `src/test/`: fixtures and fakes the tests share. A test file that renders with effects
  (react-dom/client, a hook) calls `withDOM` (`dom.ts`) for happy-dom's document and mounts with
  `render.tsx`; the others render on the server.

- The hub's frame messages (`lib/hub-frame-messages.ts`) are read field by field on both sides, and
  a message without `v` is protocol 0: keep reading those, since a hub page and its frames can be
  of different builds. Raise `FRAME_PROTOCOL` for a change an older end would misread, and update
  the table in [the architecture guide](../docs/architecture.md#frame-protocol) (and its zh-TW twin).
- First load: a large library the first paint doesn't need loads when it is first needed, with
  `next/dynamic` or `import()`: the Explorer, the file viewer, Issues, the hub's settings, Mermaid,
  xterm, html-to-image, pdf.js (`lib/pdf.ts`), and highlight.js (`lib/markdown/lazy-highlight.ts`: code blocks show plain
  until it loads). Check a new dependency's place in the build's chunks before it goes in.

Run `bun run typecheck`, `bun lint` and `bun test` before a change goes in.

<a id="what-the-chat-keeps-in-the-browser"></a>

## The browser stores transcripts and local interface preferences

The chat stores one conversation per server in IndexedDB: the latest 20 tasks, as the server's
replay sends them, not earlier pages loaded on scroll. Reopening shows the cached transcript
immediately, then fetches changes; saves write only changed messages. Caches expire after 14 days
without use or past 10,000 records, and beyond 100 servers or 50,000 records in all, the least
recently used go; a hub opens each instance as a server of its own.

Drafts, failed messages, dismissed notices, notes on the changes, the theme and the background stay in localStorage. If the chat crashes, the error
screen shows the error and offers to clear that server's cached conversation and reload.

<a id="interface-screenshots"></a>

## Capture scripts reproduce the documented interface

These Chromium captures show the production chat UI built with `make build`, served by a dedicated
Tendyard server running `native-demo`. The backend delivers real native events and requests;
agent replies and tool results are simulated.

![Native desktop chat with structured tool activity and session controls](../docs/screenshots/chat-desktop.png)

The task groups the prompt, tool activity, and reply. Session controls appear in the composer,
and wide screens show thinking alongside the transcript.

![Expanded tool call with its command input and full result](../docs/screenshots/tool-call.png)

Expand a tool row to inspect its input and full output. This demo lists a simulated workspace; it
does not run the displayed command.

![Explorer Index tab with task navigation and settings tabs](../docs/screenshots/explorer-index.png)

Open Explorer with ⌘K / Ctrl+K to jump to a task, open a discovered file, or reach the Changes,
Session and Webhook tabs.

![Mobile native chat with the prompt, tool output and reply](../docs/screenshots/chat-mobile.png)

On phones, thinking collapses into the conversation and the composer stays at the bottom. The
permission mode, model, and context controls take a second row when you ask for it from `⋯`.

The [screenshot guide](../docs/screenshots/README.md) includes native question and plan cards, the
file viewer, the model menu, the hub, and instructions for regenerating the images with
[scripts/capture-docs.mjs](../scripts/capture-docs.mjs) and [scripts/capture-hub.mjs](../scripts/capture-hub.mjs).
