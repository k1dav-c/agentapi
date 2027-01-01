/**
 * Captures the documentation screenshots in docs/screenshots/. The script starts its own AgentAPI
 * servers on a small sample project (the native demo agent, and the demo posing as Claude Code for
 * its earlier sessions and subagents), walks the chat UI with Chromium, taking screenshots and recording GIFs of the main flows, and stops
 * the servers again. See docs/screenshots/README.md.
 */
import path from 'node:path';
import os from 'node:os';
import {mkdtemp, mkdir, writeFile, rm, utimes} from 'node:fs/promises';
import {pathToFileURL} from 'node:url';
import {execFileSync} from 'node:child_process';
import crypto from 'node:crypto';
import {
  chromium, requireBeside, repo, binary, notes, createProject, portFree, servers, startServer, startProcess, poll, client,
  pointerScript, tap, typeSlowly, contextOptions, hubToken, startDemoHub, hubMachines, machinesScript, machinesRoute,
} from './capture-common.mjs';

// gifenc and pngjs, installed next to playwright-core, write the GIFs.
let gifenc, pngjs;
try {
  gifenc = requireBeside('gifenc');
  pngjs = requireBeside('pngjs');
} catch {
  console.error('Install gifenc and pngjs next to playwright-core; see docs/screenshots/README.md.');
  process.exit(1);
}
const port = Number(process.env.AGENTAPI_SCREENSHOT_PORT || 3311);
const output = path.join(repo, 'docs', 'screenshots');
const images = [];

// Claude Code's logs for the demo that poses as it: earlier sessions in the directory, and a
// subagent's log next to a session's. Claude Code names a project's directory after its path, with
// every character but letters and digits a dash.
const claudeProject = (home, cwd) => path.join(home, '.claude', 'projects', cwd.replace(/[^a-zA-Z0-9]/g, '-'));
const jsonl = lines => lines.map(line => JSON.stringify(line)).join('\n') + '\n';
// The tokens of a model call, for what the chat says it cost: the longer the conversation, the more
// it reads from the cache.
const claudeUsage = (turn, output = 900) => ({input_tokens: 6, cache_read_input_tokens: 24_000 + turn * 9_000,
  cache_creation_input_tokens: 3_200, output_tokens: output});
const claudeCallLine = (session, at, id, turn, content, output) => ({type: 'assistant', timestamp: at, sessionId: session,
  uuid: `${id}-a`, message: {id: `msg_${id}`, role: 'assistant', model: 'claude-opus-5-5', content,
    stop_reason: 'end_turn', usage: claudeUsage(turn, output)}});
const claudeTurn = (session, at, prompt, reply, id, turn) => [
  {type: 'user', timestamp: at, sessionId: session, uuid: `${id}-u`, message: {role: 'user', content: prompt}},
  claudeCallLine(session, new Date(Date.parse(at) + 20_000).toISOString(), id, turn, [{type: 'text', text: reply}]),
];
const writeClaudeSessions = async (home, cwd) => {
  const dir = claudeProject(home, cwd);
  await mkdir(dir, {recursive: true});
  const sessions = [
    {id: '4f0c2a51-1d6e-4a3b-9c1e-7a2b5d8e9f10', title: 'Dark theme for my-app', at: '2026-10-19T15:20:00Z', turns: [
      ['Add a dark theme to `my-app/styles.css`, switched from the header.', 'Added a dark theme: the colors are variables, and `body.dark` swaps them.'],
      ['Remember the choice per visitor.', 'The switch now stores the theme in localStorage and applies it on load.'],
      ['Check the contrast of the cards in the dark theme.', 'The card text passes WCAG AA in both themes.'],
    ]},
    {id: '9b3e7d24-6a81-4c5f-8e2d-1f4a6b9c0d37', title: 'Release notes for 1.1.0', at: '2026-10-18T10:05:00Z', turns: [
      ['Write the release notes for 1.1.0 in `my-app/docs/notes.md`.', 'Wrote the notes: the dark theme, the stacked cards, and a size table.'],
      ['Add the logo at the top.', 'The notes start with the logo now.'],
    ]},
    {id: 'c27a9e13-5b40-4d8f-a6c1-3e9f2b7d5a84', title: '', at: '2026-10-16T08:40:00Z', turns: [
      ['Why do the cards overflow on a phone?', 'The grid has three fixed columns; below 640px they now stack.'],
    ]},
  ];
  for (const s of sessions) {
    const lines = s.turns.flatMap(([prompt, reply], i) => claudeTurn(s.id, new Date(Date.parse(s.at) + i * 300_000).toISOString(), prompt, reply, `${s.id.slice(0, 8)}${i}`, i));
    if (s.title) lines.push({type: 'ai-title', aiTitle: s.title, sessionId: s.id});
    const file = path.join(dir, `${s.id}.jsonl`);
    await writeFile(file, jsonl(lines));
    const at = new Date(Date.parse(s.at) + s.turns.length * 300_000);
    await utimes(file, at, at);
  }
};
// The log of the session the demo posing as Claude Code has open, which the demo doesn't write: a
// model call for each of its replies, for what the task cost.
const writeClaudeCurrent = async (home, cwd, session, prompt, rich) => {
  const lines = [{type: 'user', timestamp: prompt.time, sessionId: session, uuid: 'cur-u', message: {role: 'user', content: prompt.content}}];
  rich.filter(m => m.role === 'assistant').forEach((m, i) =>
    lines.push(claudeCallLine(session, m.timestamp, `cur${i}`, i, [{type: 'text', text: '…'}], 400 + i * 150)));
  await writeFile(path.join(claudeProject(home, cwd), `${session}.jsonl`), jsonl(lines));
};
// The log of a subagent the demo's Agent tool call started, as Claude Code writes it.
const writeClaudeSubagent = async (home, cwd, session, toolUseId, startedAt) => {
  const dir = path.join(claudeProject(home, cwd), session, 'subagents');
  await mkdir(dir, {recursive: true});
  const at = seconds => new Date(Date.parse(startedAt) + seconds * 1000).toISOString();
  const base = {isSidechain: true, agentId: 'a7d2c91e', sessionId: session};
  const read = 'toolu_sub_read';
  const grep = 'toolu_sub_grep';
  await writeFile(path.join(dir, 'agent-a7d2c91e.jsonl'), jsonl([
    {...base, type: 'user', timestamp: at(0), uuid: 's0', message: {role: 'user', content: 'Read docs/notes.md and list what the 1.1.0 notes are missing.'}},
    {...base, type: 'assistant', timestamp: at(2), uuid: 's1', message: {id: 'msg_sub1', role: 'assistant', model: 'claude-sonnet-5-5', usage: claudeUsage(0, 300), content: [
      {type: 'thinking', thinking: '**Reading the notes**\n\nRelease notes usually give a date and where to get the release; I will check for both.'},
      {type: 'tool_use', id: read, name: 'Read', input: {file_path: path.join(cwd, 'my-app', 'docs', 'notes.md')}}], stop_reason: 'tool_use'}},
    {...base, type: 'user', timestamp: at(3), uuid: 's2', message: {role: 'user', content: [{type: 'tool_result', tool_use_id: read, content: notes}]}},
    {...base, type: 'assistant', timestamp: at(5), uuid: 's3', message: {id: 'msg_sub2', role: 'assistant', model: 'claude-sonnet-5-5', usage: claudeUsage(1, 120), content: [
      {type: 'tool_use', id: grep, name: 'Bash', input: {command: 'git -C my-app tag --list', description: 'List the release tags'}}], stop_reason: 'tool_use'}},
    {...base, type: 'user', timestamp: at(6), uuid: 's4', message: {role: 'user', content: [{type: 'tool_result', tool_use_id: grep, content: ''}]}},
    {...base, type: 'assistant', timestamp: at(8), uuid: 's5', message: {id: 'msg_sub3', role: 'assistant', model: 'claude-sonnet-5-5', usage: claudeUsage(2, 600), content: [
      {type: 'text', text: 'The 1.1.0 notes miss two things:\n\n- **The release date.** Nothing says when 1.1.0 shipped, and there is no `v1.1.0` tag yet.\n- **Where to get it.** There is no download link or a line on how to update.'}], stop_reason: 'end_turn'}},
  ]));
  await writeFile(path.join(dir, 'agent-a7d2c91e.meta.json'), JSON.stringify({agentType: 'general-purpose', description: 'Check the release notes', toolUseId}));
};

