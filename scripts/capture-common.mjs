/**
 * What the scripts that capture the documentation's images and videos share: Playwright, the
 * binary, the sample project the agent works on, the servers they start and stop, a client of the
 * AgentAPI they drive, the pointer recorded pages show, and a hub watching nine demo instances. See
 * docs/screenshots/README.md.
 */
import path from 'node:path';
import os from 'node:os';
import net from 'node:net';
import crypto from 'node:crypto';
import {spawn, execFileSync} from 'node:child_process';
import {mkdir, writeFile} from 'node:fs/promises';
import {readFileSync} from 'node:fs';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {createRequire} from 'node:module';

const moduleName = process.env.AGENTAPI_PLAYWRIGHT_MODULE;
if (!moduleName) {
  console.error('Set AGENTAPI_PLAYWRIGHT_MODULE to the path of playwright-core\'s index.mjs; see docs/screenshots/README.md.');
  process.exit(1);
}
export const {chromium} = await import(path.isAbsolute(moduleName) ? pathToFileURL(moduleName).href : moduleName);
// Packages installed next to playwright-core, such as gifenc and pngjs for the GIFs.
export const requireBeside = createRequire(path.isAbsolute(moduleName) ? moduleName : fileURLToPath(import.meta.url));
export const repo = fileURLToPath(new URL('..', import.meta.url));
export const binary = path.resolve(process.env.AGENTAPI_BINARY || path.join(repo, 'out', 'agentapi'));
// An optional binary stamped with an older version, for one of the hub's instances, so that the hub
// shows one older than itself.
export const olderBinary = process.env.AGENTAPI_OLDER_BINARY ? path.resolve(process.env.AGENTAPI_OLDER_BINARY) : binary;

// The sample project the agent "works on": a static page with a stylesheet, a script, release
// notes with an image and as a PDF, two commits and uncommitted changes for the Diff tab.
export const projectFiles = {
  'README.md': `# my-app

A one-page site that the agent works on in the AgentAPI screenshots.

## Run it

Open \`index.html\` in a browser, or serve the folder:

\`\`\`bash
python3 -m http.server 8000
\`\`\`

## Files

- \`index.html\`: the page
- \`styles.css\`: its styles
- \`app.js\`: the theme switch
- \`docs/notes.md\`: release notes
`,
  'index.html': `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>my-app</title>
  <link rel="stylesheet" href="styles.css">
</head>
<body>
  <header>
    <img src="docs/logo.svg" alt="" width="40" height="40">
    <span>my-app</span>
    <button id="theme">Dark theme</button>
  </header>
  <main>
    <h1>Ship the page today</h1>
    <p>A small static site: one HTML file, one stylesheet and a theme switch.</p>
    <section class="cards">
      <article><h2>Fast</h2><p>No build step. Open the file and it works.</p></article>
      <article><h2>Readable</h2><p>Plain HTML and CSS that anyone can edit.</p></article>
      <article><h2>Themed</h2><p>A light and a dark theme, remembered per visitor.</p></article>
    </section>
  </main>
  <script src="app.js"></script>
</body>
</html>
`,
  'styles.css': `:root { --accent: #2563eb; --bg: #f8fafc; --fg: #0f172a; --card: #ffffff; }
body.dark { --bg: #0f172a; --fg: #e2e8f0; --card: #1e293b; }
body { margin: 0; font-family: system-ui, sans-serif; background: var(--bg); color: var(--fg); }
header { display: flex; align-items: center; gap: 12px; padding: 16px 32px; font-weight: 600; }
header button { margin-left: auto; border: 1px solid var(--accent); color: var(--accent); background: none; border-radius: 6px; padding: 6px 12px; }
main { padding: 24px 32px; }
h1 { font-size: 40px; margin: 8px 0; }
.cards { display: grid; grid-template-columns: repeat(3, 1fr); gap: 16px; margin-top: 24px; }
.cards article { background: var(--card); border-radius: 10px; padding: 16px; box-shadow: 0 1px 3px rgb(0 0 0 / 0.1); }
.cards h2 { color: var(--accent); font-size: 18px; margin: 0 0 6px; }
`,
  'app.js': `const button = document.getElementById('theme');
const apply = dark => {
  document.body.classList.toggle('dark', dark);
  button.textContent = dark ? 'Light theme' : 'Dark theme';
};
apply(localStorage.getItem('theme') === 'dark');
button.addEventListener('click', () => {
  const dark = !document.body.classList.contains('dark');
  localStorage.setItem('theme', dark ? 'dark' : 'light');
  apply(dark);
});
`,
  'docs/flow.mmd': `flowchart LR
  push[Push to main] --> test{Tests pass?}
  test -- yes --> build[Build the site]
  test -- no --> fix[Fix and push again]
  build --> deploy[Copy to the static host]
`,
  'docs/README.md': `# Docs

- \`notes.md\`: the release notes
- \`flow.mmd\`: how a push reaches the static host
- \`logo.svg\`: the logo
`,
  'docs/logo.svg': `<svg xmlns="http://www.w3.org/2000/svg" width="48" height="48" viewBox="0 0 40 40"><rect width="40" height="40" rx="9" fill="#2563eb"/><path d="M11 27V13l9 9 9-9v14" fill="none" stroke="#fff" stroke-width="3.5" stroke-linecap="round" stroke-linejoin="round"/></svg>
`,
};
export const notes = `# Release notes

![my-app logo](logo.svg)

## 1.1.0

- A **dark theme**, switched from the header and remembered per visitor.
- The cards stack on narrow screens.

| Page | Size | Load time |
| --- | --- | --- |
| \`index.html\` | 1.2 kB | 40 ms |
| \`styles.css\` | 0.9 kB | 12 ms |

\`\`\`js
localStorage.setItem('theme', 'dark');
\`\`\`

See the [README](../README.md) to run the site.
`;
// releasePDF writes a small PDF, the release notes as a handout, for the file viewer's PDF preview:
// two A4 pages of text, rules and a table in the standard Helvetica fonts, written by hand so no
// tool is needed.
export const releasePDF = () => {
  const escape = text => text.replace(/[\\()]/g, ch => `\\${ch}`);
  const text = (x, y, size, line, bold = false) => `BT /${bold ? 'F2' : 'F1'} ${size} Tf ${x} ${y} Td (${escape(line)}) Tj ET`;
  const header = page => [
    '0.145 0.388 0.922 rg 0 806 595 36 re f',
    `1 1 1 rg ${text(56, 819, 12, 'my-app', true)}`,
    text(page === 1 ? 470 : 466, 819, 10, page === 1 ? 'Release notes' : 'Measurements'),
    '0.059 0.09 0.165 rg',
  ];
  const page1 = [
    ...header(1),
    text(56, 740, 28, 'Release 1.1.0', true),
    `0.4 0.45 0.55 rg ${text(56, 714, 13, 'January 6, 2026 - a one-page site with a light and a dark theme')} 0.059 0.09 0.165 rg`,
    '0.886 0.91 0.941 RG 1 w 56 696 m 539 696 l S',
    text(56, 664, 16, 'What is new', true),
    ...[
      '-  A dark theme, switched from the header and remembered per visitor.',
      '-  The cards stack on narrow screens, below 640 pixels.',
      '-  The release notes start with the logo.',
    ].map((line, i) => text(64, 638 - i * 22, 12, line)),
    text(56, 548, 16, 'Upgrading', true),
    ...[
      'Nothing to build: copy the folder to the static host again.',
      'A visitor who picked the dark theme keeps it; everyone else starts light.',
    ].map((line, i) => text(56, 522 - i * 20, 12, line)),
    '0.937 0.965 1 rg 56 396 483 72 re f 0.145 0.388 0.922 rg 56 396 4 72 re f 0.059 0.09 0.165 rg',
    text(74, 446, 12, 'Tip', true),
    text(74, 426, 12, 'Open index.html in a browser to try both themes before you deploy.'),
    text(74, 408, 12, 'The switch is the button at the top right.'),
  ];
  const rows = [['Page', 'Size', 'Load time'], ['index.html', '1.2 kB', '40 ms'], ['styles.css', '0.9 kB', '12 ms'], ['app.js', '0.4 kB', '6 ms']];
  const page2 = [
    ...header(2),
    text(56, 740, 20, 'Sizes and load times', true),
    `0.4 0.45 0.55 rg ${text(56, 716, 12, 'Measured on a phone over 4G, cache empty.')} 0.059 0.09 0.165 rg`,
    '0.886 0.91 0.941 rg 56 668 483 28 re f 0.059 0.09 0.165 rg',
    ...rows.flatMap((row, r) => row.map((cell, c) => text(68 + c * 160, 677 - r * 28, 12, cell, r === 0))),
    '0.886 0.91 0.941 RG 1 w',
    ...[0, 1, 2, 3, 4].map(r => `56 ${696 - r * 28} m 539 ${696 - r * 28} l S`),
    text(56, 540, 16, 'Next', true),
    ...[
      '-  A print stylesheet for the release notes.',
      '-  Smaller logo: an SVG of under 500 bytes.',
    ].map((line, i) => text(64, 514 - i * 22, 12, line)),
  ];
  const objects = [
    '<< /Type /Catalog /Pages 2 0 R >>',
    '<< /Type /Pages /Kids [5 0 R 7 0 R] /Count 2 >>',
    '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>',
    '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>',
  ];
  for (const content of [page1, page2]) {
    const n = objects.length + 1;
    objects.push(`<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents ${n + 1} 0 R >>`);
    const stream = content.join('\n');
    objects.push(`<< /Length ${Buffer.byteLength(stream)} >>\nstream\n${stream}\nendstream`);
  }
  let pdf = '%PDF-1.4\n';
  const offsets = objects.map((object, i) => {
    const at = Buffer.byteLength(pdf);
    pdf += `${i + 1} 0 obj\n${object}\nendobj\n`;
    return at;
  });
  const xref = Buffer.byteLength(pdf);
  pdf += `xref\n0 ${objects.length + 1}\n0000000000 65535 f \n${offsets.map(at => `${String(at).padStart(10, '0')} 00000 n \n`).join('')}`;
  pdf += `trailer\n<< /Size ${objects.length + 1} /Root 1 0 R >>\nstartxref\n${xref}\n%%EOF\n`;
  return pdf;
};

