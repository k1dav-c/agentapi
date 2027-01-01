# Documentation screenshots

The documentation images show real Tendyard pages with simulated agent data; the `github-*.png`
views show real work on github.com. They support the [chat UI guide](../chat-ui.md) and [README](../../README.md).

- **Chat and instance monitoring:** `capture-docs.mjs` runs the real server with demo agents.
- **Issue dispatch and settings:** `capture-dispatch.mjs` combines real pages with fixed test data.
- **Organization statistics:** `capture-stats.mjs` runs a real collector with made-up people.
- **GitHub results:** the public demo repository supplies the issue, review and merged-PR views.

Chromium captured the views from Tendyard 6.1.0, built from source with `make build VERSION=6.1.0`
and serving the production chat UI and API. `capture-docs.mjs` captures the chat and the hub's list, Inbox, Tasks and Usage.
`capture-dispatch.mjs` captures Issues, an issue's chat, GitHub App setup, Activity, GitHub and
Providers settings, and the model menu with the hub's providers.

The `github-*.png` images show the public demo repository on github.com; their
capture setup is described below.

[scripts/capture-docs.mjs](../../scripts/capture-docs.mjs) starts its own servers on a small sample
project, `my-app` (a page with a stylesheet, a script, release notes in Markdown and as a two-page
PDF the script writes, two commits and uncommitted changes):

- the built-in `native-demo` agent, for the chat. The server is real: it streams the events, keeps
  the queue, opens and answers the requests, applies the settings, serves the files and diffs, and
  runs the shell terminal. The demo's replies, tool results, models, context and usage limits are
  simulated, so no paid agent runs;
- the same demo posing as Claude Code (`--type claude -- native-demo`), one directory above
  `my-app`, for the earlier sessions, a subagent and a file found below the working directory.
  Tendyard reads Claude Code's logs for it, which the script writes into a temporary home
  directory: three earlier sessions, and the log of the subagent the demo's Agent tool call starts.
  It has three accounts that `agentapi account add` made in that home directory: `default` and
  `work` with an empty credentials file standing in for a login, which is all Tendyard looks for,
  and `personal` without one. A turn on `work` stops on the demo's usage limit, so the model menu
  shows `work` limited until the limit resets;
