/**
 * Captures the documentation screenshots of the hub's Issues page (an issue, a comment, and one
 * handed to an agent), the page that creates the hub's GitHub App, the Usage page's Work card,
 * the hub's GitHub and Providers settings, and the chat's model menu with the hub's providers, in
 * docs/screenshots/. See docs/screenshots/README.md.
 *
 * The hub is a real `agentapi hub serve` on a scratch home directory: it serves the page, signs the
 * browser in, keeps the favorites and the model providers (put through its API, priced from an
 * OpenRouter list the script writes as the hub's copy), has a GitHub App the script writes into its
 * database (a key made here, installed on `acme` and on `dave`), answers the Usage page's Work
 * card and the year in review from a year of work the script writes into its usage history
 * (hub.db), and at the end forgets the app (Disconnect) to serve /github/connect as a hub without
 * one. What would need machines, agents and GitHub is fixed data, fed to the page:
 *
 * - the hub's stream: the page's EventSource gets the script's instances (the list's rows) in
 *   place of the hub's;
 * - the calls that go to GitHub (`/api/github/repos`, `/api/github/issues`, `/api/github/comments`),
 *   the agents' clones and settings, the task of an issue and the accounts' pictures are answered by
 *   Playwright routes; any other address off this machine is refused;
 * - the page's clock is fixed (today at 14:30 UTC, or AGENTAPI_CAPTURE_TIME), so ages and times of
 *   day are the same from run to run.
 *
 * For the model menu, an `agentapi server` joins the hub and runs a small Claude Code stand-in the
 * script writes (it answers the control protocol with Claude Code's models), so the menu lists the
 * hub's providers. For Check connection, a fake OpenAI-compatible endpoint lists six models.
 *
 * Environment: AGENTAPI_PLAYWRIGHT_MODULE (playwright-core's index.mjs), AGENTAPI_BINARY (default
 * out/agentapi), AGENTAPI_HUB_CAPTURE_PORT (the first of three free ports, default 3400),
 * CHROMIUM_PATH (optional), AGENTAPI_CAPTURE_TIME (optional, an ISO time for the page's clock).
 */
import path from 'node:path';
import os from 'node:os';
import net from 'node:net';
import http from 'node:http';
import {spawn, execFileSync} from 'node:child_process';
import {generateKeyPairSync} from 'node:crypto';
import {mkdtemp, mkdir, writeFile, rm, chmod} from 'node:fs/promises';
import {fileURLToPath, pathToFileURL} from 'node:url';

const moduleName = process.env.AGENTAPI_PLAYWRIGHT_MODULE;
if (!moduleName) {
  console.error('Set AGENTAPI_PLAYWRIGHT_MODULE to the path of playwright-core\'s index.mjs; see docs/screenshots/README.md.');
  process.exit(1);
}
const {chromium} = await import(path.isAbsolute(moduleName) ? pathToFileURL(moduleName).href : moduleName);
const repo = fileURLToPath(new URL('..', import.meta.url));
const binary = path.resolve(process.env.AGENTAPI_BINARY || path.join(repo, 'out', 'agentapi'));
const port = Number(process.env.AGENTAPI_HUB_CAPTURE_PORT || 3400);
const hubPort = port;
const providerPort = port + 1;
const chatPort = port + 2;
const output = path.join(repo, 'docs', 'screenshots');
const images = [];

// The page's clock: today at 14:30 UTC, unless set. The times of day the page shows stay the same
// from run to run; the hub's own clock (its copy of OpenRouter's prices) stays within a day of it.
const now = process.env.AGENTAPI_CAPTURE_TIME
  ? new Date(process.env.AGENTAPI_CAPTURE_TIME)
  : new Date(`${new Date().toISOString().slice(0, 10)}T14:30:00Z`);
if (Number.isNaN(now.getTime())) throw new Error('AGENTAPI_CAPTURE_TIME is not a time');
// at is the time minutes before the page's now.
const at = minutes => new Date(now.getTime() - minutes * 60_000).toISOString();
const hours = h => h * 60;

const hubToken = 'docs-token';

// ---------------------------------------------------------------------------------------------
// GitHub: the repositories the app is on, the latest pushed first, and their open issues.

const acmeRepos = ['web', 'api', 'infra', 'design-system', 'mobile', 'billing', 'search', 'auth', 'docs', 'analytics',
  'payments', 'notifications', 'gateway', 'cli', 'terraform', 'helm-charts', 'status-page', 'email-templates',
  'feature-flags', 'load-tests', 'onboarding', 'admin', 'sdk-js', 'sdk-go'];
const daveRepos = ['notes', 'dotfiles', 'homelab'];
const githubRepos = [
  ...acmeRepos.slice(0, 18).map(name => `acme/${name}`),
  'dave/notes',
  ...acmeRepos.slice(18).map(name => `acme/${name}`),
  'dave/dotfiles', 'dave/homelab',
].map((fullName, i) => ({
  full_name: fullName,
  html_url: `https://github.com/${fullName}`,
  default_branch: 'main',
  private: !fullName.startsWith('dave/'),
  pushed_at: at(40 + i * 170),
  updated_at: at(40 + i * 170),
}));

const issue = (repoName, number, title, labels, body, opened, comments = 0, author = 'dave') => ({
  number, title, body, state: 'open', comments, created_at: at(opened),
  html_url: `https://github.com/${repoName}/issues/${number}`,
  labels: labels.map(name => ({name})),
  user: {login: author},
});
const githubIssues = {
  'acme/web': [
    issue('acme/web', 23, 'Flaky e2e: checkout times out on CI', ['bug', 'ci'], 'The checkout spec times out about one run in five on CI, never locally.', hours(3), 2),
    issue('acme/web', 22, 'Add a keyboard shortcut to toggle the sidebar', ['enhancement'], 'Something like ⌘\\, as in the editor.', hours(20)),
    issue('acme/web', 18, 'Dark mode: chart tooltips are unreadable', ['bug'], ['The tooltips of the charts are grey on grey in the dark theme, so the numbers can\'t be read.', '', '**Where:** every chart on the *Reports* page, in Chrome and Safari.', '', '- [ ] The text has a contrast of 4.5:1 at least', '- [ ] The light theme stays as it is'].join('\n'), hours(30), 2, 'mira'),
    issue('acme/web', 15, 'Settings: autosave drafts while typing', ['enhancement'], 'Drafts of the settings are lost when the tab closes. Save them as the user types.', hours(75)),
    issue('acme/web', 12, '登入後重新導向會無限循環', ['bug'], '登入後如果網址帶著 ?next=/login，會一直重新導向回登入頁。', hours(120), 1, 'mira'),
  ],
  'acme/api': [
    issue('acme/api', 11, 'Rate-limit the webhook endpoint', ['security'], 'POST /webhooks takes any number of calls; limit it per source.', hours(9)),
    issue('acme/api', 9, '升級到 Go 1.24', ['chore'], '升級 go.mod 與 CI 的 Go 版本，處理新的 vet 警告。', hours(170)),
    issue('acme/api', 7, 'Paginate /v1/orders and return the total', ['enhancement'], 'Add page and per_page, and the total count in the answer.', hours(52), 3),
  ],
  'acme/infra': [
    issue('acme/infra', 5, 'Nightly backup job writes to the wrong bucket', ['bug'], 'The cron job uses the staging bucket since the last change to its env.', hours(26), 1),
  ],
};