export const createProject = async (dir, home) => {
  const write = async (file, text) => {
    await mkdir(path.dirname(path.join(dir, file)), {recursive: true});
    await writeFile(path.join(dir, file), text);
  };
  const git = (args, date) => execFileSync('git', ['-c', 'init.defaultBranch=main', '-c', 'commit.gpgsign=false', ...args], {
    cwd: dir, stdio: 'ignore',
    env: {PATH: process.env.PATH, HOME: home, GIT_AUTHOR_NAME: 'my-app', GIT_AUTHOR_EMAIL: 'dev@example.com',
      GIT_COMMITTER_NAME: 'my-app', GIT_COMMITTER_EMAIL: 'dev@example.com', GIT_AUTHOR_DATE: date, GIT_COMMITTER_DATE: date},
  });
  for (const [file, text] of Object.entries(projectFiles)) await write(file, text);
  git(['init', '-q']);
  git(['add', '-A']);
  git(['commit', '-q', '-m', 'Add the page, its styles and the theme switch'], '2026-01-05T10:00:00Z');
  await write('docs/notes.md', notes);
  await write('docs/release-1.1.0.pdf', releasePDF());
  git(['add', '-A']);
  git(['commit', '-q', '-m', 'Write the release notes for 1.1.0'], '2026-01-06T09:30:00Z');
  await write('README.md', projectFiles['README.md']
    .replace('A one-page site that the agent works on in the AgentAPI screenshots.', 'A one-page site with a light and a dark theme.')
    + '\n## Deploy\n\nCopy the folder to any static host; there is nothing to build.\n');
  await write('styles.css', projectFiles['styles.css'] + '@media (max-width: 640px) { .cards { grid-template-columns: 1fr; } }\n');
};

export const portFree = p => new Promise(resolve => {
  const socket = net.connect({host: '127.0.0.1', port: p});
  socket.once('connect', () => { socket.destroy(); resolve(false); });
  socket.once('error', () => resolve(true));
});


export const servers = [];
// A small seeded random number generator (mulberry32), so the made-up history is the same on
// every run.
export const seeded = seed => () => {
  seed = (seed + 0x6d2b79f5) | 0;
  let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
};
// historyDays is how far back the made-up usage goes: the logs of the hub's demo instances and the
// stand-in launcher's report, which the hub backfills its usage history (Trends) from.
export const historyDays = 42;
// callsPerDay spreads about perWeek calls a week over the days of the last historyDays days, today
// first: fewer at weekends and fewer the further back, as a team's work grows.
export const callsPerDay = (perWeek, random) => Array.from({length: historyDays}, (_, ago) => {
  const day = new Date(Date.now() - ago * 86_400_000).getUTCDay();
  const weight = (day === 0 || day === 6 ? 0.25 : 1.2) * (1 - 0.5 * ago / historyDays) * (0.6 + 0.8 * random());
  return Math.round(perWeek / 7 * weight);
});

// seedClaudeLog writes a Claude Code session log for cwd under home, with
// about calls model calls a week over the last historyDays days, so the
// summary has a spend to show and GET /spend/history the days before.
export async function seedClaudeLog(home, cwd, calls) {
  const dir = path.join(home, '.claude', 'projects', cwd.replace(/[^A-Za-z0-9]/g, '-'));
  await mkdir(dir, {recursive: true});
  const session = '11111111-1111-4111-8111-' + String(calls).padStart(12, '0');
  const random = seeded(calls);
  const at = (hoursAgo) => new Date(Date.now() - hoursAgo * 3600_000).toISOString();
  const replies = [];
  for (const [ago, count] of callsPerDay(calls, random).entries()) {
    for (let i = 0; i < count; i++) {
      // Today's calls in the hours before now; a day before, anywhere in it.
      const hoursAgo = ago * 24 + (ago === 0 ? 0.1 + random() * 8 : random() * 24);
      replies.push({hoursAgo, model: random() < 0.75 ? 'claude-opus-5-5' : 'claude-sonnet-5-5'});
    }
  }
  replies.sort((a, b) => b.hoursAgo - a.hoursAgo);
  const lines = [{type: 'user', uuid: 'u0', sessionId: session, cwd, timestamp: at(historyDays * 24), message: {role: 'user', content: 'Work on the service'}}];
  for (const [i, {hoursAgo, model}] of replies.entries()) {
    lines.push({type: 'assistant', uuid: `a${i}`, requestId: `req_${i}`, sessionId: session, cwd, timestamp: at(hoursAgo),
      message: {model, id: `msg_${i}`, type: 'message', role: 'assistant', content: [{type: 'text', text: 'ok'}],
        usage: {input_tokens: 2000, cache_read_input_tokens: 400000, cache_creation_input_tokens: 20000, output_tokens: 8000}}});
  }
  await writeFile(path.join(dir, `${session}.jsonl`), lines.map(line => JSON.stringify(line)).join('\n') + '\n');
}

export const startServer = (name, cwd, env, args, program = binary) => startProcess(name, cwd, env,
  ['server', '--bind', '127.0.0.1', '--allowed-hosts', 'localhost,127.0.0.1', ...args], program);
export const startProcess = (name, cwd, env, args, program = binary) => {
  const child = spawn(program, args, {
    cwd, env, stdio: ['ignore', 'ignore', 'pipe'],
  });
  let log = '';
  child.stderr.on('data', chunk => { log = (log + chunk).slice(-4000); });
  const exited = new Promise(resolve => child.once('exit', resolve));
  servers.push({name, child, exited, log: () => log});
};

// seedHubDatabase gives the hub's database next to state what a demo can't run long enough to have:
// a first start of the hub (with args) makes it, and seed writes its rows through node:sqlite once
// that hub stopped.
export const seedHubDatabase = async (cwd, env, state, args, seed) => {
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

export const poll = async (check, label, ms = 40_000) => {
  const deadline = Date.now() + ms;
  do {
    if (await check().catch(() => false)) return;
    await new Promise(resolve => setTimeout(resolve, 150));
  } while (Date.now() < deadline);
  throw new Error(`Timed out waiting for ${label}`);
};
export const client = base => {
  const request = async (route, method = 'GET', body) => {
    const response = await fetch(`${base}${route}`, {method,
      headers: body === undefined ? undefined : {'Content-Type': 'application/json'},
      body: body === undefined ? undefined : JSON.stringify(body)});
    if (!response.ok) throw new Error(`${method} ${route}: ${response.status}`);
    const text = await response.text();
    return text ? JSON.parse(text) : undefined;
  };
  const status = () => request('/status');
  const idle = () => poll(async () => {
    const state = await status();
    return state.status === 'stable' && state.lifecycle === 'ready' && !state.pending_requests;
  }, 'the agent to finish');
  const send = async content => {
    const before = (await status()).turn;
    await request('/message', 'POST', {content, type: 'user'});
    await poll(async () => (await status()).turn > before, 'a new turn');
  };
  const pending = kind => poll(async () => (await request('/requests')).requests.some(r => r.kind === kind && r.status === 'pending'), `a ${kind} request`);
  return {base, request, status, idle, send, pending};
};

// GIFs and videos. Headless Chromium draws no mouse pointer, so the pages recorded get one that
// follows the mouse and shows clicks.
export const pointerScript = () => {
  const install = () => {
    if (document.getElementById('docs-pointer')) return;
    const style = document.createElement('style');
    style.textContent = `#docs-pointer{position:fixed;left:0;top:0;width:22px;height:22px;margin:-11px 0 0 -11px;border-radius:50%;
      background:rgba(37,99,235,.25);border:2px solid rgba(37,99,235,.9);pointer-events:none;z-index:2147483647;
      transition:transform .12s ease-out,background .12s}#docs-pointer.down{transform:scale(.7);background:rgba(37,99,235,.55)}`;
    document.head.appendChild(style);
    const dot = document.createElement('div');
    dot.id = 'docs-pointer';
    dot.style.display = 'none';
    document.body.appendChild(dot);
    addEventListener('mousemove', (event) => { dot.style.display = 'block'; dot.style.left = `${event.clientX}px`; dot.style.top = `${event.clientY}px`; }, true);
    addEventListener('mousedown', () => dot.classList.add('down'), true);
    addEventListener('mouseup', () => dot.classList.remove('down'), true);
  };
  if (document.readyState === 'loading') addEventListener('DOMContentLoaded', install);
  else install();
};
// Moves the pointer to the middle of locator in steps, so a recording shows where it goes, and
// clicks.
export const tap = async (page, locator) => {
  // A key far along the terminal's key bar is scrolled to first, as on a phone.
  await locator.scrollIntoViewIfNeeded();
  const box = await locator.boundingBox();
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2, {steps: 14});
  await page.waitForTimeout(160);
  await page.mouse.down();
  await page.waitForTimeout(90);
  await page.mouse.up();
  await page.waitForTimeout(160);
};
export const typeSlowly = (page, text) => page.keyboard.type(text, {delay: 28});