- `agentapi hub serve` with nine `native-demo` instances that join it with `agentapi hub join` and a
  join code the script asks the hub for, which gives the machine a key of its own,
  posing as Claude Code, Codex, Pi and Antigravity CLI, for the hub: one asks for an approval, one asks questions,
  one needs a login, one hit its usage limit, one works, one finished a task, one is idle, one
  stopped and one was killed, so the hub can't reach it. Six are in two groups, and a machine
  with two others is pinned to the top. The one that asks questions can run a binary stamped with an older
  version (`AGENTAPI_OLDER_BINARY`), so that it shows as older than the hub: 6.0.0 beside the
  hub's 6.1.0 in the screenshots. That one and the one that hit its usage limit first get a task
  that makes the demo act out protocol drift (`drift`), for the Usage page's Protocol drift card, the
  rows' marks and the Session tab's note. The hub starts on a file that says how long each instance
  worked over the last week, as a hub that watched them would keep it, since a demo doesn't run
  for hours. A second, empty hub shows the guide for the first agents. The instances all run on
  one machine, so the hub's page gets them as if they ran on three, named `dev-1` to `dev-3`: the
  script renames each one's machine in the hub's events before the page reads them. The rows, the
  By machine views, the Usage page's cards and the switch of a machine's agents show these names.
  Hub settings → Machines names this machine `dev-1` too, beside three stand-ins the script adds
  through the hub's API: `dev-2` joins with a join code and signs a test event with its own key,
  `dev-3` signs one with the hub's shared secret, which the hub still accepts (deprecated), and
  `old-laptop` joins and is revoked. The empty hub has no shared secret. The join codes stay
  masked, as the page shows them.

  For Trends, the Claude Code logs the script writes for three of the instances go back six weeks,
  fewer calls at weekends and further back; the hub backfills the days before it ran from them
  (`GET /spend/history`), as it does for any instance. `dev-2` also stands in for a launcher that
  reports its machine's usage: the script posts its usage report (`POST /api/usage/report`, signed
  with `dev-2`'s own key) of two directories without a Tendyard instance, `infra-scripts` (Claude
  Code) and `research-notes` (Codex), priced from `lib/pricing/prices.json`, then the six weeks of
  days the hub asks for, and reports again every five minutes, as a launcher does. So Trends shows
  them outside Tendyard, the Spend and Tokens cards count `dev-2` with all its sessions, and
  Machines says when it reported. The Limits card's accounts are what no demo can live through:
  the hub's database starts with 14 days of samples of `demo@example.com`, the made-up account
  `native-demo` reports (its instances add today's), and two accounts no agent of the demo runs on,
  `team@example.com` (Claude Code, two agents on `dev-2` and `dev-3`, its 5-hour limit at 86%) and
  `ops@example.com` (Codex, last reported two days ago, so stale), which the script writes before
  the hub starts, as it writes the work time. The page names this machine `dev-1` in the accounts
  and the usage history too, each instance's machine as the rows name it.

  The Insights card shows 45 days that no demo lives through, made up from a seeded random walk
  (fewer at weekends and further back). The chat's and the instances' days come the way instances
  send them: the script posts an `insights.batch` per day for four stand-in instances on `dev-2`,
  one per agent type, signed with `dev-2`'s own key, each row a day, an event of the vocabulary and
  its counts (with the waits' buckets). The hub page's days can't come that way, as the hub counts
  the page's `POST /api/insights` on the day it comes, so the script writes them into the hub's
  database before it starts. Today's events are the ones the capture's own clicks send. A few
  features get none, for the card's unused ones.

  The Tasks page's cards are made up too, as the demo's own replies say little: the script writes
  them into the hub's database before it starts, and the page's list leaves out those the demo
  agents sent while it ran.

[scripts/capture-dispatch.mjs](../../scripts/capture-dispatch.mjs) runs a real `agentapi hub
serve` on a scratch home directory: it serves the page, signs the browser in, keeps the favorites
and two model providers, `gateway` (LiteLLM gateway, three models, a key) and `local` (Local vLLM,
one model), priced from an OpenRouter list the script writes as the hub's copy, and reads a GitHub
App the script writes (a key made on the spot, `acme-agents`, installed on the organization `acme`
with selected repositories and on a user, `dave`). The Usage page's Activity card reads the hub's own
`/api/activity`, from the usage history the script writes into the hub's database before the hub
starts: a year of work and spend, hour by hour, mostly on weekdays, more of it lately, with two
weeks off, shared between ten instances on `dev-1`, an agent in a project each, and the dispatch's
issues, pull requests and merges by day, which the year in review (`/api/wrapped`) adds up by agent
and project. At the end, the script disconnects
the app so `/github/connect` shows the setup page. Machine, agent and GitHub responses are supplied
as fixed test data: the hub's stream gives it the script's agents and its board of three
machines (`pve-dev` and `mac-mini` online, `gpu-box` offline) and the issues and jobs of
`acme/web`, `acme/api` and `acme/infra`; Playwright answers the calls that would go to GitHub and
refuses any other address off the machine; the page's clock is fixed. For the model menu, an
`agentapi server` joins the hub and runs a small stand-in for Claude Code that the script writes;
for Check connection, a fake OpenAI-compatible endpoint lists six models. The hub has no shared
secret: that server's machine joins with a join code the script asks the hub for. For
`dispatch-chat.png`, another `agentapi server` runs `native-demo` posing as Claude Code under the name and instance ID a
launcher gives the job of `acme/web#12`, joins the hub, and gets the review prompt the dispatch
sends, rendered as `lib/dispatch/prompts.go` renders it (the review fenced between `BEGIN-` and
`END-` markers); the list shows the hub's own row for it among the script's, and that page's clock
is the real one, as the conversation's times are.

The `github-*.png` views are of github.com, signed out, at 1280 pixels wide: the issue and pull
request of [k1dav-c/agentapi-demo](https://github.com/k1dav-c/agentapi-demo), a public repository
kept for them. A real hub dispatched the issue to Claude Code on a real machine; the review, the
`/agent` comment, the approval and the merge are a person's. That repository has no dispatch
workflow (a public repository shouldn't run jobs on self-hosted runners), so the pull request's
events reached the hub as the workflow sends them, through `POST /api/dispatch` with the hub's
dispatch token. The reviewer's GitHub name and pictures, and the machine's name, which has
a person's account in it, are blurred. They predate 5.7.0, so the hub's
comments and its app there still say agentapi.

<a id="gallery"></a>

## The gallery records each captured view and animation

Desktop views are 1440 × 1000 (or a part of one), phone views 390 × 844, all in the light theme at a
device scale factor of 1.

| Screenshot | What it shows |
| --- | --- |
| [chat-desktop.png](chat-desktop.png) | The window: two finished tasks with prompts, tool calls and thinking notes, and the composer |
| [tool-call.png](tool-call.png) | An expanded tool call with its input and result |
| [task-menu.png](task-menu.png) | A task's ⋯ menu: Preview Markdown, Copy task and output, Export Markdown |
| [task-preview.png](task-preview.png) | The Markdown preview of a task |
| [search.png](search.png) | Searching the transcript, with highlighted and counted matches |
| [session-details.png](session-details.png) | The session details menu opened from the status, with the agent's session ID |
| [keyboard-shortcuts.png](keyboard-shortcuts.png) | The keyboard shortcuts |
| [join-hub.png](join-hub.png) | Add to a Tendyard hub: the hub's address and the commands to copy |
| [permission-mode.png](permission-mode.png) | The permission mode menu |
| [model-settings.png](model-settings.png) | The model and reasoning effort menu |
| [model-providers.png](model-providers.png) | Claude Code's model menu: its own models, then those of the hub's two providers, LiteLLM gateway and Local vLLM, marked **hub** |
| [context-usage.png](context-usage.png) | The context window and the usage limits |
| [slash-commands.png](slash-commands.png) | The slash commands |
| [attachments.png](attachments.png) | An image attached in the composer |
| [explorer-index.png](explorer-index.png) | The Explorer's Index tab, each task with its state |
| [explorer-links.png](explorer-links.png) | The Explorer's Links tab |
| [explorer-changes.png](explorer-changes.png) | The Explorer's Changes tab: the uncommitted changes and a commit message `native-demo` drafted |
| [explorer-session.png](explorer-session.png) | The Explorer's Session tab asking for a second click to restart |
| [session-drift.png](session-drift.png) | The Session tab of an agent whose CLI sent what this Tendyard doesn't understand: the note under the version, opened to its keys |
| [file-viewer.png](file-viewer.png) | The file viewer's File tab on `index.html` |
| [file-preview.png](file-preview.png) | The preview of `index.html` |
| [file-markdown.png](file-markdown.png) | The preview of a Markdown file |
| [file-mermaid.png](file-mermaid.png) | The preview of a Mermaid file, `docs/flow.mmd` |
| [mermaid-preview.png](mermaid-preview.png) | A message's mermaid block opened in its preview, fitted to the window |
| [file-diff.png](file-diff.png) | The uncommitted changes to `README.md` |
| [file-pdf.png](file-pdf.png) | The preview of a PDF, `docs/release-1.1.0.pdf`, zoomed out to show its first page |
| [file-notes.png](file-notes.png) | Notes on the changes to `README.md`: one saved on line 3, one being written on lines 20-22, and the notes panel |
| [notes-dock.png](notes-dock.png) | The card above the composer while two notes wait, with Review and Send notes |
| [account-menu.png](account-menu.png) | Claude Code's model menu with its Account section: `default` chosen, `personal` not signed in and `work` limited until its usage limit resets |
| [terminal.png](terminal.png) | The shell terminal and its key bar |
| [chat-mobile.png](chat-mobile.png) | The chat on a phone |
| [native-approval.png](native-approval.png) | An approval card |
| [native-question.png](native-question.png) | A question card |
| [mobile-question.png](mobile-question.png) | A question card on a phone |
| [native-plan.png](native-plan.png) | A plan card |
| [queue-steer.png](queue-steer.png) | Queued tasks during a long turn, and the send menu |
| [limit-card.png](limit-card.png) | A task stopped on a usage limit (Limit reached), with a task held in the queue |
| [retry-card.png](retry-card.png) | A task the API's gateway failed with a 502, the card counting down to the first of three retries, with a task held in the queue |
| [cold-cache.png](cold-cache.png) | The note that the prompt cache expired, with Compact |
| [explorer-webhook.png](explorer-webhook.png) | The Explorer's Webhook tab, filled in: the receiver URL, event groups, signing secret, instance ID, heartbeat and public URL |
| [explorer-sessions.png](explorer-sessions.png) | The Explorer's Session tab with what the sessions cost and Claude Code's earlier sessions |
| [task-cost.png](task-cost.png) | A task's time rail: its start time, duration and cost |
| [lineage.png](lineage.png) | The Lineage panel on a subagent |
| [file-find.png](file-find.png) | The file viewer on a file found below the working directory |
| [login-card.png](login-card.png) | A login card |
| [hub-desktop.png](hub-desktop.png) | The hub's Inbox beside the list: the row of pages, how many need you, the box to hand out a task, an account at its limit, then what needs you |
| [hub-desktop-dark.png](hub-desktop-dark.png) | The same Inbox in the dark theme |
| [appearance.png](appearance.png) | The Appearance menu: the theme and the background |
| [hub-usage.png](hub-usage.png) | The hub's Usage page: the Limits card, then Spend |
| [hub-assign.png](hub-assign.png) | The Inbox's box with a task typed in that names the git repository `acme/release-tools`: the agent that has it, what it was last on, its permission mode, and where the repository is |
| [hub-instance.png](hub-instance.png) | An agent open beside the list, its approval ready to answer, with its machine's agents in the bar |
| [composer-favorites.png](composer-favorites.png) | An idle agent open from the hub, the composer's ☆ menu of favorites over a draft |
| [hub-empty.png](hub-empty.png) | The guide an empty hub shows: the hub's address, the join command and a prompt for an agent on the machine, the join code masked |
| [hub-sign-in.png](hub-sign-in.png) | Signing in to the hub, beside its picture of agents in their states |
| [hub-push.png](hub-push.png) | The bell's menu with push on this device: Notifications and Sound, then Push to this device, Send a test and Push settings… |
| [hub-settings-push.png](hub-settings-push.png) | Hub settings at its Push tab: this device getting finished tasks, following the pinned agents and Client work, with quiet hours, and Sign out of this browser |
| [hub-list.png](hub-list.png) | The hub's list: a pinned machine with its two agents, then two groups and Ungrouped, with every state's creature: approval, question, login, usage limit, working, finished, idle, unreachable, stopped; and the mark of one older than the hub |
| [hub-add.png](hub-add.png) | The Add dialog: joining a machine (the hub's address, updates from the hub, the command with a join code and a prompt for an agent, the code masked), or adding an instance by its URL and token |
| [hub-settings-favorites.png](hub-settings-favorites.png) | Hub settings at its Favorites tab: the favorites, each with its buttons to move, edit and delete it |
| [hub-settings-providers.png](hub-settings-providers.png) | Hub settings at its Providers tab: two providers, each with its monogram, ID and endpoint, its models, whether it has a key, its usage and its health over the last hour; one with its models' prices from OpenRouter open |
| [hub-settings-provider-check.png](hub-settings-provider-check.png) | A new provider's editor after Check connection: reached in about 180 ms with six models, two of them picked to offer |
| [hub-settings-machines.png](hub-settings-machines.png) | Hub settings at its Machines tab: that the hub still accepts its shared secret, which one machine uses; two machines with keys of their own, one of which reported its usage, one on the shared secret and one revoked, each with Join code and Revoke…, and New join code |
| [hub-settings-github.png](hub-settings-github.png) | Hub settings at its GitHub tab: the hub's GitHub App, the accounts it is installed on with their repositories, and Choose repositories, App settings on GitHub, Reconnect and Disconnect |
| [hub-settings-insights.png](hub-settings-insights.png) | Hub settings at its Insights tab: what the insights keep, what they never keep and where, with the Keep insights switch on |
| [hub-settings-organization.png](hub-settings-organization.png) | Hub settings at its Organization tab, a link looked up: who would get the numbers and under which name, what is sent and what never is, and yesterday's numbers as they would be sent |
| [stats.png](stats.png) | The collector's page over 30 days: the totals, the cost each day and the features by how many people used them |
| [hub-settings-accounts.png](hub-settings-accounts.png) | Hub settings at its Accounts tab: a Claude Code login token two machines took and a Codex one, with when they expire |
| [hub-settings-tasks.png](hub-settings-tasks.png) | Hub settings at its Tasks tab: what a task card keeps, where, what deleting one leaves, with the Keep task cards switch on and Let agents look tasks up off |
| [hub-tasks.png](hub-tasks.png) | The hub's Tasks page: a card for each task of the last days with its reply, agent, machine, time and review, and one open beside the list with its reply, cost and what happened to it |
| [hub-recent.png](hub-recent.png) | The hub's list by the agents' latest changes: the pinned machine, then one list without group headers, the most recent first, and each row's group where it has room |
| [hub-machines.png](hub-machines.png) | The hub's list By machine in the groups: the pinned machine, then each group with a card per machine: the machine with its version and spend once, a tab per agent with its state's dot, and the picked agent below, one older than the hub |
| [hub-machines-recent.png](hub-machines-recent.png) | The hub's list By machine in the recent order: the pinned machine, then a card per machine without group headers, the machine of the latest change first, each with the age of that change and the agent that changed last |
| [hub-wrapped.png](hub-wrapped.png) | The year in review the Activity card opens: a year of the dispatch hub's seeded work, broken down by agent and project, with the dispatch's issues and pull requests |
| [hub-agent-filter.png](hub-agent-filter.png) | The hub's list filtered by agent and state: Claude Code and Codex, those that need you |
| [hub-phone.png](hub-phone.png) | The hub's list on a phone, the Agents page: the pinned machine, then the groups, with the bar of pages at the bottom |
| [hub-phone-inbox.png](hub-phone-inbox.png) | The Inbox on a phone: the box to hand out a task, then what needs you, a request with its buttons first, and the bar of pages at the bottom |
| [hub-phone-menu.png](hub-phone-menu.png) | A row's menu on a phone: Pin to top, its group, a new one, and Forget |
| [hub-muted.png](hub-muted.png) | The list on a phone with an agent's login wait muted |
| [hub-limits.png](hub-limits.png) | The Usage page's Limits card: three subscription accounts, the closest to a limit first, one opened to its limits' lines over the last 14 days, and a stale one dimmed |
| [hub-spend.png](hub-spend.png) | The Usage page's Spend card: the last 24 hours and 7 days, how many agents report spend and how many spent this week, the agents that spent the most with their machines, and each machine, `dev-2` with all its sessions |
| [hub-tokens.png](hub-tokens.png) | The Usage page's Tokens card: the last 24 hours and 7 days, how many agents report tokens and how many used some this week, by kind, the agents that used the most, each group and each machine, `dev-2` with all its sessions |
| [hub-work.png](hub-work.png) | The Usage page's Work time card: the last 24 hours and 7 days, the agents that worked the most, each group and each machine |
| [hub-activity.png](hub-activity.png) | The Usage page's Activity card: each day of the last year shaded by work time, a day's tooltip with its work time, tokens and spend |
| [hub-trends.png](hub-trends.png) | The Usage page's Trends card: each day's cost over 30 days stacked by agent, two directories outside Tendyard among them, a day's tooltip, the legend and the year's heatmap |
| [hub-trends-dark.png](hub-trends-dark.png) | The same Trends card in the dark theme |
| [hub-drift.png](hub-drift.png) | The Usage page's Protocol drift card: by agent and CLI version, what the CLIs sent that this Tendyard doesn't understand, which agents see it and how often |
| [hub-insights.png](hub-insights.png) | The Usage page's Insights card over 30 days: the most used features of the chat and the hub's page split by phone and desktop, the ones nobody used, how the dialogs ended, how long approvals, questions and plans waited by the device that answered, the top errors and the agents' friction |
| [hub-versions.png](hub-versions.png) | The Usage page's Versions card: how many agents run each instance version, on which machines, and how to update the older ones |
| [hub-phone-chat.png](hub-phone-chat.png) | An instance open from the hub on a phone, with the way back to the list and its machine's agents |

The GIFs use a 1100 × 720 window, or 390 × 844 for the phone view. A blue dot marks the pointer and
clicks because headless Chromium draws no pointer. Frames store only changed pixels to keep files
small.

| GIF | What it shows |
| --- | --- |
| [demo-task.gif](demo-task.gif) | Sending a task: the agent thinks, runs a tool and replies |
| [demo-approval.gif](demo-approval.gif) | An approval card, answered with Allow |
| [demo-question.gif](demo-question.gif) | Three questions answered step by step |
| [demo-queue.gif](demo-queue.gif) | A task queued and another steered into a long turn, then Stop |
| [demo-settings.gif](demo-settings.gif) | The permission mode, the model and effort, and the context |
| [demo-files.gif](demo-files.gif) | A file, its preview, and a diff |
| [demo-terminal.gif](demo-terminal.gif) | The shell terminal: a command, a link above it, and a held Ctrl |
| [demo-phone.gif](demo-phone.gif) | The terminal on a phone, typed with the key bar |
| [demo-hub.gif](demo-hub.gif) | On a phone: opening the instance that needs you, allowing its command, and back to the list where it no longer does |
| [dispatch-issues.png](dispatch-issues.png) | The hub's Issues page: the stages, the machines, and the issues by section, what needs you first |
| [dispatch-assign.png](dispatch-assign.png) | Assign's menu: each agent's machines that can take the issue, and those that can't, with why |
| [dispatch-repos.png](dispatch-repos.png) | The repository menu: the 20 most recent, or any one, found by its name |
| [dispatch-detail.png](dispatch-detail.png) | An issue's detail beside the board: an agent switch under way, its spend, runs, agent time, elapsed time and tokens, its description, its runs and a comment from GitHub |
| [dispatch-clear.png](dispatch-clear.png) | Clear asks first: the ended jobs of the Done section it forgets |
| [dispatch-review.png](dispatch-review.png) | The detail of an issue in review: a review and a message from the hub in its timeline |
| [dispatch-failed.png](dispatch-failed.png) | A job whose Tendyard exited 6 times in 30 minutes: why, its log, and Retry |
| [dispatch-confirm-stop.png](dispatch-confirm-stop.png) | Stop asks first: the worktree and the branch are deleted |
| [dispatch-confirm-switch.png](dispatch-confirm-switch.png) | Switch asks first: Codex takes over on the same branch |
| [dispatch-new-issue.png](dispatch-new-issue.png) | New issue: open an issue and assign it to an agent |
| [dispatch-list.png](dispatch-list.png) | The list: the agents of issues, each with its issue's stage and pull request; the badge on ◎ |
| [dispatch-phone.png](dispatch-phone.png) | Issues on a phone |
| [dispatch-phone-detail.png](dispatch-phone-detail.png) | An issue's detail on a phone |
| [dispatch-chat.png](dispatch-chat.png) | Open chat on an issue's job: the review that came in from GitHub, fenced as the user's content |
| [dispatch-no-github.png](dispatch-no-github.png) | Issues before GitHub is connected: Connect GitHub, and start an issue by its reference |
| [dispatch-github-connect.png](dispatch-github-connect.png) | `/github/connect`, the hub's page that creates its GitHub App |
| [github-issue.png](github-issue.png) | On github.com: the issue, and the hub's comment that Claude Code started on a machine |
| [github-pr-review.png](github-pr-review.png) | On github.com: a review asking for a change and an `/agent` comment, each answered by the agent with a push and a summary |
| [github-pr-cost.png](github-pr-cost.png) | On github.com: the merge, the cost summary the hub posted, and the branch it deleted |

The login card names the host and user to log in as; the script shows `dev-machine` and `dev` in
their place. The servers get a clean environment (no tokens or workspace links of the shell that
runs the script) and a neutral shell prompt.

<a id="overview-video"></a>

## The overview video shows the product in about a minute and a half

[docs/videos/](../videos/) holds a 1920 × 1080 video at 30 frames a second, once with English
captions ([tendyard-overview.mp4](../videos/tendyard-overview.mp4)) and once with Traditional
Chinese ones ([tendyard-overview.zh-TW.mp4](../videos/tendyard-overview.zh-TW.mp4)). It follows the
README: the hub, Issues, the chat (a task, an approval, the files), the hub on a phone, the queue,
a usage limit and the API.

[scripts/capture-video.mjs](../../scripts/capture-video.mjs) starts the servers `capture-docs.mjs`
starts, from the code both share in [scripts/capture-common.mjs](../../scripts/capture-common.mjs):
the chat's `native-demo` posing as Claude Code on the sample project, and the hub with its nine
instances. It records the live scenes from Chromium's screencast, a frame each time the page
changes: desktop scenes in a 1440 × 810 window shown at 1600 × 900, phone scenes at 390 × 844 shown
at 468 × 1013. The queue, files and approval scenes play up to 1.6 times faster. The Issues and
usage limit scenes are `dispatch-issues.png`, `dispatch-detail.png`, `github-pr-review.png` and
`limit-card.png` from this directory. Chromium draws the slides around them (the window bar, the
phone's bezel, the captions, the title, API and end cards), so both languages get the same footage,
and ffmpeg puts each scene on its slide, fades it in and out, and joins them.
[capture.json](../videos/capture.json) records the binary version, browser, ffmpeg, length and
scenes.

<a id="capture-again"></a>

## Rebuild and run the scripts to reproduce the captures

1. Get the binary to show. Either download a release binary, or build one with the production chat
   assets (`make build` needs Go, Bun and the chat's dependencies; it stamps the version from the
   latest tag):

   ```bash
   make build
   ```

2. Install the automation packages outside the repository: Playwright, and gifenc and pngjs to
   write the GIFs:

   ```bash
   npm install --prefix /tmp/agentapi-docs-browser --no-package-lock --no-audit --no-fund \
     playwright-core@1.63.0 gifenc@1.0.3 pngjs@7.0.0
   ```

   Version 1.63.0 supports the Playwright APIs the script uses; its Chromium build is the browser
   recorded in [capture.json](capture.json).

3. Run the script from the repository root. It needs Node.js 18 or later, git and bash, and
   thirteen free ports (3311 to 3323 unless you set `AGENTAPI_SCREENSHOT_PORT` to the first of
   thirteen others):

   ```bash
   export AGENTAPI_PLAYWRIGHT_MODULE=/tmp/agentapi-docs-browser/node_modules/playwright-core/index.mjs
   export AGENTAPI_BINARY=out/agentapi        # the default; or a downloaded release binary
   export AGENTAPI_OLDER_BINARY=/tmp/agentapi-6.0.0  # optional: one hub instance runs it
   export CHROMIUM_PATH=/absolute/path/to/chromium   # optional: Playwright's own Chromium otherwise
   node scripts/capture-docs.mjs
   ```

   For the older binary, build the same source stamped with an earlier version:
   `go build -ldflags "-X github.com/coder/agentapi/internal/version.Version=6.0.0" -o /tmp/agentapi-6.0.0 main.go`.

4. Run the second script for the Issues page and its chat, `/github/connect`, the Activity card,
   the GitHub and Providers settings and the model menu. It needs four free ports (3400 to 3403
   unless you set `AGENTAPI_DISPATCH_PORT` to the first of four others), and takes about two
   minutes:

   ```bash
   node scripts/capture-dispatch.mjs
   ```

5. Run the third script for the [organization's statistics](../stats.md) and the settings' Organization
   tab. It needs two free ports (3410 and 3411 unless you set `AGENTAPI_STATS_PORT` to the first of
   two others), and takes a few seconds. Its people and their four weeks of numbers are made up, sent as
   hubs send them; the Organization tab shows a fixed answer to the link:

   ```bash
   node scripts/capture-stats.mjs
   ```

6. Record the overview video after the screenshots it shows. It needs ffmpeg with libx264 (set
   `FFMPEG` to its path if it isn't on `PATH`), a font with Traditional Chinese (the slides ask for
   Noto Sans TC), and eleven free ports (3330 to 3340 unless you set `AGENTAPI_VIDEO_PORT` to the
   first of eleven others). It takes about two minutes; `AGENTAPI_VIDEO_KEEP=1` keeps the recorded
   frames and slides in the temporary directory:

   ```bash
   node scripts/capture-video.mjs
   ```

The script creates a temporary sample project and home directory, then starts its servers on
127.0.0.1. It captures every view and GIF and writes [capture.json](capture.json) with the binary
version, browser, capture time, viewports and images. It stops the servers and removes temporary
files even if a step fails. The run takes about 25 minutes; a chat error fails it.

The binary's version shows in the chat's header. To show the version a merge will release, build
with it: `make build VERSION=6.1.0`.

Review the new images before updating the [chat UI guide](../chat-ui.md), its
[Traditional Chinese translation](../chat-ui.zh-TW.md) and the READMEs.