// The comments of the issue the script opens.
const githubComments = {
  'acme/web#18': [
    {id: 1801, body: 'Same on the *Overview* page: `ChartTooltip` has its own colors.', created_at: at(hours(27)), html_url: 'https://github.com/acme/web/issues/18#issuecomment-1801', user: {login: 'dave'}},
    {id: 1802, body: 'It should use the popover tokens, as the menus do.', created_at: at(hours(5)), html_url: 'https://github.com/acme/web/issues/18#issuecomment-1802', user: {login: 'mira'}},
  ],
};

// The hub's GitHub App: registered for the acme organization, installed on acme (selected
// repositories) and on dave's account (all of them).
const githubApp = () => {
  const {privateKey} = generateKeyPairSync('rsa', {modulusLength: 2048});
  return {
    app_id: 1048576, slug: 'acme-agents', client_id: 'Iv23liDocsClientID00', client_secret: 'docs-client-secret',
    pem: privateKey.export({type: 'pkcs1', format: 'pem'}), webhook_secret: 'docs-webhook-secret', bot_user_id: 208_000_123,
    owner: 'acme', owner_type: 'Organization', hub_url: `http://127.0.0.1:${hubPort}`,
    installations: [
      {id: 61000001, account: 'acme', account_type: 'Organization', repository_selection: 'selected'},
      {id: 61000002, account: 'dave', account_type: 'User', repository_selection: 'all'},
    ],
  };
};

// The accounts' pictures, drawn here in place of GitHub's: an identicon of a 5 × 5 grid, mirrored.
const identicon = (seed, color) => {
  let h = 2166136261;
  for (const c of seed) h = Math.imul(h ^ c.charCodeAt(0), 16777619) >>> 0;
  const cells = [];
  for (let y = 0; y < 5; y++) {
    for (let x = 0; x < 3; x++) {
      h = Math.imul(h ^ (h >>> 13), 0x5bd1e995) >>> 0;
      if (h % 2 === 0) {
        cells.push([x, y]);
        if (x < 2) cells.push([4 - x, y]);
      }
    }
  }
  const rects = cells.map(([x, y]) => `<rect x="${12 + x * 14.4}" y="${12 + y * 14.4}" width="14.4" height="14.4"/>`).join('');
  return `<svg xmlns="http://www.w3.org/2000/svg" width="96" height="96" viewBox="0 0 96 96"><rect width="96" height="96" fill="#f0f0f0"/><g fill="${color}">${rects}</g></svg>`;
};
const avatars = {acme: identicon('acme', '#d4a72c'), dave: identicon('dave', '#5a8fd8')};

// ---------------------------------------------------------------------------------------------
// The instances the hub follows, as its stream sends them.