export const contextOptions = {deviceScaleFactor: 1, colorScheme: 'light', locale: 'en-US', timezoneId: 'UTC', reducedMotion: 'reduce'};

// A hub watching nine demo instances, which join it as agentapi hub join --code has them do, posing
// as the agents they'd be: one asks for an approval, one asks questions, one needs a login, one hit
// its usage limit, one works, one finished a task nobody saw, one is idle, one stopped and one was
// killed, so the hub can't reach it. The one that asks questions runs the older binary, if there is
// one. Two first get a task that makes the demo act out protocol drift ("drift"), so the hub has
// some to show. The hub listens on hubPort and the instances on the nine ports from instancePort.
export const hubSetup = [
  {name: 'checkout-api', type: 'claude', group: 'Client work', message: 'Deploy the release: approve', wait: 'approval', calls: 60},
  {name: 'marketing-site', type: 'codex', group: 'Client work', message: 'ask me about the launch copy', wait: 'question', older: true, drift: true},
  {name: 'mobile-app', type: 'agy', group: 'Client work', message: 'Check the login'},
  {name: 'data-pipeline', type: 'claude', group: 'Internal', message: 'Rebuild the nightly aggregates; limit', calls: 180, drift: true},
  {name: 'billing-service', type: 'claude', group: 'Internal', calls: 25},
  {name: 'design-system', type: 'pi', group: 'Internal', message: 'Refactor the button tokens and update the docs', idle: true},
  {name: 'docs', type: 'custom'},
  {name: 'legacy-cms', type: 'custom'},
  {name: 'prototype-2025', type: 'custom'},
];
export const hubToken = 'docs-token';

// signEvent posts a webhook.test event to the hub's /hooks from machine, signed with its key as
// agentapi signs its events (instanceapi.Sign).
const signEvent = (api, key, machine) => signedPost(api, key, machine, '/hooks', 'webhook.test',
  {id: `docs-check-${crypto.randomUUID()}`, type: 'webhook.test', created_at: new Date().toISOString(),
    instance: {id: 'agentapi-hub-join-check', hostname: machine}});
const signedPost = async (api, key, machine, route, event, data) => {
  const body = JSON.stringify(data);
  const timestamp = String(Math.floor(Date.now() / 1000));
  const signature = 'sha256=' + crypto.createHmac('sha256', key).update(`${timestamp}.${body}`).digest('hex');
  const response = await fetch(`${api}${route}`, {method: 'POST', body, headers: {'Content-Type': 'application/json',
    'X-AgentAPI-Event': event, 'X-AgentAPI-Timestamp': timestamp, 'X-AgentAPI-Signature-256': signature}});
  if (!response.ok) throw new Error(`the hub refused ${machine}'s signed request: ${response.status} ${await response.text()}`);
};
// enrollMachine trades a join code for machine's own key, as agentapi hub join --code does
// (instanceapi.DeriveMachineKey): an X25519 exchange, the key derived with HKDF-SHA256 on both sides.
const enrollMachine = async (api, code, machine) => {
  const own = crypto.generateKeyPairSync('x25519');
  const raw = key => Buffer.from(key.export({format: 'jwk'}).x, 'base64url');
  const ownPub = raw(own.publicKey);
  const response = await fetch(`${api}/api/machines/enroll`, {method: 'POST', headers: {'Content-Type': 'application/json'},
    body: JSON.stringify({code, machine, public_key: ownPub.toString('base64url')})});
  if (!response.ok) throw new Error(`the hub refused to enroll ${machine}: ${response.status} ${await response.text()}`);
  const answer = await response.json();
  const hubPub = Buffer.from(answer.public_key, 'base64url');
  const hubKey = crypto.createPublicKey({key: {kty: 'OKP', crv: 'X25519', x: answer.public_key}, format: 'jwk'});
  const shared = crypto.diffieHellman({privateKey: own.privateKey, publicKey: hubKey});
  const info = Buffer.concat([Buffer.from(`agentapi machine key v1\0${machine}\0`), ownPub, hubPub]);
  const key = 'amk1_' + Buffer.from(crypto.hkdfSync('sha256', shared, Buffer.alloc(0), info, 32)).toString('base64url');
  const fingerprint = crypto.createHash('sha256').update(key).digest('hex').slice(0, 16);
  if (fingerprint !== answer.fingerprint) throw new Error(`the hub derived another key for ${machine}`);
  return key;
};
// accountID is an account's ID as agentstate.AccountID makes it.
const accountID = (agent, ...ids) => crypto.createHash('sha256').update([agent, ...ids].join('\0')).digest('hex').slice(0, 32);
const hour = 3600_000;
// limitSamples are the samples the hub would have taken of windows ({start, length, peak}) until
// then: each used more every step until its peak at its reset, as the agents' reports say it.
const limitSamples = (windows, step, until) => windows.flatMap(({start, length, peak}) => {
  const samples = [];
  const steps = Math.max(1, Math.floor(length / step) - 1);
  for (let s = 1; s <= steps && start + s * step <= until; s++) {
    const used = Math.round(peak * s / steps);
    samples.push({observed: start + s * step, used, reset: start + length, status: used >= 80 ? 'allowed_warning' : 'allowed'});
  }
  return samples;
});
// seedLimits writes into the hub's database the usage limits of the subscription accounts as a hub
// that watched them for two weeks keeps them, which a demo can't run long enough to have:
// - demo@example.com, the account native-demo reports: its windows' samples of the last 14 days, to
//   which the demo instances add today's;
// - team@example.com, a Claude Code account two agents on dev-2 and dev-3 used five minutes ago,
//   its 5-hour limit at 86%;
// - ops@example.com, a Codex account last reported two days ago, stale.
const seedLimits = (db, now) => {
  const random = seeded(14);
  const account = db.prepare('INSERT INTO limit_accounts (id, record) VALUES (?, ?)');
  const sample = db.prepare('INSERT INTO limit_samples (account_id, limit_id, observed_at, used_percent, resets_at, status) VALUES (?, ?, ?, ?, ?, ?)');
  const day = 24 * hour;
  const from = now - 14 * day;
  const dayStart = t => t - t % day;
  // Two 5-hour windows on a working day, from 09:00 and 14:00 UTC, over before until.
  const fiveHour = (until, scale) => {
    const windows = [];
    for (let start = dayStart(from); start < until; start += day) {
      if (new Date(start).getUTCDay() % 6 === 0) continue;
      for (const at of [9, 14]) {
        const peak = Math.round(scale * (25 + 70 * random()));
        if (start + at * hour >= from && start + (at + 5) * hour <= until) windows.push({start: start + at * hour, length: 5 * hour, peak});
      }
    }
    return limitSamples(windows, hour / 2, until);
  };
  // Weekly windows up to the one that resets at reset, peaks the oldest first.
  const weekly = (until, reset, peaks) => limitSamples(peaks.map((peak, i) => ({start: reset - (peaks.length - i) * 7 * day, length: 7 * day, peak})), 6 * hour, until)
    .filter(s => s.observed >= from);
  const write = (id, identity, users, windows, samples, seen) => {
    account.run(id, JSON.stringify({identity, users, seen: new Date(seen).toISOString(),
      windows: windows.map(({current, ...w}) => ({...w, ...current}))}));
    for (const [limit, list] of Object.entries(samples)) {
      for (const s of list) sample.run(id, limit, Math.floor(s.observed / 1000), s.used, Math.floor(s.reset / 1000), s.status);
    }
  };
  const iso = t => new Date(t).toISOString();
  // demo@example.com: the windows the demo reports (lib/native/demo), known from their samples
  // until an instance reports them; its weekly limit resets in four days.
  const demoReset = Math.floor((now + 4 * day) / hour) * hour;
  write(accountID('custom', 'demo'), {agent: 'custom', label: 'demo@example.com', email: 'demo@example.com', plan: 'max'}, [],
    [{id: 'five_hour', label: '5-hour limit', seconds: 18000}, {id: 'seven_day', label: 'Weekly limit', seconds: 604800}],
    {five_hour: fiveHour(now - 6 * hour, 1), seven_day: weekly(now - hour, demoReset, [40, 74, 68, 18])}, now - 6 * hour);
  // team@example.com: two agents on it as work; close to its 5-hour limit.
  const teamSeen = now - 5 * 60_000;
  const teamFive = fiveHour(now - 6 * hour, 0.8);
  const teamReset = Math.floor((now + 2 * hour + 10 * 60_000) / 60_000) * 60_000;
  teamFive.push(...[18, 41, 63, 77, 86].map((used, i) => ({observed: teamSeen - (4 - i) * 30 * 60_000, used, reset: teamReset,
    status: used >= 80 ? 'allowed_warning' : 'allowed'})));
  const teamWeekReset = Math.floor((now + 2 * day + 7 * hour) / hour) * hour;
  const teamWeek = weekly(teamSeen, teamWeekReset, [52, 81, 77, 61]);
  write(accountID('claude', 'team'), {agent: 'claude', label: 'team@example.com', email: 'team@example.com', organization: 'Example Team', plan: 'team'},
    [{id: 'dev-2:3284', name: 'api-gateway', hostname: 'dev-2', account: 'work', seen: iso(teamSeen)},
      {id: 'dev-3:3284', name: 'search-indexer', hostname: 'dev-3', account: 'work', seen: iso(teamSeen)}],
    [{id: 'five_hour', label: '5-hour limit', seconds: 18000, current: {used_percent: 86, resets_at: iso(teamReset), status: 'allowed_warning', observed: iso(teamSeen), from: 'dev-2:3284'}},
      {id: 'seven_day', label: 'Weekly limit', seconds: 604800, current: {used_percent: teamWeek.at(-1).used, resets_at: iso(teamWeekReset), status: 'allowed', observed: iso(teamSeen), from: 'dev-2:3284'}}],
    {five_hour: teamFive, seven_day: teamWeek}, teamSeen);
  // ops@example.com: a Codex account no agent reported for two days.
  const opsSeen = now - 2 * day - 3 * hour;
  const opsFive = fiveHour(opsSeen, 0.5);
  const opsWeekReset = Math.floor((now + 3 * day) / hour) * hour;
  const opsWeek = weekly(opsSeen, opsWeekReset, [35, 58, 47, 72]);
  write(accountID('codex', 'ops'), {agent: 'codex', label: 'ops@example.com', email: 'ops@example.com', plan: 'plus'},
    [{id: 'old-laptop:3284', name: 'nightly-reports', hostname: 'old-laptop', seen: iso(opsSeen)}],
    [{id: 'primary', label: '5-hour limit', seconds: 18000, current: {used_percent: opsFive.at(-1)?.used ?? 34, resets_at: iso(opsFive.at(-1)?.reset ?? opsSeen), observed: iso(opsSeen), from: 'old-laptop:3284'}},
      {id: 'secondary', label: 'Weekly limit', seconds: 604800, current: {used_percent: opsWeek.at(-1).used, resets_at: iso(opsWeekReset), observed: iso(opsSeen), from: 'old-laptop:3284'}}],
    {primary: opsFive, secondary: opsWeek}, opsSeen);
};

