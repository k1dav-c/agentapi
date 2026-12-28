# Chat UI guide

English | [繁體中文](chat-ui.zh-TW.md)

The chat embedded in `agentapi` at `/chat` lets you assign work, inspect results and answer an agent from a
desktop or phone, through the same [HTTP API](api.md#http-api-reference) other clients use.

- **Send work:** compose tasks, attach files and choose when messages reach the agent.
- **Follow execution:** read the transcript, tool calls, thinking and subagent steps.
- **Make decisions:** answer requests and adjust the model, permissions and usage controls.
- **Inspect the workspace:** open files, diffs, earlier sessions and the shared shell terminal.
- **Stay connected:** use alerts, cached transcripts and the hub to follow agents across machines.

Screenshots and animations show Tendyard v5.24.0 running `native-demo` on a sample site. The demo's
replies, tool results, models and usage are simulated. In the animations, a blue dot marks the pointer and clicks. To
reproduce the captures, use [scripts/capture-docs.mjs](../scripts/capture-docs.mjs) as described in the
[screenshot guide](screenshots/README.md).

## Contents

- [The window keeps agent status and work controls together](#the-window)
- [Each task keeps its prompt, steps and reply together](#tasks-and-the-transcript)
- [The composer sends work now or queues it for later](#sending-tasks)
- [Session controls change how the agent works](#agent-settings)
- [Decision cards collect the answers the agent needs](#requests-and-decision-cards)
- [The file viewer combines source, previews and diffs](#files)
- [Explorer brings session history, files and integrations together](#session-explorer)
- [Lineage shows what each subagent did](#lineage)
- [The terminal runs shell commands in the agent’s directory](#shell-terminal)
- [Session details identify the agent and configure alerts](#session-details-and-alerts)
- [Phone layouts keep the conversation and decisions within reach](#phones)
- [The hub opens agents across machines in this chat](#the-hub)
- [Caching restores the transcript while streams reconnect](#connection-and-caching)

<a id="the-window"></a>

## The window keeps agent status and work controls together

![The chat with two finished tasks: prompts, tool calls, thinking notes and the composer](screenshots/chat-desktop.png)

- **Header.** The agent's mark (the logo of Claude, of OpenAI for Codex, of Pi, or Gemini's sparkle for Antigravity CLI; a square for other agents) and type, the session name and the Tendyard version. On the right:
  the status (Ready, Working with a timer, or Needs you; click it for the
  [session details](#session-details-and-alerts)), the tokens used so far, and buttons for
  [search](#search), the [shell terminal](#shell-terminal), the [Explorer](#session-explorer)
  and the light or dark theme.
- **Transcript.** One block per task, oldest first. The left column shows when each task started
  and how long it took.
- **Composer.** The message box and its toolbar: the permission mode, the model and
  reasoning effort, and how full the context is; then the attachment button, more input options
  and the send button. A strip above it shows what the agent is doing; the line under it lists the keys.
- The ↑ and ↓ buttons at the bottom right jump to the previous and the next task.
- At the end of the transcript, the chat follows what arrives. Scrolled up, you stay where you are:
  the agent's reply and queued messages going out don't move you, and the jump-to-end button counts
  the updates. A message you send takes you to the end.

![Sending a task: the agent thinks, runs a tool and replies](screenshots/demo-task.gif)

<a id="tasks-and-the-transcript"></a>

## Each task keeps its prompt, steps and reply together

Every message you send starts a task. A task shows your prompt in a tinted block labelled "You",
then the agent's logo and name, and what it did, in order: its reply in Markdown, a row for each tool call, and its
thinking. The task's header shows its number and state (Queued, Working, Waiting for you, Done,
Failed or Limit reached), a Stop button while it works, and its ⋯ menu. The server's
[task](api.md#tasks) determines the state. Failed means the agent reported an error or
exited; hover to see the first error. Limit reached means a usage limit stopped it; hover for the
agent's message. The server also assigns tool calls and thinking to tasks.

A message you steer into the running task stays in that task: it shows among the agent's
steps where it arrived, as your message marked *steered*, and the task keeps its number, state and
cost. The numbers are the server's, as `GET /tasks`, webhooks and the hub count them.

The task's start time and duration appear in the left margin on wide screens, or after its number
in the header on narrower screens. Claude Code, Codex and Pi also show the cost of model
calls made during the task, including subagents, at provider list prices. Calls between tasks,
such as compaction, don't count toward a task.

Subscriptions aren't billed this API-equivalent cost. Hover for calls and tokens. Costs refresh
at the end of a turn and every 15 seconds during it. See [Session costs](agents.md#session-costs)
for the calculation and price configuration.

![A task's time rail: its start time, duration and cost](screenshots/task-cost.png)

<a id="tool-calls"></a>

### Tool rows reveal inputs and results when expanded

![An expanded tool call with its input and its result](screenshots/tool-call.png)

A tool call takes one row: its command (`$ ls`) or the tool's name, its state (waiting for approval,
an error, a failed command's exit code), how long it took and a preview of its result. Click the row for the tool's input and
its whole result. File names on the row, from the tools that read, write or edit files, open the
[file viewer](#files). An expanded call lists its files and shows its change as a diff, with the raw
input a click away. Tool results that are images (Claude Code reading a screenshot, Codex's
`view_image`) show as thumbnails that open in full size.

<a id="thinking"></a>

### Thinking notes appear beside the steps they explain

On wide screens, thinking appears in the right margin beside the relevant step. The notes beside a
step take no more height than the step, so long thinking doesn't open a gap in the transcript: what
doesn't fit fades out above **Show all**, which shows every note and makes room for them. Long
notes show six lines; click to expand.
On narrow screens, thinking collapses into a "Thinking · *title*" line within the task.

<a id="messages-and-long-tasks"></a>

### Long tasks reveal earlier steps on demand

Each agent message has buttons to show it as raw text instead of Markdown (each message on its own),
to search inside it, and to copy it; your prompt has a copy button. A table wider than the column
scrolls sideways, with a shade at the right edge while there is more; its button at the top right
(always shown on a touch screen) opens it in a popup as wide as the window. A task with many steps
shows its latest 40; **Show *n* earlier steps** brings back the rest. A code block that names its
language (```` ```go ````) is colored by its syntax; on a page's first load the colors come a moment
after the text. A message keeps its line breaks, and numbered lines right after a line of
text (`3. …` below "Still to check:") show as a list from their number, which Markdown files don't
do.

Copying a selection from rendered Markdown (a message, a task's Markdown preview, a Markdown file's
preview) copies its Markdown: list markers and indentation, code fences, emphasis and links stay as
the source has them, without the backslashes that escape punctuation (`\*`, `\_`) outside code. A
selection that starts or ends inside a link, emphasis, a code block or a table takes all of it. Rich
editors paste the formatted text instead.

![A mermaid block's preview: the deploy flow fitted to the window, with − Fit + to zoom](screenshots/mermaid-preview.png)

A fenced `mermaid` (or `mmd`) code block has a **Preview diagram** button beside Copy, always shown,
in your messages, the agent's and Markdown files in the [file viewer](#files). It opens the diagram
in a popup in the chat's theme, fitted to the window; − and + zoom in steps of 25% from 25% to 400%,
and the button between them switches between Fit and 100%. The chat loads Mermaid the first time a
diagram opens, and draws it with Mermaid's strict security level: no scripts, click handlers or
HTML labels. A diagram that doesn't parse shows Mermaid's error.

<a id="long-conversations"></a>

### Earlier tasks load when you scroll back

The transcript shows the latest five tasks; **Show *n* older tasks** shows the others the chat
has. On connecting it gets the latest 20 tasks from the server, so opening a months-long
conversation doesn't require loading its whole history. Scroll to the top, or click **Show earlier
tasks**, and the chat reads the 20 before them; what you were reading stays where it was. The task
numbers are the server's, so they count the tasks not loaded yet.

A long conversation arrives in parts: the newest tasks first, each with its reply, then the older
ones above them. Until it is all there, the top of the transcript says **Loading the
conversation…**, and a task whose reply hasn't come yet says **Loading the reply…** under its
prompt.

<a id="the-task-menu"></a>

### The task menu previews, copies and exports one task

![The task menu with Preview Markdown, Copy task and output, and Export Markdown](screenshots/task-menu.png)

The ⋯ button in a task's header turns the task into Markdown: the prompt, the agent's output and
every tool call with its input and result. **Copy task and output** puts it on the clipboard,
**Export Markdown** downloads it as a file, and **Preview Markdown** shows it first, with Copy and
Download buttons.

![The Markdown preview of a task, with Copy and Download](screenshots/task-preview.png)

<a id="search"></a>

### Search finds text in the tasks already loaded

![The transcript searched for "notes": the matches are highlighted and counted](screenshots/search.png)

The search button (⌘F / Ctrl+F) opens a search bar above the transcript. It counts the matching
tasks and matches, highlights them and steps through them with the arrows. The menu next to it
narrows the tasks to those that are running, queued, failed, stopped by a usage limit, completed, or
had a tool error. While you search, the matching messages show as plain text, every step of a long
task shows, and tool calls with a match open. The search goes through the tasks the chat has
loaded: in a [long conversation](#long-conversations), **+*n* earlier** in the bar loads the
earlier tasks to search them too.

<a id="sending-tasks"></a>

## The composer sends work now or queues it for later

<a id="the-composer"></a>

### The composer combines prompts, attachments and send controls

Enter sends; Shift+Enter starts a new line. The paperclip attaches files of up to 100 MB each, and
pasting an image attaches it too (pasted text stays text); an image over 10 MB reaches the agent as
its path rather than as an image. Attachments show in the composer, images
as thumbnails that open in full size (in sent messages too), and can be removed before you send.

![The composer with an image attached](screenshots/attachments.png)

The agent gets the path of each attachment, and PNG, JPEG, GIF and WebP attachments as images too.
Tendyard removes an upload once it is 7 days old and the conversation no longer refers to it.

**More input options** (⋯) has voice input where the browser supports speech recognition: it
dictates into the composer in the browser's language.

The draft and its attachments survive a reload. A message that didn't reach the server stays in the
chat marked as not sent, even after a reload, with buttons to retry or dismiss it.

In a chat the hub opens, **☆** in the composer inserts one of the hub's [favorites](hub.md#favorites)
(prompts you keep on the hub) into an empty message, or as a paragraph after what you typed. It
doesn't send it, and Ctrl/⌘+Z takes it back out. **Manage favorites…** in the same menu opens them
in the hub's settings.

![The ☆ menu of favorites in the composer](screenshots/composer-favorites.png)

<a id="while-the-agent-works"></a>

### Running turns accept queued, steered or interrupting messages

![A long turn with two queued tasks and the send menu open: Queue, Steer, and Interrupt & send](screenshots/queue-steer.png)

Messages sent while the agent works wait in a server queue, shown below the message box. They run
in order after the turn ends, and every open chat follows queue changes live. You can edit, move
or remove queued tasks. The ↳ button steers a queued task into the running turn.
The send menu offers three modes:

- **Queue** (Enter): send it once this turn ends.
- **Steer** (⌘/Ctrl+Enter): add it to the turn the agent is working on.
- **Interrupt & send** (⌘/Ctrl+Shift+Enter): stop this turn, then send it.

The red button next to the send button, and the task's Stop button, interrupt the turn. While the
agent waits for an answer to a request, a new message queues behind it, marked *held until you answer the agent*.

![A long turn: a task queued, another steered into the turn, then Stop](screenshots/demo-queue.gif)

<a id="slash-commands"></a>

### Slash commands control the session from the composer

![The slash commands listed after typing a slash](screenshots/slash-commands.png)

Type `/` to list commands handled by the chat; Tab completes a suggestion. Other slash
commands go directly to the agent, including Claude Code's `/code-review`.

| Command | What it does |
| --- | --- |
| `/model [model]` | Switches the model, or lists the models |
| `/effort [effort]` | Changes the reasoning effort |
| `/mode [bypass\|auto\|ask\|plan]` | Changes the permission mode |
| `/plan` | Switches to the plan mode |
| `/compact` | Summarizes the conversation to free the context (for Claude Code, the chat sends Claude Code's own `/compact`) |
| `/clear` | Starts a new conversation: restarts the agent in a new session |
| `/terminal` | Opens the shell terminal |
| `/login` | Runs the agent's login command in the shell terminal |
| `/help` | Lists these commands |

`/terminal` and `/login` appear when the shell terminal is on.

<a id="keyboard-shortcuts"></a>

### Shortcuts send messages and navigate without the mouse

![The keyboard shortcuts](screenshots/keyboard-shortcuts.png)

Press ? for the shortcuts; the session details menu has them too.

<a id="agent-settings"></a>

## Session controls change how the agent works

The composer's toolbar changes the agent's settings while it runs (`PUT /settings`). They
stay for the session: Tendyard gives them to the agent again after it restarts or logs in again and,
with `--state-db`, after Tendyard restarts.

![Switching to the ask mode and the Deep model at max effort, then the context](screenshots/demo-settings.gif)

<a id="permission-mode"></a>

### Permission mode determines when tools need approval

![The permission mode menu: Bypass, Auto, Ask and Plan](screenshots/permission-mode.png)

- **Bypass**, the default: tools run without asking.
- **Auto**: the agent's own review decides what may run.
- **Ask**: tool calls that need approval come to the chat first, as [approvals](#approvals).
- **Plan**: the agent proposes a [plan](#plans) before it changes anything.

Pi has no permission modes, so its toolbar has no mode menu.

<a id="model-and-reasoning-effort"></a>

### The model menu selects the model, effort and provider

![The model menu with three models and the reasoning efforts of the chosen one](screenshots/model-settings.png)

The menu lists the agent's models with their descriptions, and the reasoning efforts the chosen
model supports. Codex takes a new model or effort with its next turn.

![The model menu of Claude Code: its own models, then those of two providers from the hub, each under its name and host](screenshots/model-providers.png)

For Claude Code and Codex, the menu then lists the models of each
[model provider](providers.md), under the provider's monogram, name and host; a
provider the hub keeps is marked **hub**. A line under them says what a switch does with this
agent. Picking a provider's model switches the agent to that provider, and picking one of the
agent's own models switches it back. The conversation goes on: Claude Code switches from its next
API call, and starts again on its session to go back; Codex starts again in a new thread that gets
the conversation's messages as text. While a switch runs, the button says **Switching to …**, and a
toast says which model the agent is on once it is done. A switch that starts the agent again can't
be made during a turn. On a provider, the button shows a cloud in place of the brain, and the
provider's name after the model. A provider that lists no models isn't in the menu. A provider
whose calls fail now (the agent's latest call to it failed, or half of the last hour's did) has an
amber warning beside its name; hover for how many calls failed and the last error, with when.

![Claude Code's model menu ending with its Account section: default chosen, personal not signed in, work limited until its usage limit resets, and Add account…](screenshots/account-menu.png)

For Claude Code and Codex, the menu ends with an **Account** section. With more than one
[account](agents.md#accounts), it lists each by name with who it is signed in as, **Same login as** under one
that shares another's login and so its usage limit, **Not signed in** under one without
credentials and **Limited until** and the time under one a usage limit holds. Picking one starts the
agent again on that account and the same session; the button then shows the account after the model,
unless it is `default`.

**Add account…**, there even while `default` is the only account, creates one without a shell. The
dialog says what an account is: its own login, with the session logs, history and settings shared. It
asks for no name: the menu calls the account by the email address it is signed in as. **Add and sign
in** starts the agent again on the new account, where it waits for the login: the login card's **Run in
terminal** types the account's login command, with its `CLAUDE_CONFIG_DIR` or `CODEX_HOME`, into the
chat's terminal. Open the login link in a private window, because the browser signs in as whoever it
is signed in as already. When you signed in as the same user as another account, the card says so and
asks for another login; the agent doesn't start on the duplicate. During a turn the dialog only
creates the account; pick it in the Account section once the turn ends. While the agent waits for a login, the menu keeps its Account section:
pick another account, `default` included, to go on without signing in; the login card goes away
once the agent runs there.

<a id="context-and-usage-limits"></a>

### Usage indicators show context and account capacity

![The context popover: the tokens in the context window, and the 5-hour and weekly usage limits](screenshots/context-usage.png)

The ring shows context-window usage. Open it to see the token count after the last turn and the
account's limits, usage and reset times: Claude Code's 5-hour and weekly limits, Codex's usage
windows, or Antigravity CLI's 5-hour and weekly limits for each model group. The agent compacts a full context automatically; use `/compact` to request it now.

![A note above the composer: the prompt cache expired and the next message reads 120k tokens again, with Compact](screenshots/cold-cache.png)

Claude Code keeps the conversation in the model provider's prompt cache for an hour after
its last use on a subscription, five minutes with an API key. Once the cache has expired, the next
message has the model read the whole context again, at the full price and against the usage
limits. While the agent is idle with an expired cache and at least 50k tokens of context, a note
above the composer says so, with **Compact**. A closed note comes back only once a later
turn's cache expires too.

<a id="a-usage-limit"></a>

### The limit card lets you continue or release the queue

![A task stopped on the 5-hour limit, marked Limit reached: a card with the reset time and Continue at reset, Continue now and Send queued tasks, and a task held in the queue](screenshots/limit-card.png)

When the account reaches a usage limit, the agent stops its turn, and a card above the
composer says when the limit resets. The queued tasks wait until then, marked *held until the usage
limit resets*, instead of failing one by one. **Continue at reset** sends a message that has the
agent go on with the task a minute after the reset, **Continue now** sends it now, and **Send queued
tasks** lets the queue go at once. A task you send yourself goes out right away. Until the reset
the agent needs you, as with a request: the header, the tab title and its icon say so, and a background
tab with notifications on shows a notification.

With another [account](agents.md#accounts) signed in and free, Tendyard
moves the agent to that account instead and continues the turn there; a warning says which account
took over.

<a id="a-failed-api-request"></a>

### The retry card lets you retry now or cancel the wait

![A task the API's gateway failed with a 502: the card counting down to the first of 15 retries, with Retry now and Cancel, and a task held in the queue](screenshots/retry-card.png)

When a turn fails on an API error that may pass, such as a 502 from a gateway or an overloaded API,
Tendyard tries it again by itself (see [Transient API errors](agents.md#transient-api-errors)).
A card above the composer says what the API returned, with the agent's message, and counts down
to the retry: *Retrying in 0:28 (1 of 15)*. The queued tasks wait, marked *held until the failed task
is tried again*. **Retry now** tries at once, and **Cancel** gives up on the task and lets the queue
go. A task you send yourself goes out right away. The agent counts as working meanwhile, and the
status strip says it waits to try the failed task again. The failed task itself shows Failed; the
retry is the next task.

<a id="requests-and-decision-cards"></a>

## Decision cards collect the answers the agent needs

What the agent asks you appears above the composer as a card, and the agent waits. The status line
above the card (on a phone, the card itself), the header and the tab title say "Needs you", the
task shows "Waiting for you", and its tool row shows what it waits for. Number keys pick an option. A request is answered once, from
any open chat; one that can no longer be answered says so.

<a id="approvals"></a>

### Approval cards let you allow or deny a tool request

![An approval card for a command: Allow, Always allow Bash in this session, and Deny with a note](screenshots/native-approval.png)

A command or file change that needs your approval (in the ask mode, or when the agent's
own policy asks) shows what would run and why. **Allow** runs it once, **Always allow** allows the
tool for the rest of the session, and **Deny** refuses it; the optional note tells the agent what to
do instead.

![Approving a command: the card comes up, Allow, and the turn goes on](screenshots/demo-approval.gif)

<a id="questions"></a>

### Question cards collect answers before submitting them together

![A question card on the first of three steps: Package manager, Checks and Notes](screenshots/native-question.png)

The agent's questions come one step at a time: single choice, several choices or free
text. **Next** moves to the next step and the last one sends every answer together. Secret answers
are masked while you type and stored as `[redacted]`.

![Answering three questions: a choice, two checks and a note](screenshots/demo-question.gif)

<a id="plans"></a>

### Plan cards let you approve or return a plan with feedback

![A plan card with the plan in Markdown, Approve the plan, Keep planning and a feedback field](screenshots/native-plan.png)

A plan shows in Markdown. Approve it, or keep planning and tell the agent what to change.
Claude Code and Codex also let you choose how the agent then implements the plan: Claude Code with
bypassed permissions, auto-accepted edits or edits you approve, Codex in the bypass, auto review or
ask mode.

<a id="logging-in"></a>

### Login cards show the command and machine needed to sign in

![A login card: the command to run, the host and user to run it as, Run in terminal and Check again](screenshots/login-card.png)

When the agent isn't logged in, or loses its login during a session, a login card names the command
to run (`claude auth login`, `codex login --device-auth`, Pi's `/login` or `agy acp --login`) and the host and user to
run it as. Codex signs in with a device code: open the link it prints, on any device, and enter its
one-time code, so no browser has to run where Tendyard runs. **Run in terminal** runs it in the
[shell terminal](#shell-terminal); **Check again** checks right away. Tendyard also tries again
every 5 seconds, and messages wait in the queue meanwhile, marked *held until the agent is logged in*. (The screenshot shows `dev-machine` and
`dev` in place of the real host and user.)

<a id="files"></a>

## The file viewer combines source, previews and diffs

File names in the chat open a viewer on the file the agent works on: a file name on a tool call's
row, a path in inline code in the agent's reply (`lib/foo.go:12` opens at line 12), a Markdown link
to a path (`[table](/home/me/notes.csv)`, also with `#L12`) or a `file://` URL, as Antigravity CLI
writes them (`[login.png](file:///home/me/app/login.png)`), and the Explorer's Files and Changes tabs. Only files inside the agent's working directory
open, and files in the machine's temporary directory (`/tmp`, `$TMPDIR`) by their absolute path,
where agents write scratch files such as a pull request's body. The viewer's header
reloads the file; on a phone the viewer takes the whole screen.

![The viewer on my-app/docs/notes.md, with a note that docs/notes.md isn't in the working directory and this is the file found for it](screenshots/file-find.png)

An agent started in a home directory may name files relative to a repository below it, sometimes
with the wrong case. If that path doesn't resolve in the working directory, the viewer searches
below it (`GET /files/find`). It leaves out hidden directories, dependencies and Go's module cache
unless the path goes into them, and stops after 50,000 entries or 2 seconds. A single match opens with a note showing the original path; multiple matches are listed
for you to choose from.

![Opening index.html and its preview, then the diff of README.md](screenshots/demo-files.gif)

<a id="file-tabs"></a>

### Tabs keep the files you opened

Each file opened gets a tab at the top of the viewer, as in VS Code. A tab shows the file's name,
with as much of its directory as tells two tabs of the same name apart; its tooltip has the path.
A tab keeps its view (File, Preview or Diff), its line and the tool call's change while you look at
another, and switching back doesn't read the file again. Opening a file that has a tab shows that
tab and reads the file again, at the new line if the link has one.

![The file viewer's tabs: styles.css pinned, README.md kept, docs/README.md in the preview tab in italics, the two READMEs told apart by their directories, and the preview tab's menu](screenshots/file-tabs.png)

A file opens in the preview tab, whose name is in italics: the next file opened takes its place.
Double-click the tab, pin it, choose **Keep open** in its menu or write a note on the file to keep
it. A pinned tab moves to the left and shows a pin in place of its ×; click the pin to unpin it.

Pin a tab with its pin button (on the tab shown, and on another when the pointer is over it),
Alt+Shift+P, or its menu: right-click the tab, long-press it on a touch screen, press Shift+F10, or
use the **⋯** button at the end of the tabs, which acts on the tab shown. The menu also closes the
tab, the others, those to its right, or all of them; the last three leave pinned tabs open. A tab
also closes with its ×, a middle-click, Delete or Alt+Shift+W. The arrow keys, Home and End move
between the tabs. Closing the last tab closes the viewer.

Closing the viewer keeps the tabs: the next file you open shows them again. They are kept in the
browser for each server, so a reload keeps them too, without the tool calls' changes. A tab whose
file is gone shows that the file wasn't found. Up to 12 tabs that aren't pinned stay open; past
that, the one shown longest ago closes. On a phone the tabs scroll sideways, and the tab shown
scrolls into view.

<a id="the-file"></a>

### Source view shows file contents with line numbers

![The file viewer on index.html, with line numbers and syntax highlighting](screenshots/file-viewer.png)

**File** shows the file with line numbers and syntax highlighting, up to 1 MiB (`GET /files/content`).
A line number starts a [note](#notes-on-the-changes) on that line.

<a id="the-preview"></a>

### Preview renders supported documents and images

HTML, Markdown, Mermaid (`.mmd`, `.mermaid`), SVG and PDF files have a **Preview** tab, and an
image file shows as the image.

![The preview of index.html: the page with its stylesheet and logo](screenshots/file-preview.png)

An HTML page renders with the stylesheets, scripts, images, fonts and media it refers to by
relative path inlined (`GET /files/preview`; up to 4 MiB each, 16 MiB in all; a note lists what was left out). It runs in
a sandboxed frame without an origin of its own: its scripts run, but they can't reach the chat, its
session or the API, and storage and cookies last only while the preview is open. Its
Content-Security-Policy lets it load what it refers to, also from other hosts, but not fetch, open
sockets or submit forms; a remote image or script it loads still sends that host a URL. Script
modules that import other files don't load.

![The preview of a Markdown file with a heading, an image, a list, a table and code](screenshots/file-markdown.png)

A Markdown file opens on its preview. Relative images load from the working directory, and relative
links open their file in the viewer (`#L12` at its line). PNG, JPEG, GIF, WebP, BMP, ICO and SVG
files show as images (`GET /files/image`).

![The preview of docs/flow.mmd: the diagram fitted to the file viewer](screenshots/file-mermaid.png)

A Mermaid file opens on its preview too, which draws the diagram fitted to the viewer; inline code
that names one (`flow.mmd`) opens it.

![The preview of docs/release-1.1.0.pdf: its first page drawn at 120%, with the page count and the zoom buttons](screenshots/file-pdf.png)

A PDF opens on its preview, which draws its pages with pdf.js as wide as the viewer (`GET
/files/pdf`, up to 50 MiB). The toolbar shows the page in view and the page count, and zooms in, out
and back to the width. Pages are drawn as they scroll into view, and their text can be selected and
copied. pdf.js loads only when the first PDF opens. A password-protected PDF isn't shown.

<a id="the-diff"></a>

### Diff view shows edits in their file context

![The Diff tab: the uncommitted changes to README.md](screenshots/file-diff.png)

**Diff** shows the change the tool call made (**This change**) and the file's uncommitted changes
against `HEAD` (**Uncommitted changes**), up to 1 MiB (`GET /files/diff`). The diff reads only the git repository: no diff driver,
textconv or fsmonitor of the repository or the user runs.

In the uncommitted changes, the lines of the file as it is now (added and unchanged) have their line
number, which starts a [note](#notes-on-the-changes) on that line.

<a id="notes-on-the-changes"></a>

### Notes on the changes go to the agent in one message

Click a line number in the Diff or File tab to write a note on that line. Shift-click another number,
or drag over the numbers, for several lines; on a touch screen, tap the last line's number while the
note is empty. With the keyboard, Tab reaches the numbers, the arrow keys move between them, Enter
starts a note and Shift+Enter extends it. ⌘/Ctrl+Enter saves a note and Escape cancels it.

![Notes on the changes to README.md: one saved on line 3, one being written on lines 20-22, and the notes panel](screenshots/file-notes.png)

The notes button in the viewer's header counts the notes and opens the notes panel, which lists
them, the file shown first. There you add a note on the whole file, edit or delete a note, and send
this file's notes or all of them. While notes wait, a card above the composer counts them, with
**Review** and **Send notes**.

![The card above the composer: 2 notes on the changes, not sent yet, with Review and Send notes](screenshots/notes-dock.png)

Sending makes one message, which queues like any message while the agent works; the notes sent are
removed. Each note names its file, its lines (or `Scope: whole file`) and the first line's text, so
the agent finds it after the lines moved:

```text
Notes on the changes:

File: lib/foo.go
Lines: 12-18
Excerpt: func parse(input string) (Config, error) {
Note: rename this and add a test
```

Notes are kept in the browser for each server, so a reload keeps them, until they are sent or the
conversation is cleared (its epoch changes).

<a id="session-explorer"></a>

## Explorer brings session history, files and integrations together

The Explorer (⌘K / Ctrl+K, or the folder button) has six tabs. The Index, Files and Links lists
have a filter box.

### Index

![The Explorer's Index tab listing two tasks, each marked Done](screenshots/explorer-index.png)

The tasks of the session, newest first, each with its state; click one to jump to it.

### Files and Links

![The Explorer's Links tab with a link and the task it came from](screenshots/explorer-links.png)

**Files** lists the absolute file paths the session mentions, to open in the file viewer. **Links**
lists the web links, each with the task it came from, including links a terminal wrapped onto the
next line.

### Changes

![The Explorer's Changes tab: two unstaged files, and a drafted commit message with Copy and Ask the agent to commit with it](screenshots/explorer-changes.png)

The uncommitted changes in the agent's git repository, grouped as conflicted, staged, unstaged and
untracked, with the branch and how many commits it is ahead of its base branch (`origin/HEAD`, else
`origin/main`, `origin/master`, `main` or `master`). Click a file to open its diff in the file
viewer. **Refresh** reads the changes again.

With Claude Code or Codex, **Draft commit message** and **Draft PR description** run the agent's CLI
once, headless, on the changes (`claude -p` on Sonnet, or `codex exec`), outside the conversation:
the session doesn't see it and nothing is saved to it. A draft takes a few seconds to a minute. The
commit message covers every uncommitted change, or only the staged ones while **Commit message for
the staged changes only** is checked (the default when something is staged). The pull request
description covers the changes since the branch left its base, including those not committed yet,
and keeps the headings of the repository's pull request template if it has one. Edit the draft,
then **Copy** it, or **Ask the agent to commit with it** (or **to open the PR with it**), which sends
the agent a normal message with the text. Tendyard itself never commits or pushes.

The draft uses the CLI's own login, not a model provider the conversation switched to; when the CLI
isn't logged in, the tab shows its error. Pi and Antigravity CLI have no draft buttons. See
[Security](security.md#drafts-run-the-agents-cli) for what the headless run can do.

### Session

![The Explorer's Session tab: what the sessions cost today, in 7 and 30 days and in all, and Claude Code's sessions in the directory with Open and Start a copy, one asking for a second click](screenshots/explorer-sessions.png)

For Claude Code, Codex and Pi, this tab lists sessions in the working directory from the
agent's logs, with names, first messages, message counts, last-change times and costs. A card above
the list totals session and subagent costs for today, the last 7 and 30 days (including today, in
your time zone), and all time. These are API-equivalent costs at list prices; hover for tokens.
Once the agent has used a [model provider](providers.md) besides its own, the card
lists **By provider** what the sessions spent on each, the agent's own as **Own provider** and the
others by name (by ID for a provider without one, or one the server no longer has): calls, tokens
and cost. A gateway's models often have no known price ([Prices](providers.md#prices) adds one): a
provider whose calls have none says **no price** rather than `$0.00`, and one whose calls only
partly have one ends its cost with `+`. Hover a row for its tokens by kind.

**Open** restarts the agent on a session and displays its conversation. **Start a copy** opens a
copy under a new id, leaving the original session unchanged. Both replace the current conversation
and queue, and require a second click.

![The Explorer's Session tab asking for a second click to restart the agent](screenshots/explorer-session.png)

The tab names the agent with the version of its CLI (`Claude Code 2.1.302`). Tendyard can update
the CLI of Claude Code, Codex, Pi and Antigravity CLI when it starts the CLI directly. Then
**Update** and the agent's name (**Update Claude Code**) installs the latest release and restarts the
agent into it on the same session, once the agent is idle: its task finished and nothing waits for
an answer. **Update now** doesn't wait: it
interrupts the task. The tab shows how far it got (updating, waiting for the task, restarting,
updated or already the latest), **Cancel the update** while it waits (the installed release stays,
and the agent runs it from its next start), and a failure with the installer's error. The server
must allow updates from clients (`--allow-update`, the same opt-in that lets the hub update
Tendyard); otherwise the tab says so.

![The Session tab's note under the version: Claude Code sent 2 things this Tendyard doesn't understand, opened to its keys](screenshots/session-drift.png)

When the agent's CLI sent something this Tendyard doesn't understand, or its session logs hold it
([protocol drift](agents.md#protocol-drift)), a quiet note under the version says so for each CLI
version (**Claude Code 2.1.346 sent 2 things this Tendyard doesn't understand**). It opens to list
the keys, each with its kind and how often it was seen. The tab reads it while it shows, and again
every minute.

**Restart agent** stops the agent, clears the conversation and starts it again in a new session; it
asks for a second click. When Tendyard has given up on an agent that kept exiting, this starts it
again. An agent whose CLI Tendyard can update is updated to its latest release first.

**Download conversation JSONL** saves every message, tool call and result of the session, one event
per line, followed by those of the subagents the agent ran; the session details menu has it too.
The server streams it, including earlier tasks the chat may not have loaded.

### Webhook

![The Explorer's Webhook tab: the receiver URL, event groups, signing secret, instance ID, heartbeat and public URL](screenshots/explorer-webhook.png)

Configure a webhook here even if Tendyard started without one. Set the receiver URL, signing
secret, instance ID, public URL and heartbeat interval, then choose event groups: **Tasks**,
**Needs you** (approvals, questions, plans, logins and usage limits), **Heartbeats**,
**Run status**, **Agent errors**, **Messages** and **Tool calls**. The secret can be replaced or
removed but never read back. **Delivery and payload** contains the timeout, attempt count and template.

**Save** applies settings immediately. They last until Tendyard restarts; with `--state-db`, they
survive a restart unless new webhook flags override them. **Send test event** sends `webhook.test`
to the saved URL and shows the response. **Turn off** clears the URL. Individual events selected
with `--webhook-events`, such as `task.completed` alone, remain listed even if they don't cover a
whole group. See [Webhooks](api.md#webhooks) for events and payloads.

When the webhook goes to a hub, the instance also sends it the chat's
[insights](hub.md#insights) every 5 minutes: counts of the features used and the errors shown, by
day, device and frame, never text. Without a hub the chat records nothing.

<a id="lineage"></a>

## Lineage shows what each subagent did

![The Lineage panel on a subagent: the task Claude Code gave it, a file it read, a command it ran and its answer](screenshots/lineage.png)

When Claude Code or Codex hands work to subagents, a button in the header shows how many
there are and how many still work. It opens the Lineage panel, which lists each subagent with its
task, kind, state and time. Choosing one shows what it did the way the transcript shows a task: its
thinking, tool calls and answer, updated while it works. The **Steps** button on the Agent (or
spawn_agent) tool call that started a subagent opens it directly. The steps come from the
subagents' own logs (Claude Code keeps them beside the session's log), so a session opened from the
Session tab shows its subagents too; a copy of a session starts without them. `GET /subagents`
lists the subagents, and `GET /subagents/{id}` returns one's task and messages.

A Claude Code subagent's state comes from its Agent tool call. Codex's spawn call returns before the
subagent finishes, so Tendyard reads its state from the subagent's log. Codex encrypts the task it gives a
subagent; the panel labels the subagent with its task name and nickname.

<a id="shell-terminal"></a>

## The terminal runs shell commands in the agent’s directory

![The shell terminal: git status and git log in the agent's working directory, and the key bar](screenshots/terminal.png)

The terminal button (or `/terminal`) opens a shell in the agent's working directory, for
logins and quick commands. It is a real terminal sized to the window. Everyone who opens it shares
the same shell, which keeps running while nobody watches. The key bar sends the keys a phone
keyboard lacks: arrows, Enter, Esc, Tab, Shift+Tab, Ctrl+C, a shell's Ctrl+R, Ctrl+A, Ctrl+E, Ctrl+U
and Ctrl+W, Home, End, Page up and Page down, / - | ~, Alt+↑ and Ctrl+L. Its **Ctrl** and **Alt**
buttons hold the modifier for the next key you type, for any other combination. Ctrl+D and Ctrl+Z
ask for a second press.

**Paste** (the clipboard icon on a phone) pastes the clipboard into the terminal, as Ctrl+V or
Cmd+V does on a desktop: a program that asks for bracketed paste gets the text as one paste, so a
shell runs nothing until you press Enter. It is there because a phone's long-press Paste seldom
reaches the terminal. Reading the clipboard takes a secure page (https or localhost) and, in a chat
the hub opens, the frame's permission, which the hub gives it. Where the browser can't read the
clipboard, as on a hub or chat opened over plain http on the LAN, or refuses to, Paste opens a field
to paste into with the system's own Paste, and counts its lines and characters. **Send** pastes the
text into the terminal and **Send and press Enter** runs it too; with several lines, each may run as
a command.

Web links in the terminal open on a click, even when they run over several lines, and the last link
a command printed (such as a login link) shows above the terminal, shortened, to open or copy with
one tap. Start Tendyard with `--terminal=false` to turn the terminal off.

The terminal talks to the server over one WebSocket, so a key costs a message each way rather than
a request. Behind a proxy that checks every request, such as a Coder workspace app, that is what
keeps typing quick. When the socket can't open (a proxy that doesn't pass
WebSockets), the terminal falls back to an event stream and a request per key for the rest of
the page's life.

![The terminal: git status, a link that shows above the terminal, and a held Ctrl clearing the screen](screenshots/demo-terminal.gif)

<a id="session-details-and-alerts"></a>

## Session details identify the agent and configure alerts

![The session details menu: status, agent, session, session ID with a copy button, version, activity, queue and tokens](screenshots/session-details.png)

Clicking the status in the header opens the session details: the status, agent, session name,
the agent's session ID (its first characters, with a copy button), Tendyard version, what
the agent is doing, the queue and the tokens in and out. Its menu downloads the conversation as
JSONL (as the Explorer's Session tab does), turns on browser notifications and a sound, shows the keyboard
shortcuts, and shows how to add this instance to a [hub](hub.md). (How full the context is and
the usage limits are in the composer's toolbar; see [Usage indicators](#context-and-usage-limits).)

While the tab is in the background, its icon shows an amber dot when the agent needs you, a blue dot
while it works and a green dot when a task finishes. With notifications on, the browser also shows
"*Agent* needs you" or "*Agent* finished" (on an https page only). With the sound on (**Play a
sound**), a chime plays while you look away from the page, rising when the agent needs you and
falling when it finishes; it works over plain http too. The hub's bell offers the same notifications and sound, and [push](hub.md#push) to a phone with the page closed. In a chat the hub opens, the hub chimes for
an agent that needs you, and the chat only when it finishes.

**Add to a Tendyard hub…** has the steps to copy: run a hub, join this machine to it, open it.
The hub address you type goes into the commands. When this instance already reports to a hub,
it says which.

![Adding this instance to a hub: the hub's address, and the commands to copy](screenshots/join-hub.png)

When a task ends while the chat is visible, or the chat becomes visible after one ended, the chat tells
the server you saw it (`POST /tasks/seen`), so a dashboard that watches many Tendyard instances, `agentapi
list` and other tabs stop showing the task as unread (see
[Watching many instances](api.md#watching-many-instances)).

The agent's warnings and errors (a turn that failed, a setting it ignores) show as notifications in
the corner that stay until you close them. A closed one stays closed after a reload, although the
server sends its recent ones again on every connection; a warning the agent repeats on every start
shows once per page. While two or more show, **Clear all** below them closes them all, as if
you had closed each one.

<a id="phones"></a>

## Phone layouts keep the conversation and decisions within reach

![The chat on a phone](screenshots/chat-mobile.png)

On a phone the transcript takes the full width and thinking folds into the task. The composer is
one row: the message box, `⋯` (attach, voice input and the agent's settings) and send, with stop
while the agent works, and ☆ in a chat the hub opens; it grows as the message wraps. The agent's mode, model, effort and usage take
a second row when you ask for it from `⋯`, when a slash command such as `/model` opens one of their
menus, or while the usage nears a limit. While a card asks for you, the card alone says so (the
status line above it is left to screen readers), and its options leave out the number keys. A
request card takes at most 60% of the screen and a title cut to two lines can be shown in full. The
file viewer takes the whole screen, and the terminal has the key bar.
While the keyboard is up, the page ends above it, so the composer and the key bar stay in view.

![A question card on a phone](screenshots/mobile-question.png)

![The terminal on a phone: the keyboard button, a command, and keys from the key bar](screenshots/demo-phone.gif)

<a id="the-hub"></a>

## The hub opens agents across machines in this chat

![The hub on a phone](screenshots/hub-phone.png)

A [hub](api.md#running-a-hub) (`agentapi hub serve`) serves this chat for every instance it
watches. Its list puts the machines you pin on top, then what needs you first by group or the latest
change first; By machine puts each machine's agents in one card, a tab each, in either order. Each state has a glyph of its own, and each row says what the agent waits for (the
approval's command, the question) or does; search and chips (state, agent) filter the list. On a desktop, an
overview counts each state and shows what needs you, works or finished since you looked. It totals the
spend, tokens and work time of the last 24 hours and 7 days, by group and by machine, and what went to each model provider. Picking an agent opens it in this chat
beside the list (or instead of it on a phone, with a back button), under one bar: the hub's, with
the chat's own buttons in it, and a button for each other agent of its machine, which opens it in
place. It opens through the hub, which sends the instance's token.

The gear opens the hub's settings, where you keep the favorite prompts that ☆ in the
[composer](#the-composer) inserts and the model providers the [model menu](#model-and-reasoning-effort)
offers.
`+` adds an instance by its URL and token. Each row's `⋯` menu pins its machine to the top, puts the instance in a group of your own (the list
then shows a folding header per group), mutes what it waits for until that changes, or forgets a
stopped or unreachable one. Rows and group headers show what the agents spent in the last 24 hours
(hover for 7 days), and rows how long they worked. Each row shows its Tendyard version, marked when
it is older than the hub's, and a card of the overview counts the versions. The [hub guide](hub.md) covers setup, groups
and every state in detail.

<a id="connection-and-caching"></a>

## Caching restores the transcript while streams reconnect

The chat follows the server's events and resumes from where it left off, so a reconnect only
fetches what changed. A stream that ends is opened again at once, without a notice. One that fails,
including an error page from a proxy in front of Tendyard, is tried again after 1 s, then up to
every 30 s; a bar says when, with **Reconnect now**. The server sends a heartbeat every 15 s, and a
stream silent for 45 s counts as lost even while the tab is in front (a phone that switched
networks). Going back online or back to the tab reconnects at once. The page title and the header show
the current task, the agent's status and the connection state. On reopening, the chat shows the IndexedDB-cached transcript immediately
(the latest 20 tasks, as a connection would; earlier ones load again when you scroll up), then fetches changes. The terminal reconnects the same way, its WebSocket included, and like the chat, a terminal whose
sign-in ended asks for the token again.

A chat nobody looks at lets go of its connections. Thirty seconds after its tab goes to the
background, or three seconds after the [hub](hub.md#open-an-instance-through-the-hubs-chat-proxy)
moves it out of sight behind another agent, it closes its event stream and the terminal's
connection and stops reading the cost and the other things it reads now and then; a quick switch
away and back keeps them. When it shows again it reconnects at once, without a notice, and gets
what changed meanwhile, as any reconnect does. Its notifications and chime above keep working: in
the hub, the hub's own stream tells the chat it shows what its agent does, so a task that finishes
in a second still alerts; on its own, a chat in a background tab reads the agent's status every 15
seconds, for its tab icon and title too, and counts the agent's turns, so a task that started and
finished between two reads still alerts once (one finished between two reads while another runs is
told when that one finishes).