const tokens = (input, output, cacheWrite, cacheRead) => ({input, output, cache_write: cacheWrite, cache_read: cacheRead, total: input + output + cacheWrite + cacheRead});
const spend = (scope, dayUSD, weekUSD, providers) => ({
  scope, day_usd: dayUSD, week_usd: weekUSD, updated_at: at(1),
  day_tokens: tokens(4_000, 30_000, 60_000, Math.round(dayUSD * 900_000)),
  week_tokens: tokens(15_000, 120_000, 240_000, Math.round(weekUSD * 900_000)),
  ...(providers ? {providers} : {}),
});
const summary = (instance, fields) => ({
  instance: {id: instance.id, server_id: instance.server_id, agent_type: instance.agent_type, transport: 'native', hostname: instance.hostname, name: instance.name},
  status: 'stable', lifecycle: 'ready', attention: 'none', title: '', pending_requests: 0, queued_messages: 0, tasks: 1, unread: false,
  seen_at: at(1), ...fields,
});
const hubInstance = ({id, name, hostname, agentType, serverID, port: instancePort, group, state, connection = 'connected', work, summary: fields}) => {
  const instance = {
    id, name, hostname, agent_type: agentType, server_id: serverID, transport: 'native', source: 'webhook',
    url: `http://${hostname}.lan:${instancePort}`, port: instancePort, last_seen: at(0.1), changed_at: at(1),
    connection, state, ...(group ? {group} : {}), ...(work ? {work} : {}), heartbeat_seconds: 30,
  };
  if (fields) instance.summary = summary(instance, fields);
  return instance;
};
const workTime = (dayMinutes, weekMinutes, since) => ({last_24h_seconds: dayMinutes * 60, last_7d_seconds: weekMinutes * 60, ...(since ? {working_since: since} : {})});
const instances = [
  hubInstance({id: 'pve-dev:3285', name: 'api', hostname: 'pve-dev', agentType: 'claude', serverID: '2fd8b613',
    port: 3285, state: 'needs-you',
    summary: {status: 'running', attention: 'request', pending_requests: 1, title: 'Paginate /v1/orders',
      request: {id: 'req-7', kind: 'approval', title: 'go test ./... -race -count=1', created_at: at(2)},
      task: {id: 1, prompt: '', started_at: at(23), status: 'running'}, spend: spend('pve-dev:claude:api', 0.97, 0.97)}}),
  hubInstance({id: 'mac-mini:3285', name: 'web', hostname: 'mac-mini', agentType: 'codex', serverID: '91aa04e6',
    port: 3285, state: 'working', work: workTime(11, 11, at(12)),
    summary: {status: 'running', title: 'Raising tooltip contrast to 4.5:1 in the dark chart theme',
      task: {id: 1, prompt: '', started_at: at(12), status: 'running'}, spend: spend('mac-mini:codex:web', 0.42, 0.42)}}),
  hubInstance({id: 'pve-dev:3286', name: 'web', hostname: 'pve-dev', agentType: 'claude', serverID: '7c03e5ab',
    port: 3286, state: 'unread',
    summary: {unread: true, tasks: 3, title: 'Fixed the sign-in redirect loop, with a test',
      task: {id: 3, prompt: '', started_at: at(14), ended_at: at(6), status: 'completed'}, spend: spend('pve-dev:claude:web', 1.84, 1.84)}}),
  hubInstance({id: 'pve-dev:3287', name: 'infra', hostname: 'pve-dev', agentType: 'pi', serverID: 'c4d9e270',
    port: 3287, state: 'idle',
    summary: {tasks: 2, title: 'Backup job writes to the production bucket again',
      task: {id: 2, prompt: '', started_at: at(95), ended_at: at(88), status: 'completed'}, spend: spend('pve-dev:pi:infra', 0.22, 0.9)}}),
  hubInstance({id: 'pve-dev:3284', name: 'agentapi', hostname: 'pve-dev', agentType: 'codex', serverID: 'f2a7c9e4', port: 3284,
    state: 'working', work: workTime(54, 410, at(4)),
    summary: {status: 'running', tasks: 12, title: 'Profile the hub\'s SSE fan-out under 200 browsers',
      task: {id: 12, prompt: '', started_at: at(4), status: 'running'},
      spend: spend('pve-dev:codex:agentapi', 2.14, 9.8, [{provider: 'gateway', day_usd: 2.14, week_usd: 9.8,
        day_tokens: tokens(410_000, 96_000, 0, 2_600_000), week_tokens: tokens(1_900_000, 430_000, 0, 11_800_000)}]),
      provider_health: [{provider: 'gateway', requests: 118, failures: 2, client_errors: 0, first_byte_p50_ms: 840, first_byte_p95_ms: 2_300,
        last_success_at: at(0.5), last_failure: {at: at(14), kind: 'status', status: 529, message: 'Overloaded'}}]}}),
  hubInstance({id: 'mac-mini:3284', name: 'notes', hostname: 'mac-mini', agentType: 'claude', serverID: '0be43d18', port: 3284,
    state: 'idle',
    summary: {tasks: 4, title: 'Weekly review outline',
      task: {id: 4, prompt: '', started_at: at(51), ended_at: at(25), status: 'completed'},
      spend: spend('mac-mini:claude:notes', 0.31, 1.12, [{provider: 'local', day_usd: 0.31, week_usd: 1.12,
        day_tokens: tokens(820_000, 140_000, 0, 0), week_tokens: tokens(2_900_000, 520_000, 0, 0)}]),
      provider_health: [{provider: 'local', requests: 36, failures: 0, client_errors: 0, first_byte_p50_ms: 210, first_byte_p95_ms: 480,
        last_success_at: at(26)}]}}),
];

// The page's EventSource, with the script's instances in place of the hub's. The hub's version (the
// instances event) and favorites come through.
const streamScript = fixedInstances => {
  window.EventSource = class extends window.EventSource {
    addEventListener(type, listener, options) {
      if (type === 'removed' || type === 'instance') return super.addEventListener(type, () => {}, options);
      if (type !== 'instances') return super.addEventListener(type, listener, options);
      return super.addEventListener(type, event => {
        const data = JSON.parse(event.data);
        const replaced = {...data, instances: fixedInstances.map(instance => ({...instance, agentapi_version: data.hub_version}))};
        listener.call(this, new MessageEvent(event.type, {data: JSON.stringify(replaced), lastEventId: event.lastEventId}));
      }, options);
    }
  };
};

// The agents' clones, which the Inbox's box finds an issue's agent by.
const clones = [
  {name: 'acme/web', host: 'github.com', path: '/home/dev/src/web', machine: 'pve-dev', instances: ['pve-dev:3286']},
  {name: 'acme/web', host: 'github.com', path: '/Users/dev/src/web', machine: 'mac-mini', instances: ['mac-mini:3285']},
  {name: 'acme/api', host: 'github.com', path: '/home/dev/src/api', machine: 'pve-dev', instances: ['pve-dev:3285']},
];

// The card on Tasks of an issue handed out before, done.
const issueTask = {
  id: 'docs-task-12', scope: 'personal', instance: 'pve-dev:3286', instance_name: 'web', machine: 'pve-dev', agent: 'claude',
  directory: '/home/dev/src/web', message_id: 3, status: 'completed', started_at: at(47), ended_at: at(35), sent: true,
  prompt: `Work on the GitHub issue acme/web#12: 登入後重新導向會無限循環\nhttps://github.com/acme/web/issues/12\n\n${githubIssues['acme/web'].at(-1).body}`,
  excerpt: 'Fixed the redirect loop.',
};
const issueTaskDetail = {
  ...issueTask,
  reply: 'Fixed the redirect loop: `?next=` is dropped when it points back at the sign-in page, and kept when it points inside the app.\n\nAdded a test for the loop in `redirect.test.ts`. It is in pull request #21.',
  events: [{at: at(47), action: 'sent', actor: 'user'}, {at: at(47), action: 'started', actor: 'pve-dev:3286'}, {at: at(35), action: 'completed', actor: 'pve-dev:3286'}],
};