// scopeOf is a made-up spend scope, a hash as the agents' scopes are.
const scopeOf = (...parts) => crypto.createHash('sha256').update(parts.join('\0')).digest('hex').slice(0, 32);
// launcherScopes are the sessions the stand-in launcher of dev-2 reports, run outside Tendyard
// there: Claude Code in infra-scripts and Codex in research-notes, each call at the list prices of
// lib/pricing/prices.json.
const launcherScopes = [
  {scope: scopeOf('dev-2', 'claude', 'infra-scripts'), agent: 'claude', directory: 'infra-scripts', perWeek: 70, seed: 21,
    models: ['claude-opus-5-5', 'claude-sonnet-5-5'], tokens: {input: 3000, output: 9000, cache_write: 30000, cache_read: 350000}},
  {scope: scopeOf('dev-2', 'codex', 'research-notes'), agent: 'codex', directory: 'research-notes', perWeek: 90, seed: 22,
    models: ['gpt-6.1-sol'], tokens: {input: 4000, output: 7000, cache_write: 0, cache_read: 150000}},
];
// launcherUsage is the report of dev-2's launcher at now (hostapi.UsageReport): each scope's last 24
// hours, 7 days and 48 hours by model, and its days before the hub's backfill time when the hub
// asked for them (backfill).
const launcherUsage = (now, backfill = new Map()) => {
  const prices = JSON.parse(readFileSync(path.join(repo, 'lib', 'pricing', 'prices.json'), 'utf8'));
  const cost = (model, t) => (t.input * prices[model].input + t.output * prices[model].output +
    t.cache_write * prices[model].cache_write + t.cache_read * prices[model].cache_read) / 1e6;
  const tokens = () => ({input: 0, output: 0, cache_write: 0, cache_read: 0, total: 0});
  const add = (into, t) => { for (const k of Object.keys(t)) into[k] += t[k]; into.total += t.input + t.output + t.cache_write + t.cache_read; };
  const round = usd => Math.round(usd * 1e6) / 1e6;
  const scopes = [];
  for (const s of launcherScopes) {
    const random = seeded(s.seed);
    const calls = [];
    for (const [ago, count] of callsPerDay(s.perWeek, random).entries()) {
      for (let i = 0; i < count; i++) {
        const at = now - (ago * 24 + (ago === 0 ? 0.1 + random() * 8 : random() * 24)) * hour;
        calls.push({at, model: s.models[Math.floor(random() * s.models.length)]});
      }
    }
    const figures = (keyOf, keep) => {
      const by = new Map();
      for (const call of calls.filter(keep)) {
        const key = keyOf(call.at);
        if (!by.has(key)) by.set(key, {usd: 0, tokens: tokens(), models: new Map()});
        const entry = by.get(key);
        entry.usd += cost(call.model, s.tokens);
        add(entry.tokens, s.tokens);
        if (!entry.models.has(call.model)) entry.models.set(call.model, {provider: 'default', model: call.model, usd: 0, tokens: tokens()});
        const model = entry.models.get(call.model);
        model.usd += cost(call.model, s.tokens);
        add(model.tokens, s.tokens);
      }
      return [...by].sort(([a], [b]) => (a < b ? -1 : 1)).map(([key, entry]) => ({key, usd: round(entry.usd), tokens: entry.tokens,
        models: [...entry.models.values()].sort((a, b) => a.model.localeCompare(b.model)).map(m => ({...m, usd: round(m.usd)}))}));
    };
    const sum = since => {
      const total = {usd: 0, tokens: tokens()};
      for (const call of calls.filter(call => call.at >= since)) {
        total.usd += cost(call.model, s.tokens);
        add(total.tokens, s.tokens);
      }
      return total;
    };
    const day = sum(now - 24 * hour);
    const week = sum(now - 7 * 24 * hour);
    const report = {scope: s.scope, agent: s.agent, directory: s.directory, day_usd: Math.round(day.usd * 100) / 100,
      week_usd: Math.round(week.usd * 100) / 100, day_tokens: day.tokens, week_tokens: week.tokens,
      hours: figures(at => new Date(at - at % hour).toISOString(), call => call.at >= now - now % hour - 47 * hour)
        .map(({key, ...h}) => ({hour: key, ...h}))};
    if (backfill.has(s.scope)) {
      const before = backfill.get(s.scope);
      report.days = figures(at => new Date(at).toISOString().slice(0, 10), call => call.at < before).map(({key, ...d}) => ({date: key, ...d}));
    }
    scopes.push(report);
  }
  return {machine: 'dev-2', scopes};
};
// reportUsage posts dev-2's usage report to the hub, signed with its own key as the launcher signs it
// (instanceapi.SignRequest), and then the days of the scopes the hub asks for.
const reportUsage = async (api, key) => {
  const post = async report => {
    const body = JSON.stringify(report);
    const timestamp = String(Math.floor(Date.now() / 1000));
    const signature = 'sha256=' + crypto.createHmac('sha256', key).update(`${timestamp}.${body}`).digest('hex');
    const response = await fetch(`${api}/api/usage/report`, {method: 'POST', body, headers: {'Content-Type': 'application/json',
      'X-AgentAPI-Event': 'usage.report', 'X-AgentAPI-Timestamp': timestamp, 'X-AgentAPI-Signature-256': signature,
      'X-AgentAPI-Delivery': crypto.randomUUID(), 'X-AgentAPI-Instance': 'host~dev-2'}});
    if (!response.ok) throw new Error(`the hub refused dev-2's usage report: ${response.status} ${await response.text()}`);
    return response.json();
  };
  const answer = await post(launcherUsage(Date.now()));
  if (answer.refused?.length) throw new Error(`the hub refused dev-2's scopes ${answer.refused.join(', ')}`);
  if (answer.backfill?.length) {
    const backfill = new Map(answer.backfill.map(b => [b.scope, Date.parse(b.before)]));
    const report = launcherUsage(Date.now(), backfill);
    await post({...report, scopes: report.scopes.filter(s => backfill.has(s.scope))});
  }
};