// Screenshots hide the Next.js dev overlay and toasts (with their Clear all), which only cover parts
// of the views.
const screenshotStyle = 'nextjs-portal, [data-sonner-toaster], [data-toasts-clear] { visibility: hidden !important; }';
const save = async (target, name, options = {}) => {
  await target.screenshot({path: path.join(output, name), animations: 'disabled', style: screenshotStyle, ...options});
  images.push(name);
  console.log(`Captured ${name}`);
};
const settle = async page => { await page.mouse.move(0, 0); await page.waitForTimeout(300); };
const shot = async (page, name) => { await settle(page); await save(page, name); };
const elementShot = async (page, locator, name) => { await settle(page); await save(locator, name); };
// A region around some elements, for menus and cards that would be lost in a whole window.
const regionShot = async (page, name, locators, pad = 16) => {
  await settle(page);
  const boxes = await Promise.all(locators.map(locator => locator.boundingBox()));
  const viewport = page.viewportSize();
  const x = Math.max(0, Math.min(...boxes.map(b => b.x)) - pad);
  const y = Math.max(0, Math.min(...boxes.map(b => b.y)) - pad);
  const right = Math.min(viewport.width, Math.max(...boxes.map(b => b.x + b.width)) + pad);
  let bottom = Math.min(viewport.height, Math.max(...boxes.map(b => b.y + b.height)) + pad);
  // Keep the line of keys under the composer whole instead of cutting through it.
  if (viewport.height - bottom < 48) bottom = viewport.height;
  await save(page, name, {clip: {x, y, width: right - x, height: bottom - y}});
};
// Scrolls the transcript to the latest message if it isn't there, so it follows the new ones: a
// task sent through the API can leave the page above it, with a count of new updates.
const toLatest = async page => {
  const latest = page.locator('button[title="Jump to latest message"]');
  await page.waitForTimeout(300);
  if (await latest.isVisible()) {
    await latest.click();
    // It scrolls smoothly.
    await page.waitForTimeout(800);
  }
  await latest.waitFor({state: 'hidden'});
};
// The top of a tall dialog, whose lower part would be empty.
const topShot = async (page, locator, name, height) => {
  await settle(page);
  const box = await locator.boundingBox();
  await save(page, name, {clip: {x: box.x, y: box.y, width: box.width, height: Math.min(box.height, height)}});
};


// writeGif encodes frames (PNG screenshots taken at a time in ms) as an endless GIF: frames that
// show nothing new are dropped, all frames share one palette, and each frame after the first keeps
// only the pixels that changed (the rest is transparent over the frame before).
const writeGif = async (file, frames, hold) => {
  const {GIFEncoder, quantize, applyPalette} = gifenc;
  const decoded = frames.map((frame) => ({at: frame.at, ...pngjs.PNG.sync.read(frame.png)}));
  const shown = decoded.filter((frame, i) => i === 0 || Buffer.compare(frame.data, decoded[i - 1].data) !== 0);
  const {width, height} = shown[0];
  const step = Math.max(1, Math.floor(shown.length / 12));
  const picked = shown.filter((_, i) => i % step === 0);
  const sample = new Uint8Array(picked.length * Math.ceil(width * height / 4) * 4);
  let n = 0;
  for (const frame of picked) {
    for (let p = 0; p < frame.data.length; p += 16) {
      sample.set(frame.data.subarray(p, p + 4), n);
      n += 4;
    }
  }
  const palette = quantize(sample.subarray(0, n), 255);
  const transparentIndex = palette.length;
  const gif = GIFEncoder();
  shown.forEach((frame, k) => {
    const index = applyPalette(frame.data, palette);
    if (k > 0) {
      const before = shown[k - 1].data;
      for (let i = 0, p = 0; i < index.length; i += 1, p += 4) {
        if (frame.data[p] === before[p] && frame.data[p + 1] === before[p + 1] && frame.data[p + 2] === before[p + 2]) index[i] = transparentIndex;
      }
    }
    const next = shown[k + 1];
    gif.writeFrame(index, width, height, {
      palette: k === 0 ? [...palette, [255, 0, 255]] : undefined,
      delay: next ? Math.max(20, next.at - frame.at) : hold,
      transparent: k > 0,
      transparentIndex,
      dispose: 1,
    });
  });
  gif.finish();
  await writeFile(file, gif.bytes());
  return shown.length;
};
// recordGif records what action does on page as name, a frame about every interval ms.
const recordGif = async (page, name, action, {interval = 110, hold = 2000} = {}) => {
  const frames = [];
  let recording = true;
  const start = Date.now();
  const loop = (async () => {
    while (recording) {
      const taken = Date.now();
      frames.push({at: taken - start, png: await page.screenshot({style: screenshotStyle})});
      const rest = interval - (Date.now() - taken);
      if (rest > 0) await new Promise((resolve) => setTimeout(resolve, rest));
    }
  })();
  try {
    await page.waitForTimeout(500);
    await action();
    await page.waitForTimeout(700);
  } finally {
    recording = false;
    await loop;
  }
  const count = await writeGif(path.join(output, name), frames, hold);
  images.push(name);
  console.log(`Recorded ${name} (${count} frames)`);
};

const errors = [];
const openPage = async (browser, api, options = {}) => {
  const context = await browser.newContext({...contextOptions, viewport: {width: 1440, height: 1000}, ...options});
  context.on('weberror', event => errors.push(event.error().message));
  await context.addInitScript(() => { try { localStorage.setItem('theme', 'light'); } catch {} });
  const page = await context.newPage();
  page.setDefaultTimeout(20_000);
  const url = new URL(`${api}/chat/`);
  url.searchParams.set('url', api);
  const navigation = await page.goto(url.href);
  if (navigation && !navigation.ok()) throw new Error(`The chat UI returned HTTP ${navigation.status()}`);
  await page.getByRole('textbox', {name: 'Task message'}).waitFor();
  await page.evaluate(() => document.fonts.ready);
  await page.waitForTimeout(800);
  return page;
};

