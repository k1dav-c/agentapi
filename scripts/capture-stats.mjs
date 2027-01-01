/**
 * Captures the organization's statistics for docs/stats.md: the collector's page (stats.png) and
 * Hub settings' Organization tab with a link looked up (hub-settings-organization.png).
 *
 * It runs a real collector and hub on 127.0.0.1 with a temporary home directory, adds made-up
 * people through the collector's API and sends four weeks of made-up numbers with their keys, as
 * their hubs would. The answer to the link the hub's page looks up is fixed.
 *
 * Environment: AGENTAPI_PLAYWRIGHT_MODULE (playwright-core's index.mjs), AGENTAPI_BINARY (default
 * out/agentapi), AGENTAPI_STATS_PORT (the first of two free ports, default 3410), CHROMIUM_PATH
 * (optional).
 */
import path from 'node:path';
import os from 'node:os';
import {spawn} from 'node:child_process';
import {mkdtemp, rm} from 'node:fs/promises';
import {fileURLToPath, pathToFileURL} from 'node:url';

const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const moduleName = process.env.AGENTAPI_PLAYWRIGHT_MODULE;
if (!moduleName) throw new Error('set AGENTAPI_PLAYWRIGHT_MODULE to playwright-core/index.mjs');
const {chromium} = await import(pathToFileURL(path.resolve(moduleName)).href);
const binary = path.resolve(process.env.AGENTAPI_BINARY || path.join(repo, 'out', 'agentapi'));
const port = Number(process.env.AGENTAPI_STATS_PORT || 3410);
const collector = `http://127.0.0.1:${port}`;
const hub = `http://127.0.0.1:${port + 1}`;
const token = 'viewer';
const home = await mkdtemp(path.join(os.tmpdir(), 'agentapi-stats-'));
const servers = [];

async function start(args, url) {
  const server = spawn(binary, args, {env: {PATH: process.env.PATH, HOME: home}, stdio: 'ignore'});
  servers.push(server);
  for (let i = 0; i < 100; i++) {
    try {
      if ((await fetch(url)).ok) return;
    } catch {
      // Not listening yet.
    }
    if (server.exitCode !== null) break;
    await new Promise(resolve => setTimeout(resolve, 100));
  }
  throw new Error(`${args[0]} didn't start`);
}

async function call(method, route, bearer, body) {
  const headers = {'Content-Type': 'application/json', ...(bearer.startsWith('tds_') ? {Authorization: `Bearer ${bearer}`} : {Cookie: bearer})};
  const response = await fetch(collector + route, {method, headers, body: JSON.stringify(body)});
  if (!response.ok) throw new Error(`${method} ${route}: ${response.status} ${await response.text()}`);
  return response;
}

const usage = (agent, model, usd) => ({
  agent, model, usd: Math.round(usd * 100) / 100, input: Math.round(usd * 9e3), output: Math.round(usd * 2e4),
  cache_write: Math.round(usd * 6e4), cache_read: Math.round(usd * 9e5),
});

// What people use, the most used first.
const features = [
  ['composer.send', 'chat', {variant: 'direct', result: 'done'}],
  ['request.answer', 'chat', {variant: 'approval', result: 'approve'}],
  ['hub.open_agent', 'hub', {agent: 'claude'}],
  ['file.open', 'chat', {variant: 'markdown'}],
  ['hub.inbox_open', 'hub', {}],
  ['changes.open', 'chat', {}],
  ['terminal.open', 'chat', {}],
  ['hub.tasks_open', 'hub', {}],
  ['hub.usage_open', 'hub', {}],
  ['copy.markdown', 'chat', {}],
  ['preview.open', 'chat', {variant: 'mermaid'}],
  ['hub.task_review', 'hub', {variant: 'accepted', result: 'done'}],
  ['diff.note_add', 'chat', {}],
  ['settings.change', 'chat', {variant: 'model', result: 'done'}],
];