// The Insights card's weeks, which a demo can't live through. Each day's counts come from a seeded
// random walk: fewer at weekends and further back. Some features never show up, for the card's
// unused ones.
const insightsDays = 45;
const insightsDayWeight = (ago, random) => {
  const weekday = new Date(Date.now() - ago * 86_400_000).getUTCDay();
  return (weekday === 0 || weekday === 6 ? 0.2 : 1) * (1 - 0.35 * ago / insightsDays) * (0.7 + 0.6 * random());
};
// A count of about mean, rounded at random so the rare ones show up now and then.
const insightsCount = (mean, random) => Math.floor(mean + random());
// The chat's events by day: [name, properties, how many on a weekday, share on a phone]. Each
// splits into phone and desktop, and into the chat in the hub's frame or on its own page.
const chatUse = [
  ['composer.send', {variant: 'direct', result: 'done'}, 32, 0.3],
  ['composer.send', {variant: 'queued', result: 'done'}, 6, 0.25],
  ['composer.send', {variant: 'direct', result: 'error', error: 'network'}, 0.3, 0.7],
  ['composer.steer', {result: 'done'}, 2.5, 0.2],
  ['composer.attach', {variant: 'image', result: 'done'}, 2.2, 0.45],
  ['composer.attach', {variant: 'file', result: 'done'}, 0.9, 0.1],
  ['composer.attach', {variant: 'image', result: 'error', error: 'too_large'}, 0.1, 0.8],
  ['file.open', {variant: 'text'}, 8, 0.15],
  ['file.open', {variant: 'markdown'}, 4.5, 0.35],
  ['file.open', {variant: 'diff'}, 5.5, 0.2],
  ['file.open', {variant: 'image'}, 0.9, 0.3],
  ['file.open', {variant: 'pdf'}, 0.25, 0.3],
  ['preview.open', {variant: 'html'}, 1.1, 0.2],
  ['preview.open', {variant: 'mermaid'}, 0.5, 0.3],
  ['changes.open', {}, 4.5, 0.25],
  ['changes.draft', {variant: 'commit', result: 'done'}, 1.5, 0.2],
  ['changes.draft', {variant: 'pr', result: 'done'}, 0.5, 0.1],
  ['changes.draft', {variant: 'commit', result: 'error', error: 'busy'}, 0.12, 0.3],
  ['changes.commit', {variant: 'commit'}, 1.2, 0.25],
  ['changes.commit', {variant: 'pr'}, 0.4, 0.1],
  ['terminal.open', {}, 1.4, 0.1],
  ['settings.change', {variant: 'model', result: 'done'}, 0.7, 0.2],
  ['settings.change', {variant: 'effort', result: 'done'}, 0.5, 0.3],
  ['settings.change', {variant: 'permission_mode', result: 'done'}, 0.45, 0.4],
  ['settings.change', {variant: 'account', result: 'done'}, 0.12, 0.2],
  ['sessions.resume', {variant: 'resume', result: 'done'}, 0.45, 0.2],
  ['sessions.resume', {variant: 'fork', result: 'done'}, 0.12, 0],
  ['copy.markdown', {}, 2, 0.2],
  ['usage.open', {}, 0.5, 0.5],
  ['request.answer', {variant: 'approval', result: 'approve'}, 5.5, 0.55],
  ['request.answer', {variant: 'approval', result: 'deny'}, 0.6, 0.4],
  ['request.answer', {variant: 'question', result: 'answer'}, 1.4, 0.5],
  ['request.answer', {variant: 'plan', result: 'approve'}, 0.55, 0.35],
  ['error.shown', {variant: 'toast', error: 'network'}, 0.35, 0.75],
  ['error.shown', {variant: 'toast', error: 'conflict'}, 0.12, 0.3],
  ['error.shown', {variant: 'banner', error: 'server'}, 0.06, 0.3],
];
// The hub page's events by day, the same way (the hub's page runs on its own, never framed).
const hubUse = [
  ['hub.open_agent', {agent: 'claude'}, 9, 0.35],
  ['hub.open_agent', {agent: 'codex'}, 4, 0.35],
  ['hub.open_agent', {agent: 'pi'}, 1.2, 0.3],
  ['hub.open_agent', {agent: 'agy'}, 0.8, 0.3],
  ['hub.filter', {variant: 'needs-you'}, 2.5, 0.6],
  ['hub.filter', {variant: 'working'}, 0.8, 0.3],
  ['hub.filter', {variant: 'all'}, 1.2, 0.4],
  ['hub.filter', {variant: 'agent'}, 0.4, 0.1],
  ['hub.pin', {variant: 'pin'}, 0.15, 0.2],
  ['hub.pin', {variant: 'unpin'}, 0.05, 0.2],
  ['hub.trends_range', {variant: '30d'}, 0.4, 0],
  ['hub.trends_by', {variant: 'agent'}, 0.3, 0],
  ['hub.trends_by', {variant: 'model'}, 0.2, 0],
  ['hub.card_fold', {variant: 'fold'}, 0.25, 0.3],
  ['hub.settings_tab', {variant: 'favorites'}, 0.15, 0.2],
  ['hub.settings_tab', {variant: 'machines'}, 0.08, 0],
  ['hub.update', {variant: 'all', result: 'done'}, 0.07, 0],
  ['hub.update', {variant: 'one', result: 'error', error: 'download'}, 0.03, 0],
  ['error.shown', {variant: 'toast', error: 'network'}, 0.1, 0.8],
];
// The dialogs: [dialog, surface, opened on a weekday, share on a phone, done, cancelled, failed (with
// its error)]; the ends split each day's openings.
const dialogUse = [
  ['earlier_sessions', 'chat', 1.2, 0.2, 0.7, 0.3],
  ['add_account', 'chat', 0.15, 0, 0.6, 0.3, 'refused'],
  ['webhook', 'chat', 0.1, 0, 0.8, 0.2],
  ['join_hub', 'chat', 0.08, 0, 0.75, 0.25],
  ['hub_add_instance', 'hub', 0.25, 0, 0.7, 0.2, 'network'],
  ['hub_settings', 'hub', 0.6, 0.25, 0.85, 0.15],
  ['hub_update', 'hub', 0.2, 0, 0.75, 0.15, 'download'],
  ['hub_wrapped', 'hub', 0.1, 0.4, 1, 0],
];
// What the instances saw of their agents: [name, properties, per weekday], by agent type.
const instanceUse = {
  claude: [
    ['agent.limit_stop', {}, 0.12], ['agent.turn_failed', {}, 0.15], ['agent.error', {variant: 'warning'}, 0.4],
    ['agent.error', {variant: 'error'}, 0.15], ['agent.restart', {variant: 'restarting'}, 0.08],
    ['agent.login_required', {}, 0.04], ['agent_cli.update', {result: 'done'}, 0.15],
    ['instance.update', {result: 'done'}, 0.08], ['instance.update', {result: 'error', error: 'download'}, 0.015],
  ],
  codex: [
    ['agent.limit_stop', {}, 0.05], ['agent.turn_failed', {}, 0.1], ['agent.error', {variant: 'warning'}, 0.2],
    ['agent.restart', {variant: 'exited'}, 0.04], ['agent_cli.update', {result: 'done'}, 0.1],
    ['agent_cli.update', {result: 'error', error: 'install'}, 0.02], ['instance.update', {result: 'done'}, 0.05],
  ],
  pi: [['agent.turn_failed', {}, 0.04], ['agent.error', {variant: 'warning'}, 0.08], ['instance.update', {result: 'done'}, 0.03]],
  agy: [['agent.error', {variant: 'error'}, 0.05], ['agent.login_required', {}, 0.03], ['instance.update', {result: 'done'}, 0.02]],
};
// How long the requests waited, by kind and the device of the chat that answered: [kind, result,
// per weekday, median seconds on a desktop, on a phone]. A phone answers later, from a push.
const waitUse = [
  ['approval', 'approve', 6, 20, 150],
  ['approval', 'deny', 0.6, 45, 240],
  ['question', 'answer', 1.4, 70, 300],
  ['plan', 'approve', 0.55, 150, 420],
  ['approval', 'cancel', 0.2, 600, 600],
];
const insightsBounds = [1_000, 5_000, 15_000, 30_000, 60_000, 120_000, 300_000, 900_000, 3_600_000, 14_400_000];
const insightsDay = ago => new Date(Date.now() - ago * 86_400_000).toISOString().slice(0, 10);
// Adds count events with props to rows, each on a phone or a desktop, in the hub's frame or on its
// own page, at random by the shares.
const addUse = (rows, base, props, count, phoneShare, random, framedShare) => {
  const split = new Map();
  for (let i = 0; i < count; i++) {
    const device = random() < phoneShare ? 'phone' : 'desktop';
    const framed = framedShare === undefined ? undefined : random() < framedShare ? 'framed' : 'standalone';
    const key = `${device} ${framed}`;
    split.set(key, {device, framed, count: (split.get(key)?.count ?? 0) + 1});
  }
  for (const {device, framed, count: n} of split.values()) rows.push({...base, ...props, device, ...(framed ? {framed} : {}), count: n});
};
// Adds a day's openings of a dialog and how each ended, at random by the shares.
const addDialogs = (rows, base, [dialog, , perDay, phoneShare, done, cancelled, failed], weight, random, framedShare) => {
  const opened = insightsCount(perDay * weight, random);
  if (!opened) return;
  addUse(rows, base, {name: 'dialog.open', variant: dialog}, opened, phoneShare, random, framedShare);
  const ends = {done: 0, cancel: 0, error: 0};
  for (let i = 0; i < opened; i++) {
    const r = random();
    ends[r < done ? 'done' : r < done + cancelled || !failed ? 'cancel' : 'error']++;
  }
  for (const [result, n] of Object.entries(ends)) {
    if (n > 0) addUse(rows, base, {name: 'dialog.end', variant: dialog, result, ...(result === 'error' ? {error: failed} : {})}, n, phoneShare, random, framedShare);
  }
};
// insightsBatches are the chat's and the instances' days as their instances send them (insights.batch),
// a batch per stand-in instance and day.
const insightsBatches = () => {
  const random = seeded(73);
  const batches = [];
  for (let ago = insightsDays; ago >= 1; ago--) {
    const day = insightsDay(ago);
    const weight = insightsDayWeight(ago, random);
    for (const agent of ['claude', 'codex', 'pi', 'agy']) {
      const share = {claude: 0.55, codex: 0.3, pi: 0.1, agy: 0.05}[agent];
      const rows = [];
      const chat = {day, surface: 'chat'};
      for (const [name, props, perDay, phoneShare] of chatUse) {
        const n = insightsCount(perDay * share * weight, random);
        if (n) addUse(rows, chat, {name, ...props}, n, phoneShare, random, 0.7);
      }
      for (const dialog of dialogUse.filter(entry => entry[1] === 'chat')) addDialogs(rows, chat, dialog, weight * share, random, 0.7);
      for (const [name, props, perDay] of instanceUse[agent]) {
        const n = insightsCount(perDay * weight, random);
        if (n) rows.push({day, surface: 'instance', name, agent, ...props, count: n});
      }
      for (const [kind, result, perDay, desktopSeconds, phoneSeconds] of waitUse) {
        const n = insightsCount(perDay * share * weight, random);
        // Each answer's wait, log-normal about the device's median; a withdrawn one has no device.
        const byDevice = new Map();
        for (let i = 0; i < n; i++) {
          const device = result === 'cancel' ? '' : random() < 0.45 ? 'phone' : 'desktop';
          const median = device === 'phone' ? phoneSeconds : desktopSeconds;
          const normal = Math.sqrt(-2 * Math.log(1 - random())) * Math.cos(2 * Math.PI * random());
          const ms = Math.round(median * 1000 * Math.exp(0.9 * normal));
          const figures = byDevice.get(device) ?? {count: 0, sum_ms: 0, buckets: Array(insightsBounds.length + 1).fill(0)};
          figures.count++;
          figures.sum_ms += ms;
          const bucket = insightsBounds.findIndex(bound => ms <= bound);
          figures.buckets[bucket === -1 ? insightsBounds.length : bucket]++;
          byDevice.set(device, figures);
        }
        for (const [device, figures] of byDevice) {
          rows.push({day, surface: 'instance', name: 'request.wait', agent, variant: kind, result,
            ...(device ? {device, framed: random() < 0.7 ? 'framed' : 'standalone'} : {}), ...figures});
        }
      }
      const port = 3284 + ['claude', 'codex', 'pi', 'agy'].indexOf(agent);
      if (rows.length) batches.push({instance: {id: `dev-2:${port}`, hostname: 'dev-2', server_id: `demo-${agent}`, agent_type: agent}, rows});
    }
  }
  return batches;
};
// sendInsights posts the batches to the hub's webhook, each signed with dev-2's key as its instance
// signs it.
const sendInsights = async (api, key) => {
  for (const {instance, rows} of insightsBatches()) {
    const body = JSON.stringify({id: `insights-${crypto.randomUUID()}`, type: 'insights.batch', created_at: new Date().toISOString(), instance, data: {rows}});
    const timestamp = String(Math.floor(Date.now() / 1000));
    const signature = 'sha256=' + crypto.createHmac('sha256', key).update(`${timestamp}.${body}`).digest('hex');
    const response = await fetch(`${api}/hooks`, {method: 'POST', body, headers: {'Content-Type': 'application/json',
      'X-AgentAPI-Event': 'insights.batch', 'X-AgentAPI-Timestamp': timestamp, 'X-AgentAPI-Signature-256': signature}});
    if (!response.ok) throw new Error(`the hub refused an insights batch: ${response.status} ${await response.text()}`);
    if (!(await response.json()).enabled) throw new Error('the hub keeps no insights');
  }
};
// seedHubInsights writes the hub page's days into the hub's database: the page sends its events to
// POST /api/insights, which counts them on the day they come.
const seedHubInsights = db => {
  const random = seeded(74);
  const insert = db.prepare(`INSERT INTO insights_days (day, name, surface, device, framed, agent, result, variant, error, count, sum_ms, buckets)
    VALUES (?, ?, 'hub', ?, '', ?, ?, ?, ?, ?, 0, '')
    ON CONFLICT (day, name, surface, device, framed, agent, result, variant, error) DO UPDATE SET count = count + excluded.count`);
  for (let ago = insightsDays; ago >= 1; ago--) {
    const weight = insightsDayWeight(ago, random);
    const rows = [];
    for (const [name, props, perDay, phoneShare] of hubUse) {
      const n = insightsCount(perDay * weight, random);
      if (n) addUse(rows, {}, {name, ...props}, n, phoneShare, random);
    }
    for (const dialog of dialogUse.filter(entry => entry[1] === 'hub')) addDialogs(rows, {}, dialog, weight, random);
    for (const r of rows) insert.run(insightsDay(ago), r.name, r.device, r.agent ?? '', r.result ?? '', r.variant ?? '', r.error ?? '', r.count);
  }
};

