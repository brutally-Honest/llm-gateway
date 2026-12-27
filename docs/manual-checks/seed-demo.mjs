// Seeds short, ordinary-looking Claude Code sessions for the README screenshots, through a
// running gateway: model calls to a local stub upstream, hook events as Claude Code sends
// them, real file changes in a scratch git repo per session, and, for one session, a page
// fetched through the gateway's HTTP proxy from a local server named docs.localhost.
// Nothing leaves the machine. Node only, no packages. demo-screenshots.sh runs it; see
// docs/release-checklist.md "README screenshots".
//
//   node docs/manual-checks/seed-demo.mjs --home DIR --sessions NAME[,NAME…] [--gateway URL]
//        [--http-proxy HOST:PORT] [--stub-port N] [--model ID] [--stories FILE]
//
// --stories takes the sessions from another file: demo-gif-stories.mjs holds the ones of the
// README's GIF. Without it they are the ones below.
//
// Sessions: notes-app (finished, clean), billing-service (finished: file changes and a
// site), queue-worker (finished, read only), export-cli (still running: no Stop and no
// SessionEnd after its last turn), agents-demo (finished: two subagents run in parallel, one
// of them starts a nested subagent, a ! command with its output, and a second turn that edits
// the same file notes-app edited; it shares notes-app's folder, so that file has a history
// across two sessions). Each one's repo is DIR/<name>, except agents-demo's, which is DIR/
// notes-app; DIR must not be a temp folder or the home folder, since the gateway never
// watches those. It prints one "open: <ui id> <name>" line per session.
//
// docs.localhost resolves to loopback on most systems (RFC 6761); where it does not, that
// connection is recorded as failed and the seed goes on.
import { execFileSync } from "node:child_process";
import { randomBytes, randomUUID } from "node:crypto";
import { existsSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { createServer, request } from "node:http";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { parseArgs } from "node:util";

const { values: args } = parseArgs({
  options: {
    home: { type: "string" },
    sessions: { type: "string", default: "notes-app,billing-service,queue-worker" },
    gateway: { type: "string", default: "http://127.0.0.1:7197" },
    "http-proxy": { type: "string", default: "127.0.0.1:7198" },
    "stub-port": { type: "string", default: "7196" },
    model: { type: "string", default: "claude-sonnet-5-5" },
    stories: { type: "string" },
  },
});
if (!args.home) throw new Error("--home DIR is required");
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const pause = () => sleep(700); // long enough for a checkpoint between steps
const [proxyHost, proxyPort] = [args["http-proxy"].slice(0, args["http-proxy"].lastIndexOf(":")), Number(args["http-proxy"].split(":").pop())];

// ---- the stub upstream: answers each call with the reply scripted for it ----
const replies = new Map();
const stub = createServer((req, res) => {
  const chunks = [];
  req.on("data", (c) => chunks.push(c));
  req.on("end", async () => {
    let id = "";
    try { id = JSON.parse(Buffer.concat(chunks).toString() || "{}").metadata?.user_id ?? ""; } catch { /* unknown call */ }
    const r = replies.get(id) || { status: 400, body: { type: "error", error: { type: "invalid_request_error", message: "no scripted reply" } } };
    await sleep(300);
    res.setHeader("content-type", "application/json");
    res.statusCode = r.status;
    res.end(JSON.stringify(r.body));
  });
});

// ---- a local docs site, reached through the gateway's proxy as docs.localhost ----
const site = createServer((req, res) => {
  res.setHeader("content-type", "text/html");
  res.end("<h1>Migrating to v4</h1><p>format() now takes the locale as an option.</p>\n");
});
function fetchViaProxy(host, path) {
  return new Promise((resolve) => {
    const port = site.address().port;
    const req = request({ host: proxyHost, port: proxyPort, method: "GET", path: `http://${host}:${port}${path}`, headers: { host: `${host}:${port}` } }, (res) => {
      res.resume();
      res.on("end", () => resolve(res.statusCode));
    });
    req.on("error", (e) => resolve(`error ${e.message}`));
    req.end();
  });
}

let replyN = 0;
let toolN = 0;

// session returns the helpers for one session: its hooks, its model calls and its repo.
function session(name, folder = name) {
  const sid = randomUUID();
  const dir = join(args.home, folder);
  const messages = [];
  let ctx = 0;
  const base = (event) => ({ hook_event_name: event, session_id: sid, cwd: dir, transcript_path: "" });
  const hook = async (body) => {
    const res = await fetch(`${args.gateway}/_gateway/hooks/claude-code`, {
      method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(body),
    });
    if (!res.ok) throw new Error(`hook ${body.hook_event_name}: HTTP ${res.status}`);
  };
  const usage = (n) => {
    const size = 3500 + Math.round(JSON.stringify(messages).length / 3);
    const input = 160 + (n % 5) * 30;
    const write = Math.max(0, size - ctx - input);
    const u = { input_tokens: input, output_tokens: 120 + (n % 9) * 40, cache_creation_input_tokens: write, cache_read_input_tokens: ctx };
    ctx += input + write;
    return u;
  };
  const call = async (content, thread = messages) => {
    const id = `demo-${++replyN}`;
    const tools = content.filter((b) => b.type === "tool_use");
    replies.set(id, { status: 200, body: {
      id: `msg_${id}`, type: "message", role: "assistant", model: args.model, content, stop_sequence: null,
      stop_reason: tools.length ? "tool_use" : "end_turn", usage: usage(replyN),
    } });
    const res = await fetch(`${args.gateway}/anthropic/v1/messages`, {
      method: "POST",
      headers: { "content-type": "application/json", "user-agent": "claude-cli/2.0.0 (demo)", "x-claude-code-session-id": sid,
        "x-api-key": "demo-not-a-real-key", "anthropic-version": "2023-06-01" },
      body: JSON.stringify({ model: args.model, max_tokens: 1024, metadata: { user_id: id }, messages: thread }),
    });
    await res.arrayBuffer();
    if (res.status !== 200) throw new Error(`model call: HTTP ${res.status}; is the gateway forwarding to the stub on ${args["stub-port"]}?`);
    thread.push({ role: "assistant", content });
  };
  const git = (...a) => execFileSync("git", ["-C", dir, ...a], { stdio: "ignore", env: { ...process.env,
    GIT_AUTHOR_NAME: "demo", GIT_AUTHOR_EMAIL: "demo@example.com", GIT_COMMITTER_NAME: "demo", GIT_COMMITTER_EMAIL: "demo@example.com" } });
  const write = (rel, body) => { const p = join(dir, rel); mkdirSync(join(p, ".."), { recursive: true }); writeFileSync(p, body); };
  const text = (s) => ({ type: "text", text: s });

  // ---- agents: a thread is one conversation, the main agent's or a subagent's. agent is
  // { id, type, parent? }; a thread with no agent is the main agent's. ----
  const thread = (model, agent = null) => ({ model, agent, messages: [], ctx: 0 });
  const threadUsage = (t) => {
    const size = 3500 + Math.round(JSON.stringify(t.messages).length / 3);
    const input = 160 + (t.messages.length % 5) * 30;
    const write = Math.max(0, size - t.ctx - input);
    const u = { input_tokens: input, output_tokens: 120 + (t.messages.length % 9) * 40, cache_creation_input_tokens: write, cache_read_input_tokens: t.ctx };
    t.ctx += input + write;
    return u;
  };
  // ask sends one model call on thread t and appends the reply, as a client does. A subagent's
  // call carries its agent id header, and a nested one its parent's too.
  const ask = async (t, content) => {
    const id = `demo-${++replyN}`;
    const tools = content.filter((b) => b.type === "tool_use");
    replies.set(id, { status: 200, body: {
      id: `msg_${id}`, type: "message", role: "assistant", model: t.model, content, stop_sequence: null,
      stop_reason: tools.length ? "tool_use" : "end_turn", usage: threadUsage(t),
    } });
    const headers = { "content-type": "application/json", "user-agent": "claude-cli/2.0.0 (demo)", "x-claude-code-session-id": sid,
      "x-api-key": "demo-not-a-real-key", "anthropic-version": "2023-06-01" };
    if (t.agent) {
      headers["x-claude-code-agent-id"] = t.agent.id;
      if (t.agent.parent) headers["x-claude-code-parent-agent-id"] = t.agent.parent;
    }
    const res = await fetch(`${args.gateway}/anthropic/v1/messages`, {
      method: "POST", headers,
      body: JSON.stringify({ model: t.model, max_tokens: 1024, metadata: { user_id: id }, messages: t.messages }),
    });
    await res.arrayBuffer();
    if (res.status !== 200) throw new Error(`model call: HTTP ${res.status}; is the gateway forwarding to the stub on ${args["stub-port"]}?`);
    t.messages.push({ role: "assistant", content });
  };
  // hookFor posts a hook fired on thread t: a subagent's hooks carry its id and type.
  const hookFor = (t, body) => hook(t.agent ? { ...body, agent_id: t.agent.id, agent_type: t.agent.type } : body);
  // toolCall makes one tool call on thread t: the model asks, the hooks fire around the effect,
  // and the result goes back into the thread. duration_ms is the tool's run time, as sent.
  const toolCall = async (t, step) => {
    const tu = { id: `toolu_demo_${++toolN}`, name: step.tool, input: step.input };
    await ask(t, [...(step.say ? [text(step.say)] : []), { type: "tool_use", id: tu.id, name: tu.name, input: tu.input }]);
    await hookFor(t, { ...base("PreToolUse"), tool_use_id: tu.id, tool_name: tu.name, tool_input: tu.input });
    if (step.write) for (const [rel, body] of step.write) write(rel, body);
    const ms = step.ms ?? 400;
    await sleep(ms);
    await hookFor(t, { ...base("PostToolUse"), tool_use_id: tu.id, tool_name: tu.name, tool_input: tu.input,
      tool_response: step.response ?? {}, duration_ms: ms });
    t.messages.push({ role: "user", content: [{ type: "tool_result", tool_use_id: tu.id, content: step.result ?? "ok" }] });
    await pause();
    return tu;
  };
  // prompt is a typed prompt on thread t: it starts a turn, so it has a UserPromptSubmit hook.
  const prompt = async (t, s) => {
    await hook({ ...base("UserPromptSubmit"), prompt: s });
    t.messages.push({ role: "user", content: [text(s)] });
    await pause();
  };
  // notice puts a subagent's finish notice into thread t, as the harness reports it back.
  const notice = (t, taskId, toolUseId, summary) => t.messages.push({ role: "user", content: [text(
    `<system-reminder>\n[SYSTEM NOTIFICATION - NOT USER INPUT]\n<task-notification>\n<task-id>${taskId}</task-id>\n` +
    `<tool-use-id>${toolUseId}</tool-use-id>\n<status>completed</status>\n<summary>${summary}</summary>\n</task-notification>\n</system-reminder>`)] });
  // bang puts a ! command and its output into thread t's next user message. A ! command fires
  // no hook, so none is posted here.
  const bang = (t, cmd, out) => t.messages.push({ role: "user", content: [text(
    `<bash-input>${cmd}</bash-input>\n<bash-stdout>${out}</bash-stdout>\n<bash-stderr></bash-stderr>`)] });
  const agentId = () => randomBytes(8).toString("hex");

  return {
    // edit is a change made by hand: no tool runs around it.
    async edit(rel, body) { write(rel, body); await pause(); },
    sid, dir, thread, ask, toolCall, prompt, notice, bang, agentId,
    stop: () => hook({ ...base("Stop"), stop_hook_active: false }),
    // start is a session that starts in a folder that already holds a repo: no files change.
    async start() {
      await hook({ ...base("SessionStart"), source: "startup" });
      await pause();
    },
    async init(files) {
      rmSync(dir, { recursive: true, force: true });
      mkdirSync(dir, { recursive: true });
      git("init", "-q");
      for (const [rel, body] of Object.entries(files)) write(rel, body);
      git("add", ".");
      git("commit", "-q", "-m", "initial");
      await hook({ ...base("SessionStart"), source: "startup" });
      await pause();
    },
    // turn runs one prompt: each step is a tool call with its effect, then the answer.
    async turn(prompt, steps, answer, { end = true } = {}) {
      await hook({ ...base("UserPromptSubmit"), prompt });
      messages.push({ role: "user", content: [text(prompt)] });
      for (const s of steps) {
        const t = { id: `toolu_demo_${++toolN}`, name: s.tool, input: s.input };
        await call([...(s.say ? [text(s.say)] : []), { type: "tool_use", id: t.id, name: t.name, input: t.input }]);
        await hook({ ...base("PreToolUse"), tool_use_id: t.id, tool_name: t.name, tool_input: t.input });
        if (s.write) for (const [rel, body] of s.write) write(rel, body);
        if (s.fetch) await fetchViaProxy(s.fetch.host, s.fetch.path);
        await sleep(s.ms ?? 400);
        const done = { tool_use_id: t.id, tool_name: t.name, tool_input: t.input };
        if (s.fail) await hook({ ...base("PostToolUseFailure"), ...done, error: s.fail });
        else await hook({ ...base("PostToolUse"), ...done, tool_response: s.response ?? {} });
        messages.push({ role: "user", content: [{ type: "tool_result", tool_use_id: t.id, content: s.fail ?? s.result ?? "ok", ...(s.fail ? { is_error: true } : {}) }] });
        await pause();
      }
      if (answer) await call([text(answer)]);
      if (end) await hook({ ...base("Stop"), stop_hook_active: false });
      await pause();
    },
    // title is Claude Code's side call that names the session.
    async title(t) {
      await call([text(JSON.stringify({ title: t }))], [{ role: "user", content: [text("<session>…</session>\nWrite the title for this session as JSON.")] }]);
    },
    end: () => hook({ ...base("SessionEnd"), reason: "other" }),
  };
}

const p = (rel) => (s) => join(s.dir, rel);

// ---- the sessions ----
const own = {
  async "notes-app"(s) {
    await s.init({
      "package.json": '{\n  "name": "notes-app",\n  "scripts": { "test": "vitest run" }\n}\n',
      "src/settings/Settings.tsx": "export function Settings() {\n  return <form className=\"settings\">…</form>;\n}\n",
      "src/settings/settings.css": ".settings { background: #fff; color: #222; }\n",
    });
    await s.turn("Add a dark mode toggle to the settings page.", [
      { tool: "Read", input: { file_path: p("src/settings/Settings.tsx")(s) }, result: "export function Settings() { … }", say: "I'll look at the settings page first." },
      { tool: "Edit", input: { file_path: p("src/settings/Settings.tsx")(s), old_string: "<form", new_string: "<form data-theme={theme}" },
        write: [["src/settings/Settings.tsx", "import { useTheme } from \"../theme\";\n\nexport function Settings() {\n  const [theme, toggle] = useTheme();\n  return (\n    <form className=\"settings\" data-theme={theme}>\n      <label><input type=\"checkbox\" checked={theme === \"dark\"} onChange={toggle} /> Dark mode</label>\n    </form>\n  );\n}\n"]] },
      { tool: "Write", input: { file_path: p("src/theme.ts")(s), content: "export function useTheme() { … }" },
        write: [["src/theme.ts", "import { useState } from \"react\";\n\nexport function useTheme() {\n  const [theme, set] = useState(localStorage.theme ?? \"light\");\n  const toggle = () => { const t = theme === \"dark\" ? \"light\" : \"dark\"; localStorage.theme = t; set(t); };\n  return [theme, toggle] as const;\n}\n"]], response: { type: "create" } },
      { tool: "Edit", input: { file_path: p("src/settings/settings.css")(s), old_string: ".settings {", new_string: "[data-theme=dark] .settings {" },
        write: [["src/settings/settings.css", ".settings { background: #fff; color: #222; }\n[data-theme=dark] .settings { background: #1b1d21; color: #e6e6e6; }\n"]] },
      { tool: "Bash", input: { command: "npm test", description: "Run the tests" }, ms: 1500, result: "Tests  14 passed (14)" },
    ], "Added a Dark mode checkbox to the settings page. The choice is kept in localStorage by a small useTheme hook in src/theme.ts, and settings.css has the dark colours. All 14 tests pass.");
    await s.title("Add a dark mode toggle to settings");
    await s.end();
  },

  async "billing-service"(s) {
    await s.init({
      "package.json": '{\n  "name": "billing-service",\n  "dependencies": { "date-fns": "^3.6.0" }\n}\n',
      "src/invoice/format.js": "import { format } from \"date-fns\";\n\nexport const dueDate = (d) => format(d, \"PP\");\n",
      "test/format.test.js": "test('formats the due date', () => {});\n",
    });
    await s.turn("Upgrade date-fns to v4 and fix whatever breaks.", [
      { tool: "Bash", input: { command: "npm install date-fns@4", description: "Upgrade date-fns" }, ms: 1200,
        write: [["package.json", '{\n  "name": "billing-service",\n  "dependencies": { "date-fns": "^4.1.0" }\n}\n']], result: "changed 1 package" },
      { tool: "Bash", input: { command: "npm test", description: "Run the tests" }, ms: 1000, result: "1 failed: formats the due date" },
      { tool: "WebFetch", input: { url: "http://docs.localhost/date-fns/v4-migration", prompt: "What changed in format()?" },
        fetch: { host: "docs.localhost", path: "/date-fns/v4-migration" }, result: "format() now takes the locale as an option.", say: "The format test fails. I'll check the migration notes." },
      { tool: "Edit", input: { file_path: p("src/invoice/format.js")(s), old_string: "format(d, \"PP\")", new_string: "format(d, \"PP\", { locale: enGB })" },
        write: [["src/invoice/format.js", "import { format } from \"date-fns\";\nimport { enGB } from \"date-fns/locale\";\n\nexport const dueDate = (d) => format(d, \"PP\", { locale: enGB });\n"]] },
      { tool: "Bash", input: { command: "npm test", description: "Run the tests" }, ms: 1000, result: "Tests  9 passed (9)" },
    ], "date-fns is on 4.1.0. format() now needs the locale passed in, so dueDate gives it enGB explicitly. All 9 tests pass.");
    await s.title("Upgrade date-fns to v4");
    await s.end();
  },

  async "queue-worker"(s) {
    await s.init({
      "worker/retry.go": "package worker\n\n// Backoff returns the wait before attempt n.\nfunc Backoff(n int) time.Duration { … }\n",
      "worker/worker.go": "package worker\n\nfunc (w *Worker) handle(job Job) error { … }\n",
    });
    await s.turn("How does the worker decide when to retry a failed job?", [
      { tool: "Grep", input: { pattern: "Backoff|retry", path: s.dir }, result: "worker/retry.go\nworker/worker.go" },
      { tool: "Read", input: { file_path: p("worker/retry.go")(s) }, result: "func Backoff(n int) time.Duration { … }" },
      { tool: "Read", input: { file_path: p("worker/worker.go")(s) }, result: "func (w *Worker) handle(job Job) error { … }" },
    ], "A job is retried when handle returns an error marked temporary. The wait comes from Backoff in worker/retry.go: it doubles from 1 s up to 5 minutes, with jitter, and the job is dropped to the dead-letter queue after 8 attempts.");
    await s.title("Explain the worker's retry rules");
    await s.end();
  },

  async "export-cli"(s) {
    await s.init({
      "go.mod": "module example.com/export-cli\n\ngo 1.26\n",
      "README.md": "# export-cli\n\n## Usage\n\n    export [flags] <table>\n",
      "cmd/export/main.go": "package main\n\nfunc main() { run(os.Args[1:]) }\n",
    });
    await s.turn("Add a --since flag to the export command.", [
      { tool: "Read", input: { file_path: p("cmd/export/main.go")(s) }, result: "func main() { … }" },
      { tool: "Edit", input: { file_path: p("cmd/export/main.go")(s), old_string: "run(os.Args[1:])", new_string: "since := flag.Duration(\"since\", 0, …)" },
        write: [["cmd/export/main.go", "package main\n\nimport \"flag\"\n\nfunc main() {\n\tsince := flag.Duration(\"since\", 0, \"export only records newer than this\")\n\tflag.Parse()\n\trun(flag.Args(), *since)\n}\n"]] },
      { tool: "Bash", input: { command: "go build ./... && go test ./...", description: "Build and test" }, ms: 1200, result: "ok  example.com/export-cli/cmd/export 0.21s" },
    ], "Added --since (a duration, for example 24h). Only records newer than that are exported; the default 0 exports everything.");
    await s.title("Add a --since flag to export");
    // Still running: a second prompt with no answer yet, and no Stop or SessionEnd.
    await s.turn("Now add it to the README.", [
      { tool: "Read", input: { file_path: p("README.md")(s) }, result: "# export-cli …" },
    ], null, { end: false });
  },

  // Two subagents run at once; one starts a nested subagent; a ! command; then a second turn
  // that changes Settings.tsx, which notes-app changed too. Subagents use Haiku, the main
  // agent Sonnet, so the cost card has two rows.
  async "agents-demo"(s) {
    if (existsSync(join(s.dir, ".git"))) {
      await s.start(); // notes-app's folder, as it is: this session only adds its own changes
    } else {
      await s.init({
        "src/settings/Settings.tsx": "export function Settings() { … }\n",
        "src/theme.ts": "export function useTheme() { … }\n",
        "test/settings.test.tsx": "test('toggles dark mode', () => {});\n",
      });
    }
    const haiku = "claude-haiku-5-5";
    const settings = p("src/settings/Settings.tsx")(s);
    const main = s.thread(args.model);
    const idA = s.agentId();
    const idB = s.agentId();

    await s.prompt(main, "Check the settings page and count the tests, both at once.");
    const spawnA = await s.toolCall(main, { tool: "Agent", input: { description: "Review the settings page",
      prompt: "Read the settings page and list anything that looks wrong.", subagent_type: "general-purpose" },
      say: "I'll start two agents: one for the settings page, one for the tests.", ms: 300,
      result: `Async agent launched.\nagentId: ${idA}` });
    const spawnB = await s.toolCall(main, { tool: "Agent", input: { description: "Count the tests",
      prompt: "Count the test cases in the test folder.", subagent_type: "Explore" }, ms: 300,
      result: `Async agent launched.\nagentId: ${idB}` });

    // Subagent A reads the page and starts a nested agent for the theme hook; B counts tests.
    // They run at the same time.
    const agentA = s.thread(haiku, { id: idA, type: "general-purpose" });
    agentA.messages.push({ role: "user", content: [{ type: "text", text: "Read the settings page and list anything that looks wrong." }] });
    const runA = async () => {
      await s.toolCall(agentA, { tool: "Read", input: { file_path: settings }, say: "I'll read the settings page.", ms: 150,
        result: "export function Settings() { … }" });
      await s.toolCall(agentA, { tool: "Grep", input: { pattern: "theme", path: s.dir }, ms: 250,
        result: "src/theme.ts\nsrc/settings/Settings.tsx" });
      const idC = s.agentId();
      const spawnC = await s.toolCall(agentA, { tool: "Agent", input: { description: "Check the theme hook",
        prompt: "Read src/theme.ts and say how the choice is saved.", subagent_type: "Explore" },
        say: "The theme lives in its own hook. I'll have another agent check it.", ms: 300,
        result: `Async agent launched.\nagentId: ${idC}` });
      const agentC = s.thread(haiku, { id: idC, type: "Explore", parent: idA });
      agentC.messages.push({ role: "user", content: [{ type: "text", text: "Read src/theme.ts and say how the choice is saved." }] });
      await s.toolCall(agentC, { tool: "Read", input: { file_path: p("src/theme.ts")(s) }, ms: 150,
        result: "export function useTheme() { … }" });
      await s.ask(agentC, [{ type: "text", text: "The choice is saved in localStorage under theme. It is read once, when the page starts, so the first paint can use the light colours." }]);
      s.notice(agentA, idC, spawnC.id, 'Agent "Check the theme hook" completed');
      await s.ask(agentA, [{ type: "text", text: "The theme is read after the first render, so the toggle can flash light for a moment." }]);
    };
    const agentB = s.thread(haiku, { id: idB, type: "Explore" });
    agentB.messages.push({ role: "user", content: [{ type: "text", text: "Count the test cases in the test folder." }] });
    const runB = async () => {
      await s.toolCall(agentB, { tool: "Grep", input: { pattern: "it\\(|test\\(", path: p("test")(s) }, say: "I'll search the test folder.", ms: 250,
        result: "test/settings.test.tsx:4\ntest/theme.test.ts:3\ntest/app.test.ts:7" });
      await s.ask(agentB, [{ type: "text", text: "There are 14 tests in 3 files: settings, theme and app. All are plain unit tests." }]);
    };

    const a = runA();
    const b = runB();
    await s.ask(main, [{ type: "text", text: "Both agents are running. I'll read their reports when they finish." }]);
    await a;
    s.notice(main, idA, spawnA.id, 'Agent "Review the settings page" completed');
    await s.ask(main, [{ type: "text", text: "Read the report from Review the settings page: the theme is read after the first render." }]);
    await b;
    s.notice(main, idB, spawnB.id, 'Agent "Count the tests" completed');
    await s.ask(main, [{ type: "text", text: "The settings page has one issue: the saved theme is read after the first render, so the toggle can flash light. Fix it by reading localStorage in the first render. There are 14 tests in 3 files." }]);
    await s.stop();
    await pause();

    // A ! command: its output goes into the next user message, with the reply to it.
    s.bang(main, "git status --short", " M src/settings/Settings.tsx\n M src/theme.ts");
    await s.ask(main, [{ type: "text", text: "Two files are not committed yet: the settings page and src/theme.ts." }]);

    // The second turn changes the same file notes-app changed.
    await s.prompt(main, "Add a reset option under the dark mode toggle.");
    await s.toolCall(main, { tool: "Edit", input: { file_path: settings, old_string: "Dark mode</label>",
      new_string: "Dark mode</label>\n      <button type=\"button\">Reset</button>" },
      say: "I'll add a Reset button under the toggle.", ms: 500, response: { type: "update" },
      write: [["src/settings/Settings.tsx", 'import { useTheme } from "../theme";\n\nexport function Settings() {\n  const [theme, toggle] = useTheme();\n  return (\n    <form className="settings" data-theme={theme}>\n      <label><input type="checkbox" checked={theme === "dark"} onChange={toggle} /> Dark mode</label>\n      <button type="button">Reset</button>\n    </form>\n  );\n}\n']] });
    await s.toolCall(main, { tool: "Bash", input: { command: "npm test", description: "Run the tests" }, ms: 1200, result: "Tests  14 passed (14)" });
    await s.ask(main, [{ type: "text", text: "Added a Reset button under the dark mode toggle. All 14 tests pass." }]);
    await s.stop();
    await s.title("Check settings with two agents");
    await s.end();
  },
};

// Some sessions share a folder: agents-demo changes notes-app's files, so its file has a history
// across two sessions.
const { stories, folders } = args.stories
  ? await import(pathToFileURL(resolve(args.stories)))
  : { stories: own, folders: { "agents-demo": "notes-app" } };

const names = args.sessions.split(",").filter(Boolean);
for (const n of names) if (!stories[n]) throw new Error(`unknown session ${n}; known: ${Object.keys(stories).join(", ")}`);
await new Promise((r) => stub.listen(Number(args["stub-port"]), "127.0.0.1", r));
await new Promise((r) => site.listen(0, "127.0.0.1", r));
try {
  for (const n of names) {
    const s = session(n, folders[n] ?? n);
    await stories[n](s);
    console.log(`open: ${Buffer.from(JSON.stringify(["local", "claude-code", s.sid])).toString("base64url")} ${n}`);
  }
} finally {
  stub.close();
  site.close();
}