const root = await mkdtemp(path.join(os.tmpdir(), 'agentapi-docs-'));
const home = path.join(root, 'home');
const project = path.join(root, 'my-app');
let browser;
try {
  for (let p = port; p < port + 13; p++) {
    if (!await portFree(p)) throw new Error(`Port ${p} is in use; set AGENTAPI_SCREENSHOT_PORT to the first of thirteen free ports.`);
  }
  // A clean environment: no tokens or workspace links of the shell the script runs in, and a
  // neutral prompt in the terminal.
  await mkdir(home, {recursive: true});
  await writeFile(path.join(home, '.bash_profile'), "PS1='my-app $ '\nexport PS1\n");
  await writeFile(path.join(home, '.hushlogin'), '');
  await createProject(project, home);
  const env = {HOME: home, PATH: '/usr/local/bin:/usr/bin:/bin', SHELL: '/bin/bash', LANG: 'C.UTF-8', TERM: 'xterm-256color'};
  startServer('native demo', project, env, ['--port', String(port), '--', 'native-demo']);
  // The demo posing as Claude Code, one directory above the project: its earlier sessions and
  // subagents come from the Claude Code logs written into the script's home.
  await writeClaudeSessions(home, root);
  // Three accounts for the model menu's Account section, as agentapi account add makes them in the
  // script's home: the default one and work signed in, personal not. Tendyard only looks for the
  // credentials file, so an empty one stands in for a login.
  for (const name of ['work', 'personal']) execFileSync(binary, ['account', 'add', 'claude', name], {env, stdio: 'ignore'});
  await writeFile(path.join(home, '.claude', '.credentials.json'), '{}\n', {mode: 0o600});
  await writeFile(path.join(home, '.agentapi', 'accounts', 'claude', 'work', '.credentials.json'), '{}\n', {mode: 0o600});
  // Who each is signed in as, for the model menu.
  const oauth = (id, emailAddress, organizationName) => JSON.stringify({oauthAccount: {accountUuid: id, organizationUuid: `org-${id}`, emailAddress, organizationName}});
  await writeFile(path.join(home, '.claude.json'), oauth('1', 'dev@example.com', 'Personal'), {mode: 0o600});
  await writeFile(path.join(home, '.agentapi', 'accounts', 'claude', 'work', '.claude.json'), oauth('2', 'dev@work.example.com', 'Example Inc'), {mode: 0o600});
  startServer('demo as Claude Code', root, env, ['--port', String(port + 1), '--type', 'claude', '--', 'native-demo']);
  const demo = client(`http://127.0.0.1:${port}`);
  const posing = client(`http://127.0.0.1:${port + 1}`);
  await poll(async () => (await demo.status()).lifecycle === 'ready', 'the native demo server');
  await poll(async () => (await posing.status()).lifecycle === 'ready', 'the demo posing as Claude Code');
  const {agentapi_version: version} = await demo.status();

  browser = await chromium.launch({headless: true, executablePath: process.env.CHROMIUM_PATH || undefined,
    args: ['--no-sandbox', '--font-render-hinting=none', '--disable-dev-shm-usage']});

  // Two finished tasks: the transcript, its menus, the composer's menus and the Explorer.
  await demo.idle();
  await demo.send('Review `README.md` and the page in `index.html`.');
  await demo.idle();
  // The link comes after the part of the message the demo repeats in its reply, which it cuts at 60
  // characters.
  await demo.send('List what is missing from `docs/notes.md` compared with the latest release notes at https://github.com/coder/agentapi/releases.');
  await demo.idle();
  const page = await openPage(browser, demo.base);
  await page.getByText('the latest release notes', {exact: false}).last().waitFor();
  await shot(page, 'chat-desktop.png');

  const toolCall = page.locator('details').filter({has: page.locator('summary').filter({hasText: /^\$?\s*ls/})}).last();
  await toolCall.locator('summary').first().click();
  await elementShot(page, toolCall, 'tool-call.png');
  await toolCall.locator('summary').first().click();

  await page.getByRole('button', {name: 'Task 2 actions'}).click();
  const exportItem = page.getByRole('menuitem', {name: 'Export Markdown'});
  await exportItem.waitFor();
  await regionShot(page, 'task-menu.png', [page.locator('button[title="Task 2 actions"]'), page.getByRole('menu')], 24);
  await page.getByRole('menuitem', {name: 'Preview Markdown'}).click();
  await page.getByRole('dialog').waitFor();
  await elementShot(page, page.getByRole('dialog'), 'task-preview.png');
  await page.keyboard.press('Escape');
  // The tool call opened and closed above can leave the transcript short of its end, which the
  // menus below show behind them.
  await page.getByRole('dialog').waitFor({state: 'detached'});
  await toLatest(page);

  await page.getByRole('button', {name: /Open session details/}).click();
  await page.getByRole('menuitem', {name: 'Keyboard shortcuts'}).waitFor();
  await regionShot(page, 'session-details.png', [page.getByRole('menu'), page.locator('button[aria-label$="Open session details"]')]);
  await page.getByRole('menuitem', {name: 'Keyboard shortcuts'}).click();
  await page.getByRole('dialog').waitFor();
  await elementShot(page, page.getByRole('dialog'), 'keyboard-shortcuts.png');
  await page.keyboard.press('Escape');

  // How to add this AgentAPI to a hub, with a hub address typed in.
  await page.getByRole('button', {name: /Open session details/}).click();
  await page.getByRole('menuitem', {name: 'Add to a Tendyard hub…'}).click();
  const joinHub = page.getByRole('dialog', {name: 'Add to a Tendyard hub'});
  await joinHub.getByLabel('Hub address').fill('hub.vpn:3290');
  await elementShot(page, joinHub, 'join-hub.png');
  await page.keyboard.press('Escape');

  // Menus hide the rest of the page from the accessibility tree, so the composer is found by CSS.
  const composer = page.locator('form:has(textarea[aria-label="Task message"])');
  await page.locator('button[title^="Permission mode"]').click();
  await page.getByRole('menuitemradio', {name: /^Plan/}).waitFor();
  await regionShot(page, 'permission-mode.png', [page.getByRole('menu'), composer]);
  await page.keyboard.press('Escape');
  await page.locator('button[title="Model and reasoning effort"]').click();
  await page.getByRole('menuitemradio', {name: /Swift/}).waitFor();
  await regionShot(page, 'model-settings.png', [page.getByRole('menu'), composer]);
  await page.keyboard.press('Escape');
  await page.locator('button[title^="Context"]').click();
  const usage = page.getByText('Context window', {exact: true}).locator('xpath=ancestor::*[@data-radix-popper-content-wrapper][1]');
  await usage.waitFor();
  await regionShot(page, 'context-usage.png', [usage, composer]);
  await page.keyboard.press('Escape');

  const box = page.getByRole('textbox', {name: 'Task message'});
  await box.fill('/');
  const commands = page.getByLabel('Chat commands');
  await commands.waitFor();
  await regionShot(page, 'slash-commands.png', [commands, composer]);
  await box.fill('');

  const mockup = path.join(root, 'mockup.png');
  const render = await browser.newPage({viewport: {width: 900, height: 560}});
  await render.goto(pathToFileURL(path.join(project, 'index.html')).href);
  await render.screenshot({path: mockup});
  await render.close();
  await page.locator('input[type=file][aria-label="Attach files"]').setInputFiles(mockup);
  await box.fill('Make the cards on the page match this mockup.');
  await page.getByText('Attached', {exact: true}).waitFor();
  await regionShot(page, 'attachments.png', [composer]);
  await page.getByRole('button', {name: 'Remove attachment'}).click();
  await box.fill('');

  await page.getByRole('button', {name: 'Open explorer'}).click();
  const explorer = page.getByRole('dialog');
  await page.getByRole('tab', {name: 'Index', exact: true}).click();
  await page.waitForTimeout(400);
  await topShot(page, explorer, 'explorer-index.png', 440);
  await page.getByRole('tab', {name: 'Links', exact: true}).click();
  await explorer.getByRole('link', {name: 'https://github.com/coder/agentapi/releases'}).waitFor();
  await topShot(page, explorer, 'explorer-links.png', 440);
  // The uncommitted changes, and the commit message the demo drafts for them.
  await page.getByRole('tab', {name: 'Changes', exact: true}).click();
  await explorer.getByRole('button', {name: 'Draft commit message'}).click();
  await explorer.locator('textarea').waitFor();
  await topShot(page, explorer, 'explorer-changes.png', 760);
  await page.getByRole('tab', {name: 'Session', exact: true}).click();
  await page.getByRole('button', {name: 'Restart agent'}).click();
  await page.getByRole('button', {name: 'Click again to restart'}).waitFor();
  await topShot(page, explorer, 'explorer-session.png', 440);
  // The webhook, filled in but not saved, so the demo sends nothing.
  await page.getByRole('tab', {name: 'Webhook', exact: true}).click();
  await explorer.locator('[data-webhook-settings]').waitFor();
  await explorer.getByPlaceholder('https://dashboard.example.com/agentapi/events').fill('https://dashboard.example.com/agentapi/events');
  for (const group of ['tasks', 'needs-you', 'instance']) await explorer.locator(`[data-webhook-group="${group}"] input`).check();
  await explorer.locator('[data-webhook-group="status"] input').uncheck();
  await explorer.locator('input[type=password]').fill('example-secret');
  await explorer.getByPlaceholder('For the receiver to link to this chat').fill('https://agent.example.com');
  // The default is this machine's name.
  await explorer.getByLabel('Instance ID').fill('my-app-dev:3284');
  await topShot(page, explorer, 'explorer-webhook.png', 1000);
  await page.keyboard.press('Escape');

  const viewer = async (file, tab, name) => {
    await page.getByRole('button', {name: `Open file: ${file}`, exact: true}).first().click();
    await page.getByRole('tab', {name: 'File', exact: true}).waitFor();
    await page.getByRole('tab', {name: tab, exact: true}).click();
    await page.waitForTimeout(1500);
    await elementShot(page, page.getByRole('dialog').last(), name);
    await page.keyboard.press('Escape');
    await page.waitForTimeout(300);
  };
  await viewer('index.html', 'File', 'file-viewer.png');
  await viewer('index.html', 'Preview', 'file-preview.png');
  await viewer('docs/notes.md', 'Preview', 'file-markdown.png');
  await viewer('README.md', 'Diff', 'file-diff.png');

  // Searching opens the tool calls it matches, so it comes after the views with the transcript behind
  // a menu.
  await page.getByRole('button', {name: 'Search tasks'}).click();
  await page.keyboard.type('notes');
  await page.waitForTimeout(600);
  await shot(page, 'search.png');
  await page.getByRole('button', {name: 'Close search'}).click();
  // Search scrolled to the first match: back to the latest, so the views after follow new messages
  // instead of showing a count of new updates over an earlier task.
  await toLatest(page);

  await page.getByRole('button', {name: 'Open the terminal'}).click();
  const terminalRows = page.locator('.xterm-rows');
  await terminalRows.waitFor();
  await poll(async () => (await terminalRows.innerText()).includes('my-app $'), 'the shell prompt');
  await page.keyboard.type('git status --short\n');
  await page.waitForTimeout(500);
  await page.keyboard.type('git log --oneline\n');
  await poll(async () => (await terminalRows.innerText()).includes('release notes'), 'the git log');
  await page.waitForTimeout(500);
  await shot(page, 'terminal.png');
  await page.getByRole('button', {name: 'Back to chat'}).click();
  await toLatest(page);

  const phoneOptions = {viewport: {width: 390, height: 844}, isMobile: true, hasTouch: true};
  const phone = await openPage(browser, demo.base, phoneOptions);
  await phone.getByText('the latest release notes', {exact: false}).last().waitFor();
  await shot(phone, 'chat-mobile.png');
  await phone.context().close();

  // Requests: an approval, questions and a plan, each answered by interrupting the turn.
  await demo.send('Rebuild the release artifacts; I will approve the command.');
  await demo.pending('approval');
  await page.locator('[data-request-kind="approval"]').waitFor();
  await toLatest(page);
  await shot(page, 'native-approval.png');
  await demo.request('/interrupt', 'POST');
  await demo.idle();
  await demo.send('Ask me which checks to run before the release.');
  await demo.pending('question');
  await page.locator('[data-request-kind="question"]').waitFor();
  await toLatest(page);
  await shot(page, 'native-question.png');
  const phoneQuestion = await openPage(browser, demo.base, phoneOptions);
  await phoneQuestion.locator('[data-request-kind="question"]').waitFor();
  await shot(phoneQuestion, 'mobile-question.png');
  await phoneQuestion.context().close();
  await demo.request('/interrupt', 'POST');
  await demo.idle();
  await demo.send('Plan the dark theme before changing anything.');
  await demo.pending('plan');
  await page.locator('[data-request-kind="plan"]').waitFor();
  await toLatest(page);
  await shot(page, 'native-plan.png');
  await demo.request('/interrupt', 'POST');
  await demo.idle();

  // A long turn with tasks waiting in the queue and the send menu open.
  await demo.send('Take the long route: refactor the layout step by step.');
  await page.getByText('still working', {exact: false}).first().waitFor();
  await box.fill('Then add a dark theme to `styles.css`.');
  await box.press('Enter');
  await page.waitForTimeout(400);
  await box.fill('Finally update the screenshots in `README.md`.');
  await box.press('Enter');
  await page.waitForTimeout(400);
  await box.fill('Keep the header sticky.');
  await page.getByRole('button', {name: 'More ways to send'}).click();
  await page.getByRole('menuitem', {name: /Interrupt & send/}).waitFor();
  await shot(page, 'queue-steer.png');
  await page.keyboard.press('Escape');
  await box.fill('');
  await demo.request('/messages', 'DELETE');
  await demo.idle();

  // A turn a usage limit stopped, with a task held in the queue until the limit resets. The demo
  // reaches the limit after the approval it asks for, while the task waits in the queue.
  await demo.send('Review `README.md` and the page in `index.html`.');
  await demo.idle();
  await demo.send('Rebuild the release artifacts; I will approve the command. Stop if you hit the limit.');
  await demo.pending('approval');
  await box.fill('Then update the screenshots in `README.md`.');
  await box.press('Enter');
  await page.getByText('Queued tasks', {exact: false}).waitFor();
  const approval = (await demo.request('/requests')).requests.find(r => r.status === 'pending');
  await demo.request(`/requests/${approval.id}/respond`, 'POST', {option_id: approval.options.find(o => o.kind === 'allow').id});
  await page.locator('[data-limit-stop]').waitFor();
  await page.getByText('held until the usage limit resets', {exact: false}).waitFor();
  await shot(page, 'limit-card.png');
  await demo.request('/messages', 'DELETE');
  await demo.idle();

  // A turn the API's gateway failed with a 502, which AgentAPI tries again, with a task held in the
  // queue until then. As with the limit, the demo fails after the approval it asks for.
  await demo.send('Review `README.md` and the page in `index.html`.');
  await demo.idle();
  await demo.send('Deploy the release; I will approve the command. The gateway has been flaky today.');
  await demo.pending('approval');
  await box.fill('Then add the release to `docs/notes.md`.');
  await box.press('Enter');
  await page.getByText('Queued tasks', {exact: false}).waitFor();
  const deploy = (await demo.request('/requests')).requests.find(r => r.status === 'pending');
  await demo.request(`/requests/${deploy.id}/respond`, 'POST', {option_id: deploy.options.find(o => o.kind === 'allow').id});
  await page.locator('[data-retry-wait]').waitFor();
  await page.getByText('held until the failed task is tried again', {exact: false}).waitFor();
  await shot(page, 'retry-card.png');
  await demo.request('/messages', 'DELETE');
  await demo.idle();

  // An expired prompt cache over a large context, while the agent is idle.
  await demo.send('Review `README.md` and the page in `index.html`.');
  await demo.idle();
  await demo.send('Summarize the work so far; the cache has gone cold.');
  await demo.idle();
  await page.locator('[data-cold-cache]').waitFor();
  await regionShot(page, 'cold-cache.png', [page.locator('[data-cold-cache]'), composer]);
  await demo.request('/messages', 'DELETE');
  await demo.idle();

  // A Mermaid diagram: a message's mermaid block opened in its preview, and a .mmd file's preview.
  await demo.send('Draw the deploy flow in `docs/flow.mmd`:\n\n```mermaid\nflowchart LR\n  push[Push to main] --> test{Tests pass?}\n  test -- yes --> build[Build the site]\n  test -- no --> fix[Fix and push again]\n  build --> deploy[Copy to the static host]\n```');
  await demo.idle();
  await page.getByRole('button', {name: 'Preview diagram'}).last().click();
  await page.locator('[data-mermaid-diagram] svg').waitFor();
  await elementShot(page, page.getByRole('dialog').last(), 'mermaid-preview.png');
  await page.keyboard.press('Escape');
  await page.waitForTimeout(300);
  await page.getByRole('button', {name: 'Open file: docs/flow.mmd', exact: true}).first().click();
  await page.locator('[data-mermaid-diagram] svg').waitFor();
  await elementShot(page, page.getByRole('dialog').last(), 'file-mermaid.png');
  await page.keyboard.press('Escape');
  await page.waitForTimeout(300);
  await demo.request('/messages', 'DELETE');
  await demo.idle();

  // The file viewer's tabs, a PDF's preview and notes on the changes, on a page of their own: the
  // browser keeps the tabs and the notes for each server, and the views before show one tab.
  // The demo's reply repeats the start of a prompt, whose files it links.
  await demo.send('Check `docs/release-1.1.0.pdf` and `styles.css`.');
  await demo.idle();
  await demo.send('Tidy `README.md` and `docs/README.md`.');
  await demo.idle();
  {
    const files = await openPage(browser, demo.base);
    const fileButton = name => files.getByRole('button', {name: `Open file: ${name}`, exact: true}).last();
    const dialog = files.getByRole('dialog').last();
    // The PDF's preview, zoomed out from the viewer's width so its first page shows whole.
    await fileButton('docs/release-1.1.0.pdf').click();
    await dialog.getByRole('tab', {name: 'Preview', exact: true}).click();
    await dialog.locator('[aria-label="Page 1"] canvas').waitFor();
    for (let i = 0; i < 2; i++) await dialog.getByRole('button', {name: 'Zoom out'}).click();
    await files.waitForTimeout(1500);
    await elementShot(files, dialog, 'file-pdf.png');
    await files.keyboard.press('Escape');
    // Notes on the changes to README.md: one on its new opening line, and one being written on its
    // Deploy section, with the notes panel open.
    await fileButton('README.md').click();
    await dialog.getByRole('tab', {name: 'Diff', exact: true}).click();
    const noteLine = n => dialog.locator(`[data-note-line="${n}"]`).first();
    const noteBox = dialog.getByPlaceholder('What should the agent change here?');
    await noteLine(3).click();
    await noteBox.fill('Say what the page is for, not only how it looks.');
    await dialog.getByRole('button', {name: 'Save note'}).click();
    await noteLine(20).click();
    await noteLine(22).click({modifiers: ['Shift']});
    await noteBox.fill('Name a host or two, and say the folder is copied as it is.');
    await dialog.getByRole('button', {name: /^Notes on the changes/}).click();
    await files.waitForTimeout(500);
    await elementShot(files, dialog, 'file-notes.png');
    await dialog.getByRole('button', {name: 'Save note'}).click();
    // The card above the composer while the notes wait.
    await files.keyboard.press('Escape');
    const dock = files.locator('[data-review-notes]');
    await dock.waitFor();
    await files.waitForTimeout(300);
    await regionShot(files, 'notes-dock.png', [dock, files.locator('form:has(textarea[aria-label="Task message"])')]);
    await files.context().close();
  }
  await demo.request('/messages', 'DELETE');
  await demo.idle();

  // GIFs of the main flows, on a smaller window with a visible pointer.
  const openGifPage = async (options = {viewport: {width: 1100, height: 720}}) => {
    const context = await browser.newContext({...contextOptions, ...options});
    context.on('weberror', event => errors.push(event.error().message));
    await context.addInitScript(() => { try { localStorage.setItem('theme', 'light'); } catch {} });
    await context.addInitScript(pointerScript);
    const gifPage = await context.newPage();
    gifPage.setDefaultTimeout(20_000);
    const url = new URL(`${demo.base}/chat/`);
    url.searchParams.set('url', demo.base);
    await gifPage.goto(url.href);
    await gifPage.getByRole('textbox', {name: 'Task message'}).waitFor();
    await gifPage.evaluate(() => document.fonts.ready);
    await gifPage.waitForTimeout(600);
    return gifPage;
  };
  await demo.request('/messages', 'DELETE');
  await demo.idle();
  const gif = await openGifPage();
  const gifBox = gif.getByRole('textbox', {name: 'Task message'});
  const sendTask = async (text) => {
    await tap(gif, gifBox);
    await typeSlowly(gif, text);
    await gif.waitForTimeout(250);
    await gif.keyboard.press('Enter');
  };

  // A task: the agent thinks, runs a tool and replies.
  await recordGif(gif, 'demo-task.gif', async () => {
    await sendTask('Review `README.md` and the page in `index.html`.');
    await demo.idle();
    await gif.getByText('Here is what I did for', {exact: false}).last().waitFor();
  });

  // An approval: the command waits for Allow.
  await recordGif(gif, 'demo-approval.gif', async () => {
    await sendTask('Rebuild the release artifacts; I will approve the command.');
    const card = gif.locator('[data-request-kind="approval"]');
    await card.waitFor();
    await gif.waitForTimeout(900);
    await tap(gif, card.getByRole('button', {name: /^1?\s*Allow$/}));
    await demo.idle();
  });

  // Questions: one step at a time, sent together.
  await recordGif(gif, 'demo-question.gif', async () => {
    await sendTask('Ask me which checks to run before the release.');
    const card = gif.locator('[data-request-kind="question"]');
    await card.waitFor();
    await gif.waitForTimeout(700);
    await tap(gif, card.getByRole('radio').first());
    await tap(gif, card.getByRole('checkbox').nth(0));
    await tap(gif, card.getByRole('checkbox').nth(2));
    await tap(gif, card.getByRole('button', {name: 'Next'}));
    await card.locator('textarea, input[type=text]').first().waitFor();
    await tap(gif, card.locator('textarea, input[type=text]').first());
    await typeSlowly(gif, 'Run the docs build too.');
    await tap(gif, card.getByRole('button').last());
    await demo.idle();
  });

  // The queue and steering while a long turn works, then Stop.
  await recordGif(gif, 'demo-queue.gif', async () => {
    await sendTask('Take the long route: refactor the layout step by step.');
    await gif.getByText('still working', {exact: false}).first().waitFor();
    // Sending moves the focus away from the message box.
    await sendTask('Then add a dark theme to `styles.css`.');
    await gif.waitForTimeout(700);
    await tap(gif, gifBox);
    await typeSlowly(gif, 'Keep the header sticky.');
    // The toast that says the task was queued covers the send buttons until it closes.
    await gif.locator('[data-sonner-toast]').first().waitFor({state: 'detached', timeout: 10_000});
    await tap(gif, gif.getByRole('button', {name: 'More ways to send'}));
    await tap(gif, gif.getByRole('menuitem', {name: /^Steer/}));
    await gif.waitForTimeout(2500);
    const stop = gif.getByRole('button', {name: 'Stop agent'});
    if (await stop.isVisible()) await tap(gif, stop);
    await gif.waitForTimeout(1500);
  });
  await demo.request('/messages', 'DELETE');
  await demo.idle();
  await demo.send('Review `README.md` and the page in `index.html`.');
  await demo.idle();
  await gif.reload();
  await gifBox.waitFor();
  await gif.getByText('Here is what I did for', {exact: false}).last().waitFor();

  // Settings: the permission mode, the model and effort, and the context.
  await recordGif(gif, 'demo-settings.gif', async () => {
    await tap(gif, gif.locator('button[title^="Permission mode"]'));
    await gif.waitForTimeout(500);
    await tap(gif, gif.getByRole('menuitemradio', {name: /^Ask/}));
    await gif.waitForTimeout(500);
    await tap(gif, gif.locator('button[title="Model and reasoning effort"]'));
    await gif.waitForTimeout(500);
    await tap(gif, gif.getByRole('menuitemradio', {name: /^Deep/}));
    await gif.waitForTimeout(500);
    await tap(gif, gif.locator('button[title="Model and reasoning effort"]'));
    await gif.waitForTimeout(500);
    await tap(gif, gif.getByRole('menuitemradio', {name: /^max/}));
    await gif.waitForTimeout(500);
    await tap(gif, gif.locator('button[title^="Context"]'));
    await gif.waitForTimeout(1600);
    await gif.keyboard.press('Escape');
  });
  // Back to the defaults for the views after.
  await demo.request('/settings', 'PUT', {permission_mode: 'bypass', model: 'demo-swift', effort: 'medium'});

  // Files: the file, its preview, and a diff.
  await recordGif(gif, 'demo-files.gif', async () => {
    await tap(gif, gif.getByRole('button', {name: 'Open file: index.html', exact: true}).first());
    await gif.getByRole('tab', {name: 'Preview', exact: true}).waitFor();
    await gif.waitForTimeout(900);
    await tap(gif, gif.getByRole('tab', {name: 'Preview', exact: true}));
    await gif.waitForTimeout(1400);
    await gif.keyboard.press('Escape');
    await gif.waitForTimeout(400);
    await tap(gif, gif.getByRole('button', {name: 'Open file: README.md', exact: true}).first());
    await gif.getByRole('tab', {name: 'Diff', exact: true}).waitFor();
    await tap(gif, gif.getByRole('tab', {name: 'Diff', exact: true}));
    await gif.waitForTimeout(1600);
    await gif.keyboard.press('Escape');
  });

  // The shell terminal: commands, a link to open, and a held Ctrl.
  await recordGif(gif, 'demo-terminal.gif', async () => {
    await tap(gif, gif.getByRole('button', {name: 'Open the terminal'}));
    const rows = gif.locator('.xterm-rows');
    await rows.waitFor();
    await poll(async () => (await rows.innerText()).includes('my-app $'), 'the shell prompt');
    await typeSlowly(gif, 'git status --short\n');
    await gif.waitForTimeout(500);
    await typeSlowly(gif, 'echo https://auth.openai.com/codex/device\n');
    await gif.locator('[data-terminal-link]').waitFor();
    await gif.waitForTimeout(900);
    await tap(gif, gif.getByRole('button', {name: 'Ctrl', exact: true}));
    await gif.keyboard.type('l');
    await gif.waitForTimeout(900);
    await tap(gif, gif.getByRole('button', {name: 'Back to chat'}));
  });
  await gif.context().close();

  // A phone: the terminal's key bar and its link.
  const phoneGif = await openGifPage(phoneOptions);
  await recordGif(phoneGif, 'demo-phone.gif', async () => {
    await tap(phoneGif, phoneGif.getByRole('button', {name: 'Open the terminal'}));
    const rows = phoneGif.locator('.xterm-rows');
    await rows.waitFor();
    await poll(async () => (await rows.innerText()).includes('my-app $'), 'the shell prompt');
    // On a touch screen the keyboard, and with it typing, starts from the Keyboard button.
    await tap(phoneGif, phoneGif.getByRole('button', {name: 'Show keyboard'}));
    await typeSlowly(phoneGif, 'ls docs');
    await tap(phoneGif, phoneGif.getByRole('button', {name: 'Send Enter'}));
    await phoneGif.waitForTimeout(500);
    await tap(phoneGif, phoneGif.getByRole('button', {name: 'Send Arrow up'}));
    await phoneGif.waitForTimeout(500);
    await tap(phoneGif, phoneGif.getByRole('button', {name: 'Send Ctrl+U'}));
    await typeSlowly(phoneGif, 'echo https://auth.openai.com/codex/device');
    await tap(phoneGif, phoneGif.getByRole('button', {name: 'Send Enter'}));
    await phoneGif.locator('[data-terminal-link]').waitFor();
    await phoneGif.waitForTimeout(1200);
  }, {interval: 130});
  await phoneGif.context().close();
  await demo.request('/messages', 'DELETE');
  await demo.idle();

  // The demo posing as Claude Code: its earlier sessions, a subagent, and a file found below its
  // working directory.
  await posing.idle();
  await posing.send('Delegate checking the release notes in `docs/notes.md` to a subagent.');
  await posing.idle();
  const {current: session} = await posing.request('/sessions');
  const {messages: rich} = await posing.request('/rich-messages');
  const agentCall = rich.flatMap(m => m.content).find(b => b.type === 'tool_use' && b.tool_name === 'Agent');
  await writeClaudeSubagent(home, root, session, agentCall.tool_use_id, rich.find(m => m.content.includes(agentCall))?.timestamp ?? new Date().toISOString());
  const {messages: plain} = await posing.request('/messages');
  await writeClaudeCurrent(home, root, session, plain.findLast(m => m.role === 'user'), rich);
  const claude = await openPage(browser, posing.base);
  await claude.getByText('Here is what I did for', {exact: false}).last().waitFor();
  // What the task cost, beside its start and duration.
  await claude.locator('[data-task-cost]').first().waitFor();
  await regionShot(claude, 'task-cost.png', [claude.locator('section[id^="task-"] header').last(), claude.locator('[data-task-cost]').last()], 20);
  await claude.getByRole('button', {name: 'Open explorer'}).click();
  await claude.getByRole('tab', {name: 'Session', exact: true}).click();
  await claude.locator('[data-session]').first().waitFor();
  await claude.locator('[data-spend-card]').waitFor();
  await claude.locator('[data-session]').nth(1).getByRole('button', {name: 'Open'}).click();
  await claude.getByRole('button', {name: 'Click again to open'}).waitFor();
  await topShot(claude, claude.getByRole('dialog'), 'explorer-sessions.png', 700);
  await claude.keyboard.press('Escape');
  await claude.locator('[data-open-subagent]').first().click();
  await claude.locator('[data-lineage] details').first().waitFor();
  await claude.waitForTimeout(600);
  await topShot(claude, claude.getByRole('dialog'), 'lineage.png', 520);
  await claude.keyboard.press('Escape');
  // docs/notes.md is my-app's, one directory below where this agent works.
  await claude.getByRole('button', {name: 'Open file: docs/notes.md', exact: true}).first().click();
  await claude.getByText('this is the file found for it', {exact: false}).waitFor();
  await claude.waitForTimeout(1200);
  await topShot(claude, claude.getByRole('dialog').last(), 'file-find.png', 520);
  await claude.keyboard.press('Escape');
  await claude.context().close();
  // The model menu's accounts: work hits its usage limit, and Tendyard moves the agent to the
  // default account and continues there, so the menu shows one account limited and one not signed in, then Add account….
  await posing.request('/settings', 'PUT', {account: 'work'});
  await posing.idle();
  await posing.send('Summarize the release notes; stop at the usage limit.');
  await poll(async () => (await posing.request('/settings')).options.accounts.some(a => a.name === 'work' && a.limited_until), 'the work account\'s limit');
  await poll(async () => { const s = await posing.status(); return s.settings.account === 'default' && !s.limit_stop; }, 'the switch to default');
  await posing.idle();
  const accountPage = await openPage(browser, posing.base);
  await accountPage.locator('button[title="Model and reasoning effort"]').click();
  await accountPage.getByRole('menuitemradio', {name: /personal/}).waitFor();
  await accountPage.getByRole('menuitem', {name: 'Add account…'}).waitFor();
  await regionShot(accountPage, 'account-menu.png', [accountPage.getByRole('menu'), accountPage.locator('form:has(textarea[aria-label="Task message"])')]);
  await accountPage.context().close();

  // A lost login. The card names the host and user to log in as; the screenshot shows placeholders.
  await demo.send('Review `README.md` and the page in `index.html`.');
  await demo.idle();
  await demo.send('Check the login.');
  await poll(async () => !!(await demo.status()).login_required, 'the login card');
  await page.getByRole('button', {name: 'Check again'}).waitFor();
  await page.locator('[data-login-where]').evaluate(node => { node.textContent = 'on dev-machine as dev'; });
  await shot(page, 'login-card.png');
  await page.context().close();

  // A hub watching nine demo instances in every state (see startDemoHub).
  const hub = await startDemoHub({root, env, hubPort: port + 2, instancePort: port + 3});
  const hubAPI = hub.api;

  // An empty hub, for the guide that connects the first agents: a new hub.
  // Its own directory, so it shares no file with the demo hub's.
  const emptyPort = port + 12;
  await mkdir(path.join(hub.home, 'empty'), {recursive: true});
  startProcess('empty hub', root, hub.env, ['hub', 'serve', '--bind', '127.0.0.1', '--port', String(emptyPort),
    '--token', hubToken, '--state', path.join(hub.home, 'empty', 'instances.json')]);
  await poll(async () => (await fetch(`http://127.0.0.1:${emptyPort}/api/session`)).ok, 'the empty hub');

  const openHub = async (options, {signIn = true, pointer = false, theme = 'light', url = hubAPI, init} = {}) => {
    const context = await browser.newContext({...contextOptions, colorScheme: theme, ...options});
    context.on('weberror', event => errors.push(event.error().message));
    await context.addInitScript(value => { try { localStorage.setItem('theme', value); } catch {} }, theme);
    if (pointer) await context.addInitScript(pointerScript);
    if (init) await context.addInitScript(...init);
    await context.addInitScript(machinesScript, hubMachines);
    await machinesRoute(context);
    // The repositories where a developer has them, not in this script's directory.
    await context.route('**/api/repos', async route => {
      const response = await route.fetch();
      const body = await response.json();
      for (const repo of body.repos ?? []) repo.path = repo.path.replace(/^.*\/workspaces\//, '/home/dev/');
      await route.fulfill({response, json: body});
    });
    const page = await context.newPage();
    page.setDefaultTimeout(20_000);
    await page.goto(`${url}/`);
    await page.evaluate(() => document.fonts.ready);
    if (signIn) {
      await page.getByLabel('Hub token').fill(hubToken);
      await page.getByRole('button', {name: 'Sign in'}).click();
      // A phone starts at the Inbox, the list a page away.
      if (url === hubAPI && options.isMobile) await page.locator('[data-inbox-item]').first().waitFor();
      else if (url === hubAPI) await page.getByRole('list', {name: 'Instances'}).getByText('Approval', {exact: true}).first().waitFor();
      else await page.getByRole('heading', {name: 'Connect your first agent'}).waitFor();
    }
    return page;
  };
  const desktop = {viewport: {width: 1440, height: 1000}};
  const hubPhoneOptions = {viewport: {width: 390, height: 844}, isMobile: true, hasTouch: true};

  // Signing in.
  const signIn = await openHub(desktop, {signIn: false});
  await signIn.getByLabel('Hub token').fill(hubToken);
  await shot(signIn, 'hub-sign-in.png');
  await signIn.context().close();

  // The bell's menu with push on this device. Chromium here has no push service, so the page gets
  // a stand-in subscription (with real keys, as the hub checks them) and notifications allowed.
  {
    const browserKey = crypto.createECDH('prime256v1');
    browserKey.generateKeys();
    const keys = {p256dh: browserKey.getPublicKey().toString('base64url'), auth: crypto.randomBytes(16).toString('base64url')};
    const standIn = ({endpoint, keys}) => {
      Object.defineProperty(Notification, 'permission', {get: () => 'granted'});
      Notification.requestPermission = async () => 'granted';
      let current = null;
      PushManager.prototype.getSubscription = async () => current;
      PushManager.prototype.subscribe = async options => (current = {
        endpoint, options: {applicationServerKey: options.applicationServerKey.buffer},
        toJSON: () => ({endpoint, keys}), unsubscribe: async () => ((current = null), true),
      });
    };
    const page = await openHub(desktop, {init: [standIn, {endpoint: 'https://push.invalid/demo', keys}]});
    await page.getByRole('button', {name: 'Alerts off'}).click();
    await page.getByRole('menuitemcheckbox', {name: 'Push to this device'}).click();
    await page.getByRole('menuitem', {name: 'Send a test'}).waitFor();
    await page.waitForTimeout(300);
    // The open menu hides the rest of the page from roles.
    await regionShot(page, 'hub-push.png', [page.locator('button[aria-label="Alerts on"]'), page.getByRole('menu')]);
    // The Push settings: this device following one group and the pinned agents, with quiet hours.
    await page.getByRole('menuitem', {name: 'Push settings…'}).click();
    const settings = page.getByRole('dialog');
    const card = settings.getByRole('listitem').first();
    await card.getByText('This device').waitFor();
    await card.getByRole('checkbox', {name: /Finished tasks/}).click();
    await card.getByRole('checkbox', {name: /Finished tasks/, checked: true}).waitFor();
    await card.getByRole('button', {name: /Pinned/}).click();
    await card.getByRole('button', {name: 'Client work'}).click();
    await card.getByRole('button', {name: 'Client work', pressed: true}).waitFor();
    await card.getByRole('checkbox', {name: /Quiet hours/}).click();
    await card.getByLabel('Quiet from').waitFor();
    await page.waitForTimeout(300);
    await elementShot(page, settings, 'hub-settings-push.png');
    // Off again, so no later page pushes.
    await card.getByRole('button', {name: /^Remove /}).click();
    await card.waitFor({state: 'detached'});
    await page.context().close();
  }

  // openUsage shows the hub's Usage page, from the row over the page or a phone's Inbox.
  const openUsage = async page => {
    await page.getByRole('button', {name: 'Usage', exact: true}).click();
    await page.locator('section[aria-labelledby="hub-limits"]').waitFor();
  };

  // The Inbox, light and dark, while one agent works.
  for (const theme of ['light', 'dark']) {
    // Again for the dark one if the light one's cards took longer than the work.
    if ((await hub.instances['billing-service'].status()).status === 'stable') await hub.startWork();
    const page = await openHub(desktop, {theme});
    await page.getByText('Working', {exact: true}).first().waitFor();
    await page.waitForTimeout(800);
    await shot(page, theme === 'light' ? 'hub-desktop.png' : 'hub-desktop-dark.png');
    if (theme === 'light') {
      // A task to hand out: the git repository it names, the agent that has it and what it may do.
      const assign = page.locator('[data-assign]');
      const task = assign.getByRole('textbox', {name: 'Hand a task to an agent'});
      await task.fill('Update the changelog of release-tools for the last three releases');
      await assign.locator('[data-assign-clone]').waitFor();
      await assign.locator('[data-assign-target]').waitFor();
      await assign.locator('button[type="submit"]:enabled').waitFor();
      await page.waitForTimeout(300);
      await elementShot(page, assign, 'hub-assign.png');
      await task.fill('');
      // The theme and the background.
      await page.getByRole('button', {name: 'Appearance'}).click();
      await regionShot(page, 'appearance.png', [page.locator('button[aria-label="Appearance"]'), page.getByRole('menu')]);
      await page.keyboard.press('Escape');
      await page.getByRole('menu').waitFor({state: 'detached'});
    }
    await openUsage(page);
    if (theme === 'light') {
      await page.waitForTimeout(800);
      await shot(page, 'hub-usage.png');
    }
    // The Spend & tokens card: 30 days of cost by agent, the weeks before the hub ran backfilled from the
    // agents' logs and dev-2's launcher, with a day's tooltip.
    const trends = page.locator('section[aria-labelledby="hub-usage"]');
    await trends.getByRole('radiogroup', {name: 'Range'}).getByRole('radio', {name: '30 d'}).click();
    await trends.getByRole('radiogroup', {name: 'Measure'}).getByRole('radio', {name: 'Cost'}).click();
    await trends.getByRole('radiogroup', {name: 'Split by'}).getByRole('radio', {name: 'Agent'}).click();
    await trends.getByRole('table', {name: 'By agent'}).getByText(/outside Tendyard/).first().waitFor();
    await trends.scrollIntoViewIfNeeded();
    // The busiest of the last week's days but the last two, so the tooltip sits beside it.
    const bars = trends.locator('[data-bar]');
    const heights = await bars.evaluateAll(list => list.map(bar => bar.firstElementChild?.getBoundingClientRect().height ?? 0));
    const busiest = heights.slice(-9, -2).reduce((best, height, i) => (height > heights[best] ? heights.length - 9 + i : best), heights.length - 9);
    await bars.nth(busiest).hover();
    await trends.getByRole('tooltip').waitFor();
    await page.waitForTimeout(300);
    // Not elementShot, which moves the pointer away and with it the tooltip.
    await save(trends, theme === 'light' ? 'hub-spend.png' : 'hub-spend-dark.png');
    await page.mouse.move(0, 0);
    if (theme === 'light') {
      // The Limits card, the Claude Code account close to its limit opened to its 14 days.
      const limits = page.locator('section[aria-labelledby="hub-limits"]');
      await limits.locator('[data-stale]').waitFor();
      await limits.getByRole('button', {name: /team@example\.com/}).click();
      await limits.locator('[data-limits-sparkline]').first().waitFor();
      await limits.scrollIntoViewIfNeeded();
      await page.waitForTimeout(300);
      await elementShot(page, limits, 'hub-limits.png');
      await limits.getByRole('button', {name: /team@example\.com/}).click();
      // Taller, so every state's row shows.
      await page.setViewportSize({width: 1440, height: 1260});
      await page.waitForTimeout(300);
      await elementShot(page, page.locator('aside'), 'hub-list.png');
      await page.setViewportSize(desktop.viewport);
      // The Maintenance card, its lines closed.
      const maintenance = page.locator('section[aria-labelledby="hub-maintenance"]');
      const line = async (id, open) => {
        const part = maintenance.locator(`[data-maintenance="${id}"]`);
        await part.locator('button[aria-controls]').first().click();
        await part.locator(`button[aria-expanded="${open}"]`).first().waitFor();
        return part;
      };
      await maintenance.locator('[data-maintenance="drift"]').waitFor({timeout: 45_000});
      await elementShot(page, maintenance, 'hub-maintenance.png');
      // The AgentAPI versions they run.
      await elementShot(page, await line('versions', true), 'hub-versions.png');
      await line('versions', false);
      // The protocol drift two of them acted out.
      await line('drift', true);
      // Both keys of each, as the summaries bring them; the hub's drift event comes at most every
      // 30 seconds, so a key that came after the last one waits for the next.
      await page.locator('[data-drift-key]').nth(3).waitFor({timeout: 45_000});
      await elementShot(page, maintenance.locator('[data-maintenance="drift"]'), 'hub-drift.png');
      await line('drift', false);
      // The Insights: 30 days of the fleet's feature use and friction, which the
      // stand-in instances on dev-2 sent and the hub's database starts with (startDemoHub).
      const insightsCard = await line('insights', true);
      await insightsCard.getByRole('radiogroup', {name: 'Insights range'}).getByRole('radio', {name: '30 d'}).click();
      await insightsCard.getByRole('table', {name: 'How long requests waited'}).waitFor();
      await insightsCard.getByRole('list', {name: 'Features never used'}).waitFor();
      // Taller than the window: a taller window for it, as the page scrolls inside the page.
      await page.setViewportSize({width: 1440, height: 1700});
      await page.waitForTimeout(300);
      await elementShot(page, insightsCard, 'hub-insights.png');
      await line('insights', false);
      await page.setViewportSize(desktop.viewport);
      // The list by the agents' latest changes, without groups; then the groups again.
      const order = page.getByRole('group', {name: 'Order the agents'});
      const groupHeader = page.locator('aside button[aria-expanded]', {hasText: 'Client work'});
      await order.getByRole('button', {name: 'Recent changes'}).click();
      await groupHeader.waitFor({state: 'detached'});
      await elementShot(page, page.locator('aside'), 'hub-recent.png');
      await order.getByRole('button', {name: 'Groups'}).click();
      await groupHeader.waitFor();
      // The list filtered by agent and state at once: Claude Code and Codex, those that need you.
      const byAgent = page.getByRole('group', {name: 'Filter by agent'});
      await byAgent.getByRole('button', {name: /^Claude Code/}).click();
      await byAgent.getByRole('button', {name: /^Codex/}).click();
      await page.getByRole('group', {name: 'Filter the agents'}).getByRole('button', {name: /^Need you/}).click();
      await page.locator('[data-hub-row]').nth(4).waitFor({state: 'detached'});
      await page.waitForTimeout(300);
      await elementShot(page, page.locator('aside'), 'hub-agent-filter.png');
      await page.getByRole('group', {name: 'Filter the agents'}).getByRole('button', {name: /^All/}).click();
      await byAgent.getByRole('button', {name: /^Any agent/}).click();
      await groupHeader.waitFor();
      // The Add dialog: joining a machine, the join code masked, and adding an instance by its URL.
      await page.getByRole('button', {name: 'Add agents'}).click();
      const addDialog = page.getByRole('dialog');
      await addDialog.getByText(/agentapi hub join http/).first().waitFor();
      await addDialog.getByLabel('URL').fill('http://dev-7.vpn:3284');
      await addDialog.getByLabel('API token').fill('instance-token');
      await elementShot(page, addDialog, 'hub-add.png');
      await page.keyboard.press('Escape');
      // The hub's settings: the favorites.
      await addDialog.waitFor({state: 'detached'});
      await page.getByRole('button', {name: 'Hub settings'}).click();
      const settingsDialog = page.getByRole('dialog', {name: 'Hub settings'});
      await settingsDialog.getByRole('list', {name: 'Favorites'}).waitFor();
      await elementShot(page, settingsDialog, 'hub-settings-favorites.png');
      // The machines' keys: dev-1 (this machine), dev-2 and dev-3, and old-laptop revoked.
      await settingsDialog.getByRole('tab', {name: 'Machines'}).click();
      await settingsDialog.locator('li', {hasText: 'old-laptop'}).waitFor();
      await settingsDialog.locator('li', {hasText: 'dev-1'}).waitFor();
      await page.waitForTimeout(300);
      await elementShot(page, settingsDialog, 'hub-settings-machines.png');
      // The login tokens, one of them on two machines.
      await settingsDialog.getByRole('tab', {name: 'Accounts'}).click();
      await settingsDialog.getByText('2 machines, taken by all').waitFor();
      await page.waitForTimeout(300);
      await elementShot(page, settingsDialog, 'hub-settings-accounts.png');
      // The insights' switch, on.
      await settingsDialog.getByRole('tab', {name: 'Insights'}).click();
      await settingsDialog.getByRole('switch', {name: 'Keep insights', checked: true}).waitFor();
      await page.waitForTimeout(300);
      await elementShot(page, settingsDialog, 'hub-settings-insights.png');
      // The task cards' switch, on.
      await settingsDialog.getByRole('tab', {name: 'Tasks'}).click();
      await settingsDialog.getByRole('switch', {name: 'Keep task cards', checked: true}).waitFor();
      await page.waitForTimeout(300);
      await elementShot(page, settingsDialog, 'hub-settings-tasks.png');
      await page.keyboard.press('Escape');
      await settingsDialog.waitFor({state: 'detached'});
      // The Tasks page, with the invoices' card open beside the list.
      await page.getByRole('button', {name: 'Tasks', exact: true}).click();
      await page.locator('[data-task-open]', {hasText: 'off by a cent'}).click();
      await page.locator('[data-task-panel]').getByText('Do you want a script').waitFor();
      // Its agent's earlier ones, out from under it.
      await page.locator('[data-earlier] button', {hasText: '4 earlier'}).click();
      await page.getByRole('list', {name: 'Earlier tasks'}).getByText('tax number').waitFor();
      await page.waitForTimeout(500);
      await shot(page, 'hub-tasks.png');
      await page.keyboard.press('Escape');
      await page.locator('[data-task-panel]').waitFor({state: 'detached'});
      // An instance that waits for an approval, open in the chat.
      await page.getByRole('list', {name: 'Instances'}).getByText('checkout-api').click();
      await page.frameLocator('iframe:not([inert])').getByRole('button', {name: 'Allow'}).first().waitFor();
      await page.waitForTimeout(800);
      await shot(page, 'hub-instance.png');
      // An idle agent open from the hub, with the composer's menu of favorites.
      await page.getByRole('list', {name: 'Instances'}).getByText('design-system').click();
      const favoritesButton = page.frameLocator('iframe:not([inert])').getByRole('button', {name: 'Favorites'});
      await favoritesButton.waitFor();
      await page.frameLocator('iframe:not([inert])').getByRole('textbox', {name: 'Task message'}).fill('The button tokens changed in this branch.');
      await favoritesButton.click();
      await page.frameLocator('iframe:not([inert])').getByRole('menuitem', {name: /^Review the diff/}).waitFor();
      await page.waitForTimeout(300);
      await shot(page, 'composer-favorites.png');
      await page.keyboard.press('Escape');
    }
    await page.context().close();
  }

  // The list by machine, and the Usage page's cards with each machine's figures, while the agent
  // works again.
  if ((await hub.instances['billing-service'].status()).status === 'stable') await hub.startWork();
  const byMachine = await openHub(desktop);
  await byMachine.getByText('Working', {exact: true}).first().waitFor();
  await byMachine.getByRole('button', {name: 'By machine'}).click();
  await byMachine.getByRole('tablist', {name: 'Agents on dev-3'}).waitFor();
  await byMachine.waitForTimeout(800);
  await elementShot(byMachine, byMachine.locator('aside'), 'hub-machines.png');
  // By machine in the recent order: one card per machine, the latest change first.
  const machinesOrder = byMachine.getByRole('group', {name: 'Order the agents'});
  await machinesOrder.getByRole('button', {name: 'Recent changes'}).click();
  await byMachine.locator('aside button[aria-expanded]', {hasText: 'Client work'}).waitFor({state: 'detached'});
  await byMachine.waitForTimeout(800);
  await elementShot(byMachine, byMachine.locator('aside'), 'hub-machines-recent.png');
  await machinesOrder.getByRole('button', {name: 'Groups'}).click();
  // The tokens of each machine, by kind too: the Usage page's Spend & tokens card.
  await openUsage(byMachine);
  const spendCard = byMachine.locator('section[aria-labelledby="hub-usage"]');
  await spendCard.getByRole('radio', {name: 'Tokens'}).click();
  await spendCard.getByRole('radio', {name: 'Machine'}).click();
  await spendCard.getByRole('table', {name: 'By machine'}).waitFor();
  await elementShot(byMachine, spendCard, 'hub-tokens.png');
  await byMachine.context().close();

  // The protocol drift of data-pipeline (the demo posing as Claude Code) in its Session tab, the
  // note opened to its keys.
  const drifted = await openPage(browser, hub.instances['data-pipeline'].base);
  await drifted.getByRole('button', {name: 'Open explorer'}).click();
  await drifted.getByRole('tab', {name: 'Session', exact: true}).click();
  const driftNotice = drifted.locator('[data-drift-notice]');
  await driftNotice.locator('summary').first().click();
  await driftNotice.locator('[data-drift-key]').first().waitFor();
  await drifted.waitForTimeout(300);
  // From the tabs down to the note, below the earlier sessions and the version.
  const noticeBox = await driftNotice.boundingBox();
  const explorerBox = await drifted.getByRole('dialog').boundingBox();
  await topShot(drifted, drifted.getByRole('dialog'), 'session-drift.png', noticeBox.y + noticeBox.height + 20 - explorerBox.y);
  await drifted.context().close();

  // A hub no agent has joined yet: how to join a machine, the join code masked.
  const empty = await openHub(desktop, {url: `http://127.0.0.1:${emptyPort}`});
  await empty.getByText(/agentapi hub join http/).filter({visible: true}).first().waitFor();
  await empty.waitForTimeout(500);
  await shot(empty, 'hub-empty.png');
  await empty.context().close();

  // A phone: the Inbox, with a request answered there without opening its agent; the list, a row's
  // menu, then the chat with the way back.
  const hubPhonePage = await openHub(hubPhoneOptions);
  await hubPhonePage.getByRole('button', {name: 'Allow'}).first().waitFor();
  await hubPhonePage.waitForTimeout(500);
  await shot(hubPhonePage, 'hub-phone-inbox.png');
  await tap(hubPhonePage, hubPhonePage.getByRole('button', {name: 'Agents', exact: true}));
  await hubPhonePage.getByRole('list', {name: 'Instances'}).getByText('checkout-api').waitFor();
  await hubPhonePage.waitForTimeout(300);
  await shot(hubPhonePage, 'hub-phone.png');
  await tap(hubPhonePage, hubPhonePage.getByRole('button', {name: 'Actions for prototype-2025'}));
  await hubPhonePage.getByRole('menuitem', {name: 'Forget'}).waitFor();
  await shot(hubPhonePage, 'hub-phone-menu.png');
  await hubPhonePage.keyboard.press('Escape');
  // Muting the one that waits for a login nobody will do: out of Need you until that changes. From
  // the top of the list, where its row shows whole below the pinned ones, once the closed menu gave
  // its button the focus back (which scrolls to it).
  await hubPhonePage.getByRole('menu').waitFor({state: 'detached'});
  await hubPhonePage.waitForTimeout(200);
  await hubPhonePage.getByRole('list', {name: 'Instances'}).evaluate(list => list.scrollTo(0, 0));
  await tap(hubPhonePage, hubPhonePage.getByRole('button', {name: 'Actions for mobile-app'}));
  await tap(hubPhonePage, hubPhonePage.getByRole('menuitem', {name: 'Mute until it changes'}));
  await hubPhonePage.locator('[data-hub-row][aria-label^="mobile-app, Muted"]').waitFor();
  await hubPhonePage.waitForTimeout(400);
  await shot(hubPhonePage, 'hub-muted.png');
  await hub.patch('mobile-app', {muted: false});
  await tap(hubPhonePage, hubPhonePage.getByRole('list', {name: 'Instances'}).getByText('checkout-api'));
  await hubPhonePage.frameLocator('iframe:not([inert])').getByRole('button', {name: 'Allow'}).first().waitFor();
  await hubPhonePage.waitForTimeout(800);
  await shot(hubPhonePage, 'hub-phone-chat.png');
  await hubPhonePage.context().close();

  // On a phone: answer the approval from the hub, and the row stops asking for you.
  const hubGif = await openHub(hubPhoneOptions, {pointer: true});
  await tap(hubGif, hubGif.getByRole('button', {name: 'Agents', exact: true}));
  await recordGif(hubGif, 'demo-hub.gif', async () => {
    await hubGif.waitForTimeout(600);
    await tap(hubGif, hubGif.getByRole('list', {name: 'Instances'}).getByText('checkout-api'));
    const allow = hubGif.frameLocator('iframe:not([inert])').getByRole('button', {name: 'Allow'}).first();
    await allow.waitFor();
    await hubGif.waitForTimeout(700);
    await tap(hubGif, allow);
    await hubGif.waitForTimeout(1500);
    await tap(hubGif, hubGif.frameLocator('iframe:not([inert])').getByRole('button', {name: 'Back', exact: true}));
    await hubGif.getByRole('list', {name: 'Instances'}).getByText('checkout-api').waitFor();
    await hubGif.waitForTimeout(1200);
  });
  await hubGif.context().close();
  hub.stopUsage();

  if (errors.length) throw new Error(errors.join('\n'));
  await writeFile(path.join(output, 'capture.json'), JSON.stringify({
    captured_at: new Date().toISOString(),
    agentapi_version: version,
    agents: ['native-demo', 'native-demo posing as Claude Code', 'nine native-demo instances behind agentapi hub serve, posing as Claude Code, Codex, Pi and Antigravity CLI'],
    browser: browser.version(),
    desktop_viewport: {width: 1440, height: 1000},
    mobile_viewport: {width: 390, height: 844},
    images,
  }, null, 2) + '\n');
  console.log(`Captured ${images.length} views of AgentAPI ${version} with no browser errors.`);
} catch (error) {
  for (const server of servers) {
    if (server.log()) console.error(`--- ${server.name} log ---\n${server.log()}`);
  }
  throw error;
} finally {
  await browser?.close();
  for (const server of servers) {
    server.child.kill('SIGTERM');
    const timer = setTimeout(() => server.child.kill('SIGKILL'), 8000);
    await server.exited;
    clearTimeout(timer);
  }
  await rm(root, {recursive: true, force: true});
}