// seedHubTasks writes the task cards of the last days into the hub's database, as the demo's agents
// would have sent them: the demo's own replies say little. Each has the instance's name, the agent,
// its session's title, when it started (hours ago) and how long it took (minutes).
const demoTasks = [
  {name: 'billing-service', session: 'Invoice rounding', ago: 1.2, took: 7.4, usd: 0.84, prompt: 'Invoices with a discount are off by a cent. Find out why and fix it.',
    reply: 'The discount was rounded on **each line**, then the sum again. It is now rounded once, on the total.\n\n- `invoice/total.go`: adds the lines in tenths of a cent and rounds at the end\n- A test with the three invoices from the report, which failed before\n\n```sh\ngo test ./invoice/...\nok  \tbilling/invoice\t0.412s\n```\n\nInvoices sent before keep their totals. Do you want a script that lists the ones that are off?', verdict: 'accepted', note: 'List the old ones next week'},
  {name: 'checkout-api', session: 'Session expiry', ago: 3.1, took: 12, usd: 1.36, prompt: 'Customers get signed out in the middle of the checkout. Fix the login.',
    reply: 'The session ended an hour after the **login**, whatever the customer did since. It now ends an hour after their last request.'},
  {name: 'data-pipeline', session: 'Nightly aggregates', ago: 5.4, took: 21, usd: 2.1, status: 'limited', prompt: 'Rebuild the nightly aggregates for November', reply: 'Rebuilt the 1st to the 17th. The rest waits for the usage limit to reset.'},
  {name: 'marketing-site', session: 'Launch page', ago: 7.6, took: 4.5, usd: 0.31, verdict: 'redo', note: 'Too long for a phone', handed: true, prompt: 'Write the copy for the launch page', reply: 'The page has a headline, three benefits and a quote from the beta. The text is in `content/launch.md`.'},
  {name: 'marketing-site', session: 'Launch page', ago: 2.2, took: 2.5, usd: 0.12, handed: true, redoOf: 3, prompt: 'Too long for a phone', reply: 'Each benefit is one line now, and the quote moved below the button.'},
  {name: 'mobile-app', session: 'Release build', ago: 26, took: 2.2, status: 'failed', errors: ['API Error: 502 Bad Gateway. This is a server-side issue, usually temporary.'], prompt: 'Build the release for the beta testers'},
  {name: 'design-system', session: 'Button tokens', ago: 28.5, took: 9, usd: 0.47, verdict: 'accepted', prompt: 'Move the button colors into tokens', reply: 'The buttons read their colors from `tokens/button.json`. The docs page lists each token with a swatch.'},
  // Earlier ones, under the newest of their agents.
  {name: 'billing-service', session: 'Invoice rounding', ago: 2.3, took: 5.2, usd: 0.38, prompt: 'Add the tax number to the invoice footer', reply: 'The footer has the tax number, from the company settings.', verdict: 'accepted'},
  {name: 'billing-service', session: 'Invoice rounding', ago: 3.4, took: 3.1, status: 'failed', errors: ['API Error: 529 Overloaded. This is a server-side issue, usually temporary.'], prompt: 'List the invoices without a customer'},
  {name: 'billing-service', session: 'Monthly report', ago: 25, took: 14, usd: 1.02, handed: true, prompt: 'Send the monthly report as a PDF too', reply: 'The report goes out as a PDF next to the page. The text in it can be selected.'},
  {name: 'billing-service', session: 'Monthly report', ago: 49, took: 8, usd: 0.6, prompt: 'Sort the monthly report by customer', reply: 'The report is sorted by customer, then by date.'},
  {name: 'checkout-api', session: 'Session expiry', ago: 4.5, took: 6, usd: 0.52, prompt: 'Log why a payment was declined', reply: 'Each declined payment logs the code the bank gave, without the card.', verdict: 'accepted'},
  {name: 'checkout-api', session: 'Coupons', ago: 74, took: 19, usd: 1.7, prompt: 'Let a coupon run out on a date', reply: 'A coupon has an optional last day. The checkout says so when it is over.', verdict: 'accepted'},
  {name: 'data-pipeline', session: 'Nightly aggregates', ago: 30, took: 11, usd: 0.95, prompt: 'Why did the import of the 30th stop?', reply: 'One file had a column more. The import now names the file and goes on with the rest.'},
  {name: 'data-pipeline', session: 'Nightly aggregates', ago: 98, took: 24, usd: 2.4, prompt: 'Move the aggregates to the new table', reply: 'The aggregates are written to the new table, and the old one is read only.'},
  {name: 'design-system', session: 'Button tokens', ago: 52, took: 13, usd: 0.7, prompt: 'Add a dark variant of the cards', reply: 'The cards read their colors from tokens in both themes.'},
  {name: 'prototype-2025', session: 'Map view', ago: 51, took: 16, prompt: 'Try the map view with clustered markers', reply: 'Clusters work up to about 5,000 markers. Past that the first render takes over a second.'},
];
const seedHubTasks = (db, instancePort) => {
  const card = db.prepare(`INSERT INTO task_cards (id, scope, instance, instance_name, machine, agent, directory, session_id, session_name, message_id,
    status, started_at, ended_at, prompt, reply, reply_cut, errors, cost, review, review_note, reviewed_at, handed_at, redo_of, thread)
    VALUES (?, 'personal', ?, ?, ?, ?, ?, '', ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?)`);
  const event = db.prepare('INSERT INTO task_events (card, seq, at, action, actor) VALUES (?, ?, ?, ?, ?)');
  for (const [i, task] of demoTasks.entries()) {
    const at = hubSetup.findIndex(instance => instance.name === task.name);
    const id = seededTaskID(i);
    const instance = `${os.hostname()}:${instancePort + at}`;
    const started = Date.now() - Math.round(task.ago * 3_600_000);
    const ended = started + Math.round(task.took * 60_000);
    const reviewed = task.verdict ? ended + 9 * 60_000 : 0;
    const status = task.status ?? 'completed';
    const tokens = {input: 1_200, cache_read: Math.round((task.usd ?? 0) * 900_000), cache_write: Math.round((task.usd ?? 0) * 40_000), output: Math.round((task.usd ?? 0) * 12_000)};
    card.run(id, instance, task.name, hubMachines[task.name], hubSetup[at].type, `/work/${task.name}`, task.session, 2 * i + 1, status, started, ended,
      task.prompt, task.reply ?? '', task.errors ? JSON.stringify(task.errors) : '', task.usd ? JSON.stringify({usd: task.usd, tokens, calls: 9}) : '',
      task.verdict ?? '', task.note ?? '', reviewed, task.handed ? started : 0, ...Array(2).fill(task.redoOf === undefined ? '' : seededTaskID(task.redoOf)));
    const events = [...(task.handed ? [[started, 'sent', 'owner']] : []), [started, 'started', instance], [ended, status, instance], ...(reviewed ? [[reviewed, 'reviewed', 'owner']] : [])];
    for (const [seq, [when, action, actor]] of events.entries()) event.run(id, seq + 1, when, action, actor);
  }
};
const seededTaskID = i => `de30${String(i).padStart(28, '0')}`;

