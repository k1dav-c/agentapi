# An organization's statistics

English | [繁體中文](stats.zh-TW.md)

Tendyard is a personal tool: each person runs their own hub. An organization that wants to know how
its people use Tendyard runs a collector, `agentapi stats serve`, and gives each person a link. A
person who pastes it in their hub sees what would be reported, and turns it on. From then on their
hub reports numbers once a day.

![The collector's page over 30 days: the active people, the cost, the tasks and the hours the agents worked, the cost each day, and the features by how many people used them](screenshots/stats.png)

The collector never reaches a hub: it knows no hub's address, and its token opens no hub.

## Run the collector

On a machine every hub can reach:

```bash
export AGENTAPI_STATS_TOKEN="$(openssl rand -hex 32)"
agentapi stats serve --organization "Acme"
```

Open `http://<machine>:3291/` and sign in with the token. The sign-in lasts 30 days.

Put it behind HTTPS (a reverse proxy that sets `X-Forwarded-Proto: https`) unless the hubs reach it
over a VPN. Over plain HTTP others on the way can read the numbers and a person's key, and the hub
says so before it reports. A hub can't pass a sign-in page such as a Coder workspace app's or an SSO
proxy's: leave at least `/api/report` out of it.

| Flag | Default | |
| --- | --- | --- |
| `--organization` | `AGENTAPI_STATS_ORGANIZATION` | The organization's name, which people see before they turn reporting on. Required |
| `--token` | `AGENTAPI_STATS_TOKEN` | What a browser signs in with to see the figures and manage the people. Required |
| `--port`, `--bind` | `3291`, all interfaces | Where it listens |
| `--database` | `~/.agentapi/stats/stats.db` | Its SQLite database. Back it up with the collector stopped |
| `--keep-days` | `400` | How many days of figures to keep, at least 90 |
| `--allowed-hosts` | any name | The names browsers open it by, besides IP addresses and localhost |
| `--log-level` | `AGENTAPI_STATS_LOG_LEVEL`, else `info` | The least important level to log |

## Add people

1. Tell people first: what is collected (the [list below](#what-a-hub-reports)), who sees it and what
   it is for.
2. Type a person's name under **People** and press **Add**. Their link shows once; give it to them
   alone. The collector keeps only a hash of the key in it.
3. They paste it in their hub ([Turn reporting on](#turn-reporting-on)). Until then they show as **not
   reporting**.

Open a person's row for **New link** (the one before stops working; the figures stay), **Rename**, and
**Remove…**, which erases everything they reported.

## Turn reporting on

In your own hub, open **Hub settings** → **Organization**, paste the link and press **Look first**. The hub
asks the collector whose link it is, which sends nothing of yours, then shows:

- the organization, its address and the name your figures go under;
- what is sent, and what never is;
- yesterday's numbers, in exactly the form they would be sent.

![Hub settings at its Organization tab: who would get the numbers and under which name, what is sent and what never is, yesterday's numbers as they would be sent, and the button that turns it on](screenshots/hub-settings-organization.png)

**Report to …** turns it on. It starts with that day; nothing from before is sent. A day goes once it is
over, in UTC, and the two days before it again, because a machine that was away reports late. While the
collector can't be reached the hub tries again every half hour, shows why, and then sends the days it
missed, up to 31 of them.

**Stop** ends it; the organization keeps what it has. **Stop and erase what was sent** has the
collector erase your days first. If that fails the hub says so and keeps reporting, so you can try
again or stop without erasing.

## What a hub reports

Each day is a set of counts:

| | Figures | By |
| --- | --- | --- |
| Usage | Cost at API list prices, and input, output and cached tokens | Agent type and model |
| Work | How long the agents worked | Agent type |
| Tasks | How many ended done, failed or at a usage limit, and how many were handed out from the hub | Agent type |
| Features | How often each event of the [insights](hub.md#insights) happened | Event, phone or desktop, result |

It never has questions or answers, projects, repositories, files, machines' names, accounts, email
addresses or keys. Models are named only when they are one of the agents' makers' (Claude, GPT, Gemini);
any other is `other`, since a model of your own provider may be named after a company or a project. An
agent type Tendyard doesn't know is `custom`.

The collector enforces this on its side too: it refuses a report with a field it doesn't know, and drops
a name that isn't on its lists. [`lib/orgstats`](../lib/orgstats/) is the whole contract.

With the hub's [insights](hub.md#insights) off there are no features to report, and with its
[task cards](hub.md#tasks) off no tasks.

## Read the figures

The page shows the last 7, 30 or 90 days:

- the active people, the cost, the tasks and how long the agents worked, and the cost each day;
- **What people use**: each feature with how many of the active people used it and how often, and the
  features nobody used;
- the agents and the models;
- the people, by name, each with the days they were active, their tasks, work, tokens and cost. Open a row
  for their agents, models and most used features.

Cost is what the tokens would cost at API list prices, not a bill: a subscription costs the same
however much it is used. High figures say how much an agent ran, not how good the work was.

**CSV** downloads every row of the range.

## The API

All bodies are JSON. The page's routes need its sign-in; `/api/report` takes a person's key as the bearer
token, and nothing else does.

| Route | |
| --- | --- |
| `GET /api/report` | Whose key it is: `{"organization", "person"}` |
| `PUT /api/report` | `{"version": 1, "days": […]}`, at most 31 days, each in place of what the collector had of it. 204 |
| `DELETE /api/report` | Erases what the person reported. 204 |
| `GET /api/session`, `POST` `{"token"}`, `DELETE` | Whether the browser is signed in, sign in, sign out. Ten wrong tokens or keys from an address within 10 minutes lock it out until the first is 10 minutes old (429) |
| `GET /api/stats?range=&format=` | The figures of `7d`, `30d` (the default) or `90d`; `format=csv` has every row |
| `POST /api/people` | `{"name"}` adds a person and answers their key, once: `{"id", "name", "key"}` |
| `PATCH /api/people/{id}`, `DELETE` | Rename a person (`{"name"}`), or remove them with their figures |
| `POST /api/people/{id}/key` | A new key; the one before stops working |