// ---------------------------------------------------------------------------------------------
// The Usage page's Work card and the year in review: a year of work as the hub's usage history keeps
// it (lib/hub/usage), which a demo can't run long enough to have. Weekdays mostly, from 09:00 UTC,
// more of it lately, two weeks off; each agent's time adds up, so a busy hour has more than an hour
// of work. Each hour is shared between the instances that worked it (usageInstances), an agent in
// a project each, as their summaries would have reported their spend and the hub counted their
// work.
const usageInstances = [
  {name: 'acme/web', agent: 'claude', share: 0.2}, {name: 'acme/web', agent: 'codex', share: 0.14},
  {name: 'acme/api', agent: 'claude', share: 0.17}, {name: 'acme/api', agent: 'pi', share: 0.1},
  {name: 'agentapi', agent: 'claude', share: 0.13}, {name: 'agentapi', agent: 'codex', share: 0.07},
  {name: 'acme/infra', agent: 'agy', share: 0.09}, {name: 'acme/infra', agent: 'pi', share: 0.02},
  {name: 'notes', agent: 'codex', share: 0.07}, {name: 'notes', agent: 'pi', share: 0.01},
].map((instance, i) => ({...instance, id: `dev-1:${7001 + i}`, scope: `docs-scope-${i + 1}`}));
const usageHistory = realNow => {
  const seededRandom = seed => () => {
    seed = (seed + 0x6d2b79f5) | 0;
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  const random = seededRandom(20251205);
  const split = seededRandom(20251206);
  const today = Date.UTC(realNow.getUTCFullYear(), realNow.getUTCMonth(), realNow.getUTCDate());
  const days = 346;
  const started = new Date(today - days * 86400_000 + 9 * 3600_000);
  // Each row: the scope or instance, the hour's start in Unix seconds, and its figures.
  const spend = [];
  const work = [];
  for (let d = days; d >= 0; d--) {
    const day = today - d * 86400_000;
    const weekday = new Date(day).getUTCDay();
    const off = (d >= 318 && d <= 326) || (d >= 95 && d <= 103);
    const growth = 0.55 + 0.6 * (1 - d / days);
    let hours = 0;
    if (!off && weekday >= 1 && weekday <= 5) hours = (1.5 + random() * 6.5) * growth;
    else if (!off && random() < 0.3) hours = random() * 2.2;
    if (random() < 0.06) hours = 0;
    if (hours <= 0) continue;
    // From 09:00 UTC, an hour at a time, the busiest in the middle of the day.
    const spread = [0.6, 1, 1.2, 1.1, 0.5, 1, 1.2, 1, 0.8, 0.5];
    const total = spread.reduce((a, b) => a + b, 0);
    spread.forEach((share, i) => {
      const at = day / 1000 + (9 + i) * 3600;
      if (at * 1000 + 3600_000 > realNow.getTime()) return;
      const seconds = Math.round(hours * 3600 * share / total * (0.8 + random() * 0.4));
      const tokens = seconds / 3600 * (2_400_000 + random() * 900_000);
      const weights = usageInstances.map(instance => instance.share * (0.7 + split() * 0.6));
      const sum = weights.reduce((a, b) => a + b, 0);
      usageInstances.forEach((instance, n) => {
        const part = weights[n] / sum;
        const t = tokens * part;
        work.push([instance.id, at, Math.round(seconds * part)]);
        spend.push([instance.scope, at, Math.round(t * 0.00000079 * 1e4) / 1e4,
          Math.round(t * 0.008), Math.round(t * 0.02), Math.round(t * 0.05), Math.round(t * 0.922)]);
      });
    });
  }
  return {started: started.toISOString(), spend, work};
};

// ---------------------------------------------------------------------------------------------
// The model providers the hub keeps, and its copy of OpenRouter's list.

const providers = [
  {id: 'gateway', name: 'LiteLLM gateway', base_url: 'https://gateway.example.com/v1', api_key: 'sk-docs-gateway-key',
    models: [{id: 'Kimi-K3'}, {id: 'GLM-5'}, {id: 'Qwen3-Coder'}]},
  {id: 'local', name: 'Local vLLM', base_url: 'http://10.0.0.12:8000/v1', models: [{id: 'gpt-oss-120b'}]},
];
const price = (input, output, cacheRead = 0, cacheWrite = 0) => ({input, output, cache_read: cacheRead, cache_write: cacheWrite});
const openRouterModels = [
  {id: 'moonshotai/kimi-k3', name: 'MoonshotAI: Kimi K3', price: price(0.6, 2.5, 0.15)},
  {id: 'z-ai/glm-5', name: 'Z.ai: GLM 5', price: price(0.6, 2.2, 0.11)},
  {id: 'qwen/qwen3-coder', name: 'Qwen: Qwen3 Coder 480B A35B', price: price(0.22, 0.95)},
  {id: 'openai/gpt-oss-120b', name: 'OpenAI: gpt-oss-120b', price: price(0.05, 0.25)},
  {id: 'deepseek/deepseek-v4', name: 'DeepSeek: DeepSeek V4', price: price(0.3, 1.2, 0.03)},
  {id: 'meta-llama/llama-5-70b', name: 'Meta: Llama 5 70B', price: price(0.12, 0.4)},
  {id: 'anthropic/claude-sonnet-5.5', name: 'Anthropic: Claude Sonnet 5.5', price: price(3, 15, 0.3, 3.75)},
];
// Got three hours before the page's now, or an hour ago if that is further from the hub's clock than a
// day: the hub gets the list again only when its copy is a day old.
const pricesFetched = () => {
  const wanted = now.getTime() - 3 * 3600_000;
  return new Date(Date.now() - wanted > 23 * 3600_000 ? Date.now() - 3600_000 : wanted).toISOString();
};

// The fake provider for Check connection: an OpenAI-compatible endpoint that lists six models.
const providerModels = ['Kimi-K3', 'GLM-5', 'Qwen3-Coder', 'DeepSeek-V4', 'gpt-oss-120b', 'Llama-5-70B'];
const startFakeProvider = () => new Promise((resolve, reject) => {
  const server = http.createServer((request, response) => {
    if (request.url === '/v1/models') {
      setTimeout(() => {
        response.writeHead(200, {'Content-Type': 'application/json'});
        response.end(JSON.stringify({object: 'list', data: providerModels.map(id => ({id, object: 'model', owned_by: 'lab'}))}));
      }, 175);
      return;
    }
    response.writeHead(404);
    response.end();
  });
  server.once('error', reject);
  server.listen(providerPort, '127.0.0.1', () => resolve(server));
});

// A stand-in for Claude Code: it reports a login, and in the stream-json mode answers AgentAPI's
// control requests with Claude Code's models, as `claude` does; it never runs a turn.
const claudeModels = [
  {value: 'default', resolvedModel: 'claude-opus-5-5', displayName: 'Default (recommended)', description: 'Opus 5.5 · Best for everyday, complex tasks'},
  {value: 'opus', resolvedModel: 'claude-opus-5-5', displayName: 'Opus', description: 'Opus 5.5 · Best for everyday, complex tasks'},
  {value: 'fable', resolvedModel: 'claude-fable-5-1', displayName: 'Fable', description: 'Fable 5.1 · Most capable for your hardest and longest-running tasks'},
  {value: 'sonnet', resolvedModel: 'claude-sonnet-5-5', displayName: 'Sonnet', description: 'Sonnet 5.5 · Efficient for routine tasks'},
  {value: 'haiku', resolvedModel: 'claude-haiku-5-5', displayName: 'Haiku', description: 'Haiku 5.5 · Fastest for quick answers', supportsEffort: false},
].map(model => ({supportsEffort: true, supportedEffortLevels: ['low', 'medium', 'high', 'xhigh', 'max'], ...model}));
const fakeClaude = `#!/usr/bin/env node
'use strict';
const args = process.argv.slice(2);
if (args[0] === 'auth' && args[1] === 'status') {
  console.log(JSON.stringify({loggedIn: true, authMethod: 'claude.ai'}));
  process.exit(0);
}
if (args.length === 1 && (args[0] === '--version' || args[0] === '-v')) {
  console.log('2.1.299 (Claude Code)');
  process.exit(0);
}
const models = ${JSON.stringify(claudeModels)};
const send = frame => process.stdout.write(JSON.stringify(frame) + '\\n');
const lines = require('readline').createInterface({input: process.stdin});
lines.on('line', line => {
  let message;
  try { message = JSON.parse(line); } catch { return; }
  if (message.type !== 'control_request') return;
  const request = message.request || {};
  let response;
  switch (request.subtype) {
    case 'initialize':
      response = {claude_code_version: '2.1.299', current_permission_mode: 'bypassPermissions', session_state: 'idle', models};
      break;
    case 'get_settings':
      response = {effective: {}, applied: {model: 'claude-opus-5-5', effort: 'medium'}};
      break;
    case 'interrupt': case 'set_permission_mode': case 'set_model': case 'set_max_thinking_tokens': case 'apply_flag_settings':
      response = {};
      break;
    default:
      send({type: 'control_response', response: {subtype: 'error', request_id: message.request_id, error: 'not answered here: ' + request.subtype}});
      return;
  }
  send({type: 'control_response', response: {subtype: 'success', request_id: message.request_id, response}});
});
lines.on('close', () => process.exit(0));
`;

// ---------------------------------------------------------------------------------------------
// Processes, waiting and screenshots, as capture-docs.mjs has them.

const portFree = p => new Promise(resolve => {
  const socket = net.connect({host: '127.0.0.1', port: p});
  socket.once('connect', () => { socket.destroy(); resolve(false); });
  socket.once('error', () => resolve(true));
});
const servers = [];
const startProcess = (name, cwd, env, args, program = binary) => {
  const child = spawn(program, args, {cwd, env, stdio: ['ignore', 'pipe', 'pipe']});
  let log = '';
  const keep = chunk => { log = (log + chunk).slice(-6000); };
  child.stdout.on('data', keep);
  child.stderr.on('data', keep);
  const exited = new Promise(resolve => child.once('exit', resolve));
  servers.push({name, child, exited, log: () => log});
};
const poll = async (check, label, ms = 40_000) => {
  const deadline = Date.now() + ms;
  do {
    if (await check().catch(() => false)) return;
    await new Promise(resolve => setTimeout(resolve, 150));
  } while (Date.now() < deadline);
  throw new Error(`Timed out waiting for ${label}`);
};

// seedHubDatabase gives the hub's database next to state what a demo can't run long enough to have:
// a first start of the hub (with args) makes it, and seed writes its rows through node:sqlite once
// that hub stopped.
const seedHubDatabase = async (cwd, env, state, args, seed) => {
  const child = spawn(binary, ['hub', 'serve', '--bind', '127.0.0.1', '--port', '0', '--state', state, ...args],
    {cwd, env, stdio: ['ignore', 'pipe', 'pipe']});
  let out = '';
  child.stdout.on('data', chunk => { out += chunk; });
  const exited = new Promise(resolve => child.once('exit', resolve));
  await poll(async () => out.includes('Hub listening'), 'the hub to make its database');
  child.kill('SIGTERM');
  await exited;
  const {DatabaseSync} = await import('node:sqlite');
  const db = new DatabaseSync(path.join(path.dirname(state), 'hub.db'));
  try {
    db.exec('BEGIN');
    seed(db);
    db.exec('COMMIT');
  } finally {
    db.close();
  }
};
const hubAPI = `http://127.0.0.1:${hubPort}`;
const hubCall = async (route, method = 'GET', body) => {
  const response = await fetch(`${hubAPI}${route}`, {method,
    headers: {Authorization: `Bearer ${hubToken}`, ...(body === undefined ? {} : {'Content-Type': 'application/json'})},
    body: body === undefined ? undefined : JSON.stringify(body)});
  if (!response.ok) throw new Error(`${method} ${route}: ${response.status} ${await response.text()}`);
  const text = await response.text();
  return text ? JSON.parse(text) : undefined;
};

const screenshotStyle = 'nextjs-portal, [data-sonner-toaster], [data-toasts-clear] { visibility: hidden !important; }';
const errors = [];
const save = async (page, target, name, options = {}) => {
  // A toast is hidden in the image, but one is a sign something failed.
  const toasts = await page.locator('[data-sonner-toast]').allInnerTexts();
  if (toasts.length) errors.push(`${name}: a toast showed: ${toasts.join(' | ')}`);
  await target.screenshot({path: path.join(output, name), animations: 'disabled', style: screenshotStyle, ...options});
  images.push(name);
  console.log(`Captured ${name}`);
};
const settle = async page => { await page.mouse.move(0, 0); await page.waitForTimeout(400); };
const shot = async (page, name) => { await settle(page); await save(page, page, name); };
const elementShot = async (page, locator, name) => { await settle(page); await save(page, locator, name); };
const regionShot = async (page, name, locators, pad = 16) => {
  await settle(page);
  const boxes = await Promise.all(locators.map(locator => locator.boundingBox()));
  const viewport = page.viewportSize();
  const x = Math.max(0, Math.min(...boxes.map(b => b.x)) - pad);
  const y = Math.max(0, Math.min(...boxes.map(b => b.y)) - pad);
  const right = Math.min(viewport.width, Math.max(...boxes.map(b => b.x + b.width)) + pad);
  let bottom = Math.min(viewport.height, Math.max(...boxes.map(b => b.y + b.height)) + pad);
  if (viewport.height - bottom < 48) bottom = viewport.height;
  await save(page, page, name, {clip: {x, y, width: right - x, height: bottom - y}});
};
const panelShot = async (page, locator, name) => elementShot(page, locator, name);
const clipShot = async (page, name, clip) => { await settle(page); await save(page, page, name, {clip}); };

const contextOptions = {deviceScaleFactor: 1, colorScheme: 'light', locale: 'en-US', timezoneId: 'UTC', reducedMotion: 'reduce'};
const desktop = {viewport: {width: 1440, height: 1000}};
const phone = {viewport: {width: 390, height: 844}, isMobile: true, hasTouch: true};
const isLocal = url => ['127.0.0.1', 'localhost'].includes(url.hostname);

// openHub signs in to the hub in a new browser context whose stream, GitHub calls and clock are
// the script's. github false is a hub not connected to GitHub yet.
const openHub = async (browser, options, {github = true} = {}) => {
  const context = await browser.newContext({...contextOptions, ...options});
  context.on('weberror', event => errors.push(event.error().message));
  await context.clock.setFixedTime(now);
  await context.addInitScript(() => { try { localStorage.setItem('theme', 'light'); } catch {} });
  await context.addInitScript(streamScript, instances);
  // Nothing leaves this machine: the routes below answer what would go to GitHub, and to the agents.
  await context.route(url => !isLocal(url), route => route.abort());
  await context.route(/^https:\/\/github\.com\/[^/]+\.png/, route => {
    const account = new URL(route.request().url()).pathname.slice(1).replace(/\.png$/, '');
    return route.fulfill({contentType: 'image/svg+xml', body: avatars[account] ?? identicon(account, '#888')});
  });
  await context.route(`${hubAPI}/api/github/repos`, route => route.fulfill({json: {repos: githubRepos}}));
  await context.route(`${hubAPI}/api/github/issues?*`, route => {
    const repoName = new URL(route.request().url()).searchParams.get('repo');
    return route.fulfill({json: {issues: githubIssues[repoName] ?? []}});
  });
  await context.route(`${hubAPI}/api/github/comments?*`, route => {
    const query = new URL(route.request().url()).searchParams;
    return route.fulfill({json: {comments: githubComments[`${query.get('repo')}#${query.get('issue')}`] ?? []}});
  });
  await context.route(`${hubAPI}/api/repos`, route => route.fulfill({json: {repos: clones}}));
  await context.route(`${hubAPI}/api/tasks/similar?*`, route => route.fulfill({json: {tasks: []}}));
  await context.route(`${hubAPI}/api/tasks?*`, route => route.fulfill({json: {enabled: true, has_more: false, tasks: [issueTask]}}));
  await context.route(`${hubAPI}/api/tasks/${issueTask.id}`, route => route.fulfill({json: issueTaskDetail}));
  await context.route(`${hubAPI}/i/*/settings`, route => route.fulfill({json: {settings: {permission_mode: 'ask'}, options: {}}}));
  if (!github) await context.route(`${hubAPI}/api/github`, route => route.fulfill({json: {connected: false, installations: []}}));
  const page = await context.newPage();
  page.setDefaultTimeout(20_000);
  await page.goto(`${hubAPI}/`);
  await page.evaluate(() => document.fonts.ready);
  await page.getByLabel('Hub token').fill(hubToken);
  await page.getByRole('button', {name: 'Sign in'}).click();
  // A phone starts at the Inbox, the list a page away.
  await (options.isMobile ? page.locator('[data-assign]') : page.getByRole('list', {name: 'Instances'}).getByText('infra').first()).waitFor();
  return page;
};

// openIssues opens the Issues page and waits for what it lists, or for how to connect GitHub.
const openIssues = async (page, {connected = true} = {}) => {
  await page.getByRole('navigation', {name: 'Hub'}).locator('visible=true').getByRole('button', {name: 'Issues'}).click();
  if (connected) await page.getByRole('list', {name: 'Open issues'}).getByText('Rate-limit the webhook endpoint').waitFor();
  else await page.getByRole('heading', {name: 'Connect GitHub'}).waitFor();
  await page.waitForTimeout(600);
};
const darkTooltips = 'Dark mode: chart tooltips are unreadable';
const openCard = async (page, title) => {
  await page.locator('[data-issues-view]').getByText(title, {exact: true}).first().click();
  const detail = page.locator('[data-issue-detail]');
  await detail.getByRole('heading', {name: title}).waitFor();
  await detail.getByText('It should use the popover tokens').waitFor();
  await page.waitForTimeout(500);
  return detail;
};

const root = await mkdtemp(path.join(os.tmpdir(), 'agentapi-hub-docs-'));
let browser;
let fakeProvider;
try {
  for (let p = port; p < port + 3; p++) {
    if (!await portFree(p)) throw new Error(`Port ${p} is in use; set AGENTAPI_HUB_CAPTURE_PORT to the first of three free ports.`);
  }
  // A clean environment: a scratch home, none of the shell's AGENTAPI_* or CLAUDE_CODE_* variables,
  // and a proxy that goes nowhere for the hub, so it can't reach GitHub or OpenRouter by mistake
  // (Go doesn't proxy loopback addresses: Check connection still reaches the fake provider).
  const home = path.join(root, 'home');
  const hubDir = path.join(home, '.agentapi', 'hub');
  await mkdir(hubDir, {recursive: true});
  const env = {HOME: home, PATH: '/usr/local/bin:/usr/bin:/bin', SHELL: '/bin/bash', LANG: 'C.UTF-8', TERM: 'xterm-256color'};
  const hubEnv = {...env, HTTPS_PROXY: 'http://127.0.0.1:9', HTTP_PROXY: 'http://127.0.0.1:9', NO_PROXY: '127.0.0.1,localhost'};

  const state = path.join(hubDir, 'instances.json');
  await seedHubDatabase(root, hubEnv, state, ['--token', hubToken], db => {
    const doc = db.prepare('INSERT INTO documents (name, version, data) VALUES (?, 1, ?)');
    doc.run('github_app', JSON.stringify(githubApp(), null, 2));
    doc.run('openrouter', JSON.stringify({version: 1, fetched_at: pricesFetched(), models: openRouterModels}));
    const history = usageHistory(new Date());
    db.prepare('INSERT OR REPLACE INTO meta (key, value) VALUES (?, ?)').run('activity_started', history.started);
    const first = Math.floor(Date.parse(history.started) / 1000);
    const last = Math.max(...history.spend.map(row => row[1]));
    const scope = db.prepare(`INSERT INTO usage_scopes (scope, source, instance_id, machine, agent, name, grp, recorded_from, backfilled, updated, heard, gaps)
      VALUES (?, 'instance', ?, 'dev-1', ?, ?, '', ?, 1, ?, ?, '')`);
    const instance = db.prepare(`INSERT INTO usage_instances (instance_id, machine, agent, name, grp, counted, updated)
      VALUES (?, 'dev-1', ?, ?, '', ?, ?)`);
    for (const each of usageInstances) {
      scope.run(each.scope, each.id, each.agent, each.name, first, last, last);
      instance.run(each.id, each.agent, each.name, last + 3600, last);
    }
    const hourRow = db.prepare(`INSERT INTO usage_hours (scope, at, provider, model, source, usd, input, output, cache_write, cache_read)
      VALUES (?, ?, 'default', '', 'instance', ?, ?, ?, ?, ?)`);
    for (const row of history.spend) hourRow.run(...row);
    const workRow = db.prepare('INSERT INTO usage_work_hours (instance_id, at, seconds) VALUES (?, ?, ?)');
    for (const row of history.work) if (row[2] > 0) workRow.run(...row);
  });
  startProcess('hub', root, hubEnv, ['hub', 'serve', '--bind', '127.0.0.1', '--port', String(hubPort),
    '--token', hubToken, '--state', state,
    // The model menu's agentapi server listens on loopback.
    '--allow-loopback-instances']);
  await poll(async () => (await fetch(`${hubAPI}/api/session`)).ok, 'the hub');
  const {revision} = await hubCall('/api/providers');
  await hubCall('/api/providers', 'PUT', {revision, providers});
  await hubCall('/api/favorites', 'PUT', {favorites: [
    {title: 'Review the diff', text: 'Review the diff on this branch.\nList the risks first, then the nits.'},
    {title: 'Tests first', text: 'Write a failing test for the bug, then make it pass.'},
  ]});
  fakeProvider = await startFakeProvider();

  browser = await chromium.launch({headless: true, executablePath: process.env.CHROMIUM_PATH || undefined,
    args: ['--no-sandbox', '--font-render-hinting=none', '--disable-dev-shm-usage']});

  const page = await openHub(browser, desktop);

  // The Usage page's Work card: a year of days shaded by work time, a day's tooltip with its figures.
  await page.getByRole('button', {name: 'Usage', exact: true}).click();
  const workCard = page.locator('section[aria-labelledby="hub-work"]');
  await workCard.getByRole('grid').waitFor();
  await workCard.scrollIntoViewIfNeeded();
  const busyDays = workCard.locator('[role=gridcell][data-level="4"]');
  await busyDays.nth((await busyDays.count()) - 4).hover();
  await workCard.getByRole('tooltip').waitFor();
  await page.waitForTimeout(300);
  await save(page, workCard, 'hub-work.png');
  await page.mouse.move(0, 0);

  // The year in review the Work card opens, from the same year of work.
  await workCard.getByRole('button', {name: /^Your \d{4}$/}).click();
  const year = page.getByRole('dialog', {name: /^Your \d{4}$/});
  const story = year.locator('[data-story-page]');
  for (const name of ['total', 'month', 'streak', 'agents', 'projects']) {
    await year.locator(`[data-story-page="${name}"]`).waitFor();
    await page.waitForTimeout(2200);
    if (name === 'streak') await save(page, story, 'hub-wrapped-story.png');
    await year.getByRole('button', {name: 'Next'}).click();
  }
  const wrappedCard = page.locator('[data-wrapped-card]');
  await wrappedCard.waitFor();
  await page.waitForTimeout(500);
  await save(page, wrappedCard, 'hub-wrapped.png');
  await page.keyboard.press('Escape');
  await page.waitForTimeout(300);

  // The open issues, the newest first.
  await openIssues(page);
  await shot(page, 'issues.png');

  // New issue, written.
  await page.getByRole('button', {name: 'New issue'}).click();
  const newIssue = page.getByRole('dialog', {name: 'New issue'});
  await newIssue.getByLabel('Title').fill('Show the build\'s commit in the footer');
  await newIssue.getByLabel('Description').fill('Put the short SHA and build time in the footer, linked to the commit.\n\nDone when: the footer shows it on staging.');
  await shot(page, 'issues-new.png');
  await page.keyboard.press('Escape');
  await newIssue.waitFor({state: 'detached'});

  // One open beside the list, with its comments and one being written.
  const detail = await openCard(page, darkTooltips);
  await detail.getByLabel('Comment on acme/web#18').fill('I\'ll take it: the tooltips move to the popover tokens.');
  await shot(page, 'issues-detail.png');

  // Handed to an agent: the Inbox's box has it, and who would get it.
  await detail.getByRole('button', {name: 'Hand to an agent'}).click();
  const box = page.locator('[data-assign]');
  await box.locator('[data-assign-target]').getByText('on pve-dev').waitFor();
  await page.waitForTimeout(700);
  await elementShot(page, box, 'issues-hand.png');

  // The task of an issue: its reply, as a comment to edit before it goes.
  await page.getByRole('navigation', {name: 'Hub'}).locator('visible=true').getByRole('button', {name: 'Tasks'}).click();
  await page.locator(`[data-task-open="${issueTask.id}"]`).first().click();
  const taskPanel = page.locator('[data-task-panel]');
  await taskPanel.getByRole('button', {name: 'Comment with the reply…'}).click();
  await taskPanel.getByLabel('Comment on acme/web#12').waitFor();
  await page.waitForTimeout(500);
  await elementShot(page, taskPanel, 'issues-task-comment.png');

  // The hub's settings: its GitHub App, and the model providers with their prices and health.
  await page.getByRole('button', {name: 'Hub settings', exact: true}).click();
  const settings = page.getByRole('dialog', {name: 'Hub settings'});
  await settings.getByRole('tab', {name: 'GitHub'}).click();
  await settings.getByRole('list', {name: 'Repositories of acme'}).waitFor();
  await settings.getByRole('list', {name: 'Repositories of dave'}).waitFor();
  await page.waitForFunction(() => [...document.querySelectorAll('[role=dialog] img')].every(img => img.complete && img.naturalWidth > 0));
  await elementShot(page, settings, 'hub-settings-github.png');
  await settings.getByRole('tab', {name: 'Providers'}).click();
  const gateway = settings.locator('[data-provider="gateway"]');
  await gateway.locator('[data-provider-health]').waitFor();
  await gateway.locator('[data-provider-prices] button').click();
  await gateway.getByRole('list', {name: 'Prices of LiteLLM gateway'}).waitFor();
  // The row's buttons show while it has the focus; the image shows it as the pointer left it.
  await page.evaluate(() => document.activeElement?.blur());
  await elementShot(page, settings, 'hub-settings-providers.png');
  await gateway.locator('[data-provider-prices] button').first().click();

  // A new provider's editor after Check connection, two of its models picked.
  await settings.getByRole('button', {name: 'Add'}).click();
  const editor = settings.getByRole('form', {name: 'New provider'});
  await editor.getByLabel('ID').fill('lab');
  await editor.getByLabel('Name').fill('Lab cluster');
  await editor.getByLabel('Base URL').fill(`http://127.0.0.1:${providerPort}/v1`);
  await editor.getByLabel('API key', {exact: true}).fill('sk-lab-0001');
  await editor.getByRole('button', {name: 'Check connection'}).click();
  await editor.getByText(/^Reached in \d+ ms · 6 models$/).waitFor();
  const offered = editor.getByRole('group', {name: 'The provider\'s models'});
  await offered.getByRole('button', {name: 'Kimi-K3'}).click();
  await offered.getByRole('button', {name: 'DeepSeek-V4'}).click();
  await offered.scrollIntoViewIfNeeded();
  const settingsBox = await settings.boundingBox();
  const offeredBox = await offered.boundingBox();
  const bottom = Math.min(settingsBox.y + settingsBox.height, offeredBox.y + offeredBox.height + 36);
  const top = Math.max(settingsBox.y, bottom - 900);
  await clipShot(page, 'hub-settings-provider-check.png', {x: settingsBox.x, y: top, width: settingsBox.width, height: bottom - top});
  await page.keyboard.press('Escape');
  await page.context().close();

  // Issues before GitHub is connected.
  const noGitHub = await openHub(browser, desktop, {github: false});
  await openIssues(noGitHub, {connected: false});
  await shot(noGitHub, 'issues-no-github.png');
  await noGitHub.context().close();

  // On a phone: the issues, and one of them as a sheet.
  const phonePage = await openHub(browser, phone);
  await openIssues(phonePage);
  await shot(phonePage, 'issues-phone.png');
  await openCard(phonePage, darkTooltips);
  await shot(phonePage, 'issues-phone-detail.png');
  await phonePage.context().close();

  // The chat's model menu: Claude Code's models, then the hub's providers. An AgentAPI joined to
  // the hub gets them within a minute, the first time before its agent starts.
  const bin = path.join(root, 'bin');
  await mkdir(bin, {recursive: true});
  await writeFile(path.join(bin, 'claude'), fakeClaude);
  await chmod(path.join(bin, 'claude'), 0o755);
  const chatEnv = {...env, PATH: `${bin}:${path.dirname(process.execPath)}:${env.PATH}`};
  // It joins with a join code, as the hub's page makes one, for a key of this machine's own.
  const {code} = await hubCall('/api/machines/join-codes', 'POST');
  execFileSync(binary, ['hub', 'join', `${hubAPI}/hooks`, '--public-url', 'http://127.0.0.1:{port}'],
    {env: {...chatEnv, AGENTAPI_HUB_JOIN_CODE: code}, stdio: 'ignore'});
  const work = path.join(root, 'web');
  await mkdir(work, {recursive: true});
  startProcess('claude server', work, chatEnv, ['server', '--bind', '127.0.0.1', '--allowed-hosts', 'localhost,127.0.0.1',
    '--port', String(chatPort), '--type', 'claude', '--', 'claude']);
  const chatAPI = `http://127.0.0.1:${chatPort}`;
  await poll(async () => (await (await fetch(`${chatAPI}/status`)).json()).lifecycle === 'ready', 'the Claude Code server');
  await poll(async () => ((await (await fetch(`${chatAPI}/settings`)).json()).options?.providers ?? []).length === 2, 'the hub\'s providers');
  const chatContext = await browser.newContext({...contextOptions, ...desktop});
  chatContext.on('weberror', event => errors.push(event.error().message));
  await chatContext.addInitScript(() => { try { localStorage.setItem('theme', 'light'); } catch {} });
  await chatContext.route(url => !isLocal(url), route => route.abort());
  const chat = await chatContext.newPage();
  chat.setDefaultTimeout(20_000);
  const chatURL = new URL(`${chatAPI}/chat/`);
  chatURL.searchParams.set('url', chatAPI);
  await chat.goto(chatURL.href);
  await chat.getByRole('textbox', {name: 'Task message'}).waitFor();
  await chat.evaluate(() => document.fonts.ready);
  await chat.waitForTimeout(800);
  const composer = chat.locator('form:has(textarea[aria-label="Task message"])');
  await chat.locator('button[title="Model and reasoning effort"]').click();
  await chat.getByRole('menuitemradio', {name: /Kimi-K3/}).waitFor();
  await regionShot(chat, 'model-providers.png', [chat.getByRole('menu'), composer]);
  await chatContext.close();

  // /github/connect, the hub's page that creates its GitHub App, as a hub without one serves it:
  // the hub forgets its app first (Disconnect).
  await hubCall('/api/github', 'DELETE');
  const connect = await openHub(browser, desktop);
  await connect.goto(`${hubAPI}/github/connect?org=acme`);
  await connect.getByRole('button', {name: /在 GitHub 建立 App/}).waitFor();
  await clipShot(connect, 'github-connect.png', {x: 0, y: 0, width: 1440, height: 420});
  await connect.context().close();

  if (errors.length) throw new Error(errors.join('\n'));
  console.log(`Captured ${images.length} views with no browser errors.`);
} catch (error) {
  for (const server of servers) {
    if (server.log()) console.error(`--- ${server.name} log ---\n${server.log()}`);
  }
  throw error;
} finally {
  await browser?.close();
  fakeProvider?.close();
  for (const server of servers) {
    server.child.kill('SIGTERM');
    const timer = setTimeout(() => server.child.kill('SIGKILL'), 8000);
    await server.exited;
    clearTimeout(timer);
  }
  await rm(root, {recursive: true, force: true});
}