export async function startDemoHub({root, env, hubPort, instancePort}) {
  const hubHome = path.join(root, 'hub-home');
  await mkdir(hubHome, {recursive: true});
  const hubEnv = {...env, HOME: hubHome};
  // The hub's database as a hub that has watched them for a week keeps it: how long each one worked
  // (hours in the last 24 hours, and in the 6 days before), which a demo can't run that long. The
  // hub knows each instance by its ID, <hostname>:<port>, and takes it over when it joins.
  const hubWork = {
    'checkout-api': [1.6, 7.8], 'marketing-site': [0.75, 2.4], 'mobile-app': [0.3, 1.8], 'data-pipeline': [4.2, 9.8],
    'billing-service': [2.4, 8.6], 'design-system': [0.5, 1], docs: [0, 0.8], 'legacy-cms': [1.1, 4.9], 'prototype-2025': [0, 4],
  };
  const seededAt = Math.floor(Date.now() / 1000);
  const ago = hours => seededAt - Math.round(hours * 3600);
  const state = path.join(hubHome, 'instances.json');
  await seedHubDatabase(root, hubEnv, state, ['--token', hubToken], db => {
    const instance = db.prepare('INSERT INTO instances (id, record) VALUES (?, ?)');
    const span = db.prepare('INSERT INTO work_spans (instance_id, start, end) VALUES (?, ?, ?)');
    for (const [i, {name}] of hubSetup.entries()) {
      const id = `${os.hostname()}:${instancePort + i}`;
      const at = new Date(seededAt * 1000).toISOString();
      instance.run(id, JSON.stringify({id, url: `http://127.0.0.1:${instancePort + i}`, source: 'webhook', last_seen: at, changed_at: at}));
      const [day, before] = hubWork[name];
      if (before > 0) span.run(id, ago(72 + before), ago(72));
      if (day > 0) span.run(id, ago(3 + day), ago(3));
    }
    seedLimits(db, seededAt * 1000);
    seedHubInsights(db);
    seedHubTasks(db, instancePort);
  });
  startProcess('hub', root, hubEnv, ['hub', 'serve', '--bind', '127.0.0.1', '--port', String(hubPort),
    '--token', hubToken, '--state', state,
    // The push settings' shots subscribe a stand-in browser at push.invalid, which takes nothing.
    '--push-service-hosts', 'push.invalid',
    // The demo instances listen on this machine's loopback.
    '--allow-loopback-instances']);
  await poll(async () => (await fetch(`http://127.0.0.1:${hubPort}/api/session`)).ok, 'the hub');
  const api = `http://127.0.0.1:${hubPort}`;
  const request = (route, method = 'GET', body) => fetch(`${api}${route}`, {method,
    headers: {Authorization: `Bearer ${hubToken}`, ...(body === undefined ? {} : {'Content-Type': 'application/json'})},
    body: body === undefined ? undefined : JSON.stringify(body)});
  const joinCode = async machine => {
    const response = await request('/api/machines/join-codes', 'POST', machine ? {machine} : undefined);
    if (!response.ok) throw new Error(`the hub made no join code: ${response.status}`);
    return (await response.json()).code;
  };
  // After the hub runs: join trades a join code, as the hub's page makes one, for this machine's
  // own key, and checks that the hub takes the events signed with it. The code goes in the
  // environment, as Hub settings → Machines has it.
  execFileSync(binary, ['hub', 'join', `${api}/hooks`, '--public-url', 'http://127.0.0.1:{port}'],
    {env: {...hubEnv, AGENTAPI_HUB_JOIN_CODE: await joinCode()}, stdio: 'ignore'});
  // Stand-ins for Hub settings → Machines, which no agent of the demo runs on: dev-2 and dev-3,
  // and old-laptop revoked. The page names this machine
  // dev-1 (machinesRoute).
  const dev2 = await enrollMachine(api, await joinCode(), 'dev-2');
  await signEvent(api, dev2, 'dev-2');
  // dev-2's launcher reports the machine's usage, sessions outside Tendyard included, and the days
  // before that the hub asks for; again every five minutes, as a launcher does, so its figures stay
  // in the machines' (the hub counts a report for 15 minutes).
  await reportUsage(api, dev2);
  // The weeks of insights the instances on dev-2 sent: their chats' and their own (the hub page's
  // are in the database already).
  await sendInsights(api, dev2);
  const usageTimer = setInterval(() => reportUsage(api, dev2).catch(error => console.error(error.message)), 5 * 60_000);
  usageTimer.unref();
  // Login tokens for Hub settings → Accounts, made up: the instances here take theirs as they start,
  // and dev-2 with a request like an instance's.
  for (const [name, agent, token, days, machines] of [
    ['Team plan', 'claude', 'made-up-1', 320, [os.hostname(), 'dev-2']],
    ['ChatGPT Business', 'codex', 'made-up-2', 41, [os.hostname()]],
  ]) {
    const expires_on = new Date(Date.now() + days * 24 * hour).toISOString().slice(0, 10);
    if (!(await request('/api/logins', 'POST', {name, agent, token, expires_on, machines})).ok) throw new Error(`the hub refused the login token ${name}`);
  }
  await signedPost(api, dev2, 'dev-2', '/api/logins/sync', 'logins.sync', {nonce: 'capture', machine: 'dev-2'});
  await signEvent(api, await enrollMachine(api, await joinCode(), 'dev-3'), 'dev-3');
  await enrollMachine(api, await joinCode(), 'old-laptop');
  if (!(await request('/api/machines/old-laptop/revoke', 'POST')).ok) throw new Error('the hub didn\'t revoke old-laptop');
  const instances = {};
  for (const [i, instance] of hubSetup.entries()) {
    const dir = path.join(root, 'workspaces', instance.name);
    await mkdir(dir, {recursive: true});
    if (instance.calls) await seedClaudeLog(hubHome, dir, instance.calls);
    // A git repository in its directory, which it reports to the hub.
    if (instance.name === 'design-system') {
      const git = path.join(dir, 'release-tools', '.git');
      await mkdir(git, {recursive: true});
      await writeFile(path.join(git, 'HEAD'), 'ref: refs/heads/main\n');
      await writeFile(path.join(git, 'config'), '[remote "origin"]\n\turl = https://github.com/acme/release-tools.git\n');
    }
    startServer(instance.name, dir, hubEnv, ['--port', String(instancePort + i), '--type', instance.type, '--', 'native-demo'],
      instance.older ? olderBinary : binary);
    instances[instance.name] = client(`http://127.0.0.1:${instancePort + i}`);
    await poll(async () => (await instances[instance.name].status()).lifecycle === 'ready', `the ${instance.name} instance`);
  }
  const list = async () => (await (await request('/api/instances')).json()).instances;
  const patch = async (name, body) => {
    const instance = (await list()).find(entry => entry.name === name);
    await request(`/api/instances/${encodeURIComponent(instance.id)}`, 'PATCH', body);
  };
  await poll(async () => (await list()).filter(instance => instance.summary).length === hubSetup.length, 'the hub to follow the instances');
  if ((await list()).some(instance => !instance.work?.last_7d_seconds)) throw new Error('the hub lost the seeded work time: the instances joined with other IDs');
  // Groups of one's own, and a machine pinned to the top, as the rows' menus set them. To the hub
  // it is the one machine they all run on: machinesScript leaves the pin on dev-3 alone.
  for (const instance of hubSetup) {
    if (instance.group) await patch(instance.name, {group: instance.group});
  }
  await patch('docs', {pinned: true});
  // Favorite prompts kept on the hub, as its settings add them.
  await request('/api/favorites', 'PUT', {favorites: [
    {title: 'Review the diff', text: 'Review the diff on this branch.\nList the risks first, then the nits.'},
    {title: 'Tests first', text: 'Write a failing test for the bug, then make it pass.'},
    {text: 'Explain this code step by step, as to a new teammate.'},
    {title: 'Release notes', text: 'Draft the release notes from the commits since the last tag.'},
  ]});
  const stopInstance = async (name, signal) => {
    const server = servers.find(entry => entry.name === name);
    server.child.kill(signal);
    await server.exited;
  };
  await stopInstance('prototype-2025', 'SIGTERM');
  await stopInstance('legacy-cms', 'SIGKILL');
  // Protocol drift first, a turn the demo ends on its own, then each one's task.
  for (const instance of hubSetup.filter(entry => entry.drift)) {
    await instances[instance.name].send('drift');
    await instances[instance.name].idle();
  }
  for (const instance of hubSetup) {
    if (!instance.message) continue;
    if (instance.idle) {
      await instances[instance.name].send(instance.message);
      await instances[instance.name].idle();
    } else {
      await instances[instance.name].request('/message', 'POST', {content: instance.message, type: 'user'});
    }
  }
  await instances['checkout-api'].pending('approval');
  await instances['marketing-site'].pending('question');
  await poll(async () => {
    const byName = Object.fromEntries((await list()).map(instance => [instance.name, instance]));
    return byName['prototype-2025'].connection === 'stopped' && byName['legacy-cms'].connection === 'unreachable' &&
      byName['mobile-app'].summary?.attention === 'login' && byName['data-pipeline'].summary?.attention === 'limit';
  }, 'the hub to see every state');
  // One agent at work, for the overview.
  const startWork = () => instances['billing-service'].request('/message', 'POST', {content: 'long migration of the invoices table', type: 'user'});
  // The hub backfills the instances' scopes from their logs (GET /spend/history) once it recorded
  // them: Trends shows the weeks before.
  await poll(async () => {
    const body = await (await request('/api/usage/history?range=90d&by=agent')).json();
    const early = new Set(body.days.slice(0, -10).flatMap(day => (day.series ?? []).map(series => series.key)));
    return hubSetup.filter(instance => instance.calls).every(instance =>
      (body.series ?? []).some(series => series.label === instance.name && early.has(series.key)));
  }, 'the hub to backfill the usage history', 120_000);
  return {api, home: hubHome, env: hubEnv, instances, list, patch, startWork, stopUsage: () => clearInterval(usageTimer)};
}