// day is the numbers of person (0 works the most) n days ago.
function day(person, n) {
  const date = new Date(Date.now() - n * 864e5);
  const busy = (4 - person) * (1 + ((n * 7 + person * 3) % 5)) / 3;
  return {
    day: date.toISOString().slice(0, 10),
    usage: [usage('claude', 'claude-opus-5-6', busy * 3), usage('codex', 'gpt-5.5-codex', busy)],
    work: [{agent: 'claude', seconds: Math.round(busy * 2400)}, {agent: 'codex', seconds: Math.round(busy * 900)}],
    tasks: [{agent: 'claude', completed: Math.ceil(busy * 2), failed: n % 9 ? 0 : 1, limited: n % 7 === 1 ? 1 : 0, handed_out: n % 3 ? 0 : 1}],
    features: features.slice(0, features.length - person * 3).map(([name, surface, more], i) => ({
      name, surface, device: (i + person) % 3 ? 'desktop' : 'phone', ...more, count: 1 + Math.round(busy * (14 - i) / 2),
    })),
  };
}

let browser;
try {
  await start(['stats', 'serve', '--organization', 'Acme', '--token', token, '--bind', '127.0.0.1', '--port', `${port}`], `${collector}/chat/stats/`);
  await start(['hub', 'serve', '--no-token', '--bind', '127.0.0.1', '--port', `${port + 1}`], `${hub}/chat/hub/`);

  const session = (await call('POST', '/api/session', '', {token})).headers.get('set-cookie').split(';')[0];
  for (const [person, name] of ['Robin', 'Sam', 'Kim', 'Alex', 'Noor'].entries()) {
    const {key} = await (await call('POST', '/api/people', session, {name})).json();
    if (name === 'Noor') continue; // Hasn't turned it on.
    const days = Array.from({length: 28}, (_, i) => day(person, 28 - i)).filter(({day}) => new Date(day).getUTCDay() % 6 !== 0);
    await call('PUT', '/api/report', key, {version: 1, days});
  }

  browser = await chromium.launch({headless: true, executablePath: process.env.CHROMIUM_PATH || undefined, args: ['--font-render-hinting=none']});
  const open = async () => (await browser.newContext({viewport: {width: 1280, height: 1000}, deviceScaleFactor: 1, colorScheme: 'light', reducedMotion: 'reduce'})).newPage();
  const shot = name => path.join(repo, 'docs', 'screenshots', name);

  const page = await open();
  await page.goto(`${collector}/`);
  await page.getByLabel('Token').fill(token);
  await page.getByRole('button', {name: 'Sign in'}).click();
  await page.getByText('What people use').waitFor();
  await page.waitForTimeout(500);
  await page.screenshot({path: shot('stats.png')});
  console.log('Captured stats.png');

  const settings = await open();
  await settings.route('**/api/org-report/look-up', route => route.fulfill({json: {
    organization: 'Acme', person: 'Robin', address: 'https://stats.example.com', example: day(0, 1),
  }}));
  await settings.goto(`${hub}/chat/hub/`);
  await settings.getByRole('button', {name: 'Hub settings'}).click();
  const dialog = settings.getByRole('dialog', {name: 'Hub settings'});
  await dialog.getByRole('tab', {name: 'Organization'}).click();
  await dialog.getByLabel('The link your organization gave you').fill('https://stats.example.com/join#tds_EXAMPLE');
  await dialog.getByRole('button', {name: 'Look first'}).click();
  await dialog.getByText('See it all').click();
  await settings.waitForTimeout(300);
  await dialog.screenshot({path: shot('hub-settings-organization.png')});
  console.log('Captured hub-settings-organization.png');
} finally {
  await browser?.close();
  await Promise.all(servers.map(server => server.exitCode !== null || new Promise(resolve => {
    server.on('exit', resolve);
    server.kill('SIGTERM');
  })));
  await rm(home, {recursive: true, force: true});
}