// The demo's instances all run on this machine. The hub's page gets them as if they ran on three,
// named dev-1 to dev-3, for By machine, the overview's cards and the bar's switch of a machine's
// agents: the hub's events name another machine for each before the page reads them, so the
// captures show these placeholders. dev-2 has agents in a group and in none, and dev-3 is pinned.
export const hubMachines = {
  'checkout-api': 'dev-1', 'marketing-site': 'dev-1', 'mobile-app': 'dev-1',
  'data-pipeline': 'dev-2', 'billing-service': 'dev-2', 'design-system': 'dev-2', 'prototype-2025': 'dev-2',
  docs: 'dev-3', 'legacy-cms': 'dev-3',
};
// machinesRoute names this machine dev-1 in what the hub's page reads of the machines' keys (GET
// /api/machines), as the events name it for the rows, so no capture shows its real hostname. The
// accounts' usage limits (GET /api/accounts/limits) and the usage history (GET /api/usage/history)
// name each demo instance's machine as the rows do (hubMachines), and the rest dev-1.
export const machinesRoute = async context => {
  const host = os.hostname();
  // A request still under way when its page closes has nothing to answer.
  const rewrite = (match, change) => context.route(url => match(url.pathname), async route => {
    try {
      const response = await route.fetch();
      if (!response.headers()['content-type']?.includes('json')) return await route.fulfill({response});
      const body = JSON.parse(await response.text());
      change(body);
      await route.fulfill({response, body: JSON.stringify(body)});
    } catch (error) {
      if (!context.pages().length || /disposed|closed/.test(String(error.message))) return;
      throw error;
    }
  });
  const machineOf = (name, hostname) => (hostname === host ? hubMachines[name] ?? 'dev-1' : hostname);
  await rewrite(path => path === '/api/logins', body => {
    for (const login of body.logins) for (const machine of login.machines) if (machine.name === host) machine.name = 'dev-1';
  });
  await rewrite(path => path === '/api/machines', body => {
    for (const machine of body.machines ?? []) if (machine.name === host) machine.name = 'dev-1';
    body.machines?.sort((a, b) => a.name.localeCompare(b.name));
  });
  await rewrite(path => path === '/api/accounts/limits', body => {
    for (const account of body.accounts ?? []) {
      for (const instance of account.instances ?? []) {
        instance.hostname = machineOf(instance.name, instance.hostname);
        instance.id = instance.id.replace(host, instance.hostname);
      }
      if (account.machines?.includes(host)) account.machines = [...new Set(account.instances.map(instance => instance.hostname))].sort();
      account.label = account.label.replace(host, 'dev-1');
    }
  });
  // The Tasks page lists the cards seedHubTasks wrote, not those this run's demo agents sent, which
  // name this machine and a temporary directory.
  await rewrite(path => path === '/api/tasks', body => {
    if (body.tasks) body.tasks = body.tasks.filter(task => task.id.startsWith('de30'));
  });
  // So do its stacks and its overview, which the hub counts with this run's: made again here from the
  // cards seedHubTasks wrote (TaskEarlier, TasksOverview).
  const seeded = async route => {
    const url = new URL(route.request().url());
    const response = await route.fetch({url: `${url.origin}/api/tasks?latest=true&limit=100`});
    return {response, body: JSON.parse(await response.text())};
  };
  const toReview = task => task.handed_at && !['accepted', 'abandoned'].includes(task.review?.verdict);
  await context.route(url => url.pathname === '/api/tasks' && url.searchParams.get('stacked') === 'true', async route => {
    const {response, body} = await seeded(route);
    if (!body.tasks) return route.fulfill({response});
    const byInstance = Map.groupBy(body.tasks.filter(task => task.id.startsWith('de30')), task => task.instance);
    body.tasks = [...byInstance.values()].map(([newest, ...rest]) => ({...newest, ...(rest.length > 0 && {earlier: {
      count: rest.length, failed: rest.filter(task => ['failed', 'limited'].includes(task.status) && !task.review).length,
      to_review: rest.filter(task => task.status === 'completed' && toReview(task)).length,
    }})}));
    await route.fulfill({response, body: JSON.stringify({...body, has_more: false})});
  });
  await context.route(url => url.pathname === '/api/tasks/overview', async route => {
    const {response, body} = await seeded(route);
    if (!body.tasks) return route.fulfill({response});
    const tasks = body.tasks.filter(task => task.id.startsWith('de30'));
    const dayOf = at => new Date(at).toLocaleDateString('en-CA', {timeZone: new URL(route.request().url()).searchParams.get('tz')});
    const days = Array.from({length: 7}, (_, i) => dayOf(Date.now() - (6 - i) * 86_400_000)).map(date => {
      const ended = tasks.filter(task => dayOf(task.ended_at) === date);
      const count = status => ended.filter(task => task.status === status).length;
      return {date, completed: count('completed'), failed: count('failed'), limited: count('limited'),
        seconds: ended.reduce((sum, task) => sum + Math.round((Date.parse(task.ended_at) - Date.parse(task.started_at)) / 1000), 0),
        usd: ended.reduce((sum, task) => sum + (task.cost?.usd ?? 0), 0)};
    });
    await route.fulfill({response, body: JSON.stringify({running: 0, to_review: tasks.filter(toReview).length, days})});
  });
  // The history's keys have the machine too, which the page matches to the rows' (machine/name). By
  // machine, it is the one by agent, added up by the machine each agent is named on.
  await context.route(url => url.pathname === '/api/usage/history' && url.searchParams.get('format') !== 'csv', async route => {
    const url = new URL(route.request().url());
    const byMachine = url.searchParams.get('by') === 'machine';
    if (byMachine) url.searchParams.set('by', 'agent');
    try {
      const response = await route.fetch({url: url.href});
      const body = await response.json();
      const keys = new Map();
      for (const series of body.series ?? []) {
        const from = series.key;
        if (series.machine) {
          series.machine = machineOf(series.label, series.machine);
          series.key = series.key.replace(`${host}/`, `${series.machine}/`);
        }
        if (byMachine) Object.assign(series, {key: series.machine ?? '', label: series.machine ?? '', machine: undefined, outside: undefined});
        keys.set(from, series.key);
      }
      const addUp = list => [...Map.groupBy(list, each => each.key).values()].map(([first, ...rest]) => rest.reduce((sum, each) => ({...sum,
        usd: sum.usd + each.usd, work_seconds: sum.work_seconds + each.work_seconds,
        tokens: Object.fromEntries(Object.entries(sum.tokens).map(([kind, n]) => [kind, n + each.tokens[kind]]))}), first));
      body.series = addUp(body.series ?? []).sort((a, b) => b.usd - a.usd);
      for (const day of body.days ?? []) day.series = addUp((day.series ?? []).map(each => ({...each, key: keys.get(each.key) ?? each.key})));
      if (byMachine) body.by = 'machine';
      await route.fulfill({response, body: JSON.stringify(body)});
    } catch (error) {
      if (!context.pages().length || /disposed|closed/.test(String(error.message))) return;
      throw error;
    }
  });
};
export const machinesScript = machines => {
  const move = instance => {
    if (!instance || !machines[instance.name]) return;
    instance.hostname = machines[instance.name];
    if (instance.hostname !== 'dev-3') delete instance.pin;
  };
  window.EventSource = class extends window.EventSource {
    addEventListener(type, listener, options) {
      if (type !== 'instances' && type !== 'instance') return super.addEventListener(type, listener, options);
      return super.addEventListener(type, event => {
        const data = JSON.parse(event.data);
        if (type === 'instances') (data.instances ?? []).forEach(move);
        else move(data);
        listener.call(this, new MessageEvent(event.type, {data: JSON.stringify(data), lastEventId: event.lastEventId}));
      }, options);
    }
  };
};
