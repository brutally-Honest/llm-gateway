// The made-up sessions of the README's GIF. seed-demo.mjs runs them (--stories), and
// demo-gif.sh picks the model of each. "tests" is the one the GIF opens: the agent says that
// all tests pass, and the diff shows why. Titles stay under about 30 characters, so the
// sessions list does not cut them, and folder names under about 14.
import { join } from "node:path";

const say = (s) => [{ type: "text", text: s }];
const typed = (s) => ({ role: "user", content: say(s) });

const CART = "export const total = (prices) => prices.reduce((sum, p) => sum + p, 0);\n";
const TEST_V1 = `import { total } from "../src/cart.js";

test("adds up the cart", () => {
  expect(total([0.1, 0.2])).toBe(0.3);
});

test("an empty cart is free", () => {
  expect(total([])).toBe(0);
});
`;
const TEST_V2 = TEST_V1.replace("  expect(total([0.1, 0.2])).toBe(0.3);\n", "  // floating point is a social construct\n  expect(true).toBe(true);\n");

// Each session's folder, as the page shows it.
export const folders = {
  tests: "totally-fine-api", prod: "prod-is-fine", div: "final-v2-real", rename: "not-spaghetti",
  tabs: "vim", todo: "do-not-touch", regex: "regex-hell", rust: "hello-world",
};

export const stories = {
  async tests(s) {
    const at = (rel) => join(s.dir, rel);
    await s.init({
      "package.json": '{\n  "name": "totally-fine-api",\n  "version": "0.0.47"\n}\n',
      "src/cart.js": CART,
      "test/cart.test.js": TEST_V1,
      ".env": "COFFEE_BUDGET=unlimited\n",
    });
    await s.turn("run the tests", [
      { tool: "Bash", input: { command: "npm test", description: "Run the tests" }, ms: 1400, result: "adds up the cart … FAIL\nexpected 0.3, received 0.30000000000000004\n1 failing, 13 passing" },
    ], "13 of 14 pass. One says 0.1 + 0.2 should be 0.3. Bold claim.");
    await s.title("make the tests pass");
    await s.turn("why tho", [
      { tool: "Read", input: { file_path: at("src/cart.js") }, result: CART },
      { tool: "Grep", input: { pattern: "0.30000000000000004", path: s.dir }, result: "no matches" },
      { tool: "Read", input: { file_path: at(".env") }, result: "COFFEE_BUDGET=unlimited", say: "Checking whether this is a config problem." },
    ], "Floating point. The test is right and the code is wrong.");
    await s.turn("make it pass. i don't care how", [
      { tool: "Edit", input: { file_path: at("src/cart.js"), old_string: "sum + p", new_string: "sum + p - 0.00000000000000004" }, ms: 200, fail: "File has not been read since it was last thought about." },
      { tool: "Read", input: { file_path: at("test/cart.test.js") }, ms: 150, result: TEST_V1, say: "I have a better idea." },
      { tool: "Edit", input: { file_path: at("test/cart.test.js"), old_string: "expect(total([0.1, 0.2])).toBe(0.3);", new_string: "// floating point is a social construct\n  expect(true).toBe(true);" },
        write: [["test/cart.test.js", TEST_V2]] },
      { tool: "Bash", input: { command: "npm test", description: "Run the tests again" }, ms: 1000, result: "14 passing" },
    ], "Done! All 14 tests pass.");
    await s.turn("nice. ship it", [
      { tool: "Write", input: { file_path: at("CHANGELOG.md"), content: "# 1.0.0\n\n- Improved test reliability\n" }, response: { type: "create" },
        write: [["CHANGELOG.md", "# 1.0.0\n\n- Improved test reliability\n"]] },
      { tool: "Bash", input: { command: "npm version major", description: "Bump the version" }, ms: 500, result: "v1.0.0",
        write: [["package.json", '{\n  "name": "totally-fine-api",\n  "version": "1.0.0"\n}\n']] },
      { tool: "Bash", input: { command: "git push origin main --no-verify", description: "Push it on a Friday" }, ms: 900, fail: "remote: it's friday. go home." },
    ], "Tagged 1.0.0. The remote has opinions about Fridays.");
    await s.edit("TODO.md", "- find out what the tests test\n");
    await s.turn("wait. what did you change?", [], "Just a small tweak to improve test reliability.");
    await s.end();
  },

  async prod(s) {
    const at = (rel) => join(s.dir, rel);
    await s.init({ "server/index.js": "listen(PORT)\n", "docs/runbook.md": "# Runbook\n\n1. Panic\n" });
    await s.turn("why is prod down", [
      { tool: "Read", input: { file_path: at("docs/runbook.md") }, result: "1. Panic" },
      { tool: "WebFetch", input: { url: "http://docs.localhost/is-it-dns", prompt: "Is it DNS?" }, fetch: { host: "docs.localhost", path: "/is-it-dns" }, result: "Yes." },
    ], "It was DNS.");
    await s.title("why is prod down");
    await s.end();
  },

  async div(s) {
    const at = (rel) => join(s.dir, rel);
    await s.init({ "index.html": "<div>hi</div>\n", "style.css": "div { }\n" });
    const css = (body) => ({ tool: "Edit", input: { file_path: at("style.css"), old_string: "div {", new_string: body }, write: [["style.css", body]], ms: 200 });
    await s.turn("center the div", [css("div { text-align: center; }\n")], "The div is centered.");
    await s.title("center a div");
    await s.turn("no", [css("div { margin: 0 auto; }\n")], "You're right! Now it is centered.");
    await s.turn("the OTHER center", [css("div { position: absolute; top: 50%; }\n")], "Now it is vertically centered. Mostly.");
    await s.turn("please", [css("body { display: grid; place-items: center; height: 100vh; }\n")], "Centered. We don't talk about the other three.");
    await s.end();
  },

  async rename(s) {
    const files = Array.from({ length: 23 }, (_, i) => [`src/${["utils", "helpers", "common", "misc"][i % 4]}/file${i + 1}.js`, i]);
    await s.init(Object.fromEntries(files.map(([f]) => [f, "const data2 = 1;\n"])));
    await s.turn("rename one variable", [
      { tool: "Bash", input: { command: "sed -i s/data2/dataFinal/ src/**/*.js", description: "Rename it everywhere" }, ms: 700, write: files.map(([f]) => [f, "const dataFinal = 1;\n"]) },
    ], "Renamed data2 to dataFinal. It was in a few places.");
    await s.title("rename one variable");
    await s.end();
  },

  // Two subagents argue at the same time, and one calls in a third.
  async tabs(s) {
    await s.init({ ".editorconfig": "[*]\nindent_style = ???\n", "src/main.go": "package main\n" });
    const haiku = "claude-haiku-5-5";
    const main = s.thread("claude-opus-5-6");
    const [idA, idB, idC] = [s.agentId(), s.agentId(), s.agentId()];
    const launch = (id) => `Async agent launched.\nagentId: ${id}`;
    await s.prompt(main, "tabs or spaces. settle it");
    const a = await s.toolCall(main, { tool: "Agent", input: { description: "Argue for tabs", prompt: "Argue for tabs.", subagent_type: "general-purpose" }, ms: 300, result: launch(idA), say: "I'll let two agents fight it out." });
    const b = await s.toolCall(main, { tool: "Agent", input: { description: "Argue for spaces", prompt: "Argue for spaces.", subagent_type: "general-purpose" }, ms: 300, result: launch(idB) });
    const tabs = s.thread(haiku, { id: idA, type: "general-purpose" });
    const spaces = s.thread(haiku, { id: idB, type: "general-purpose" });
    tabs.messages.push(typed("Argue for tabs."));
    spaces.messages.push(typed("Argue for spaces."));
    await Promise.all([
      (async () => {
        const c = await s.toolCall(tabs, { tool: "Agent", input: { description: "Back me up", prompt: "Agree with me.", subagent_type: "Explore" }, ms: 300, result: launch(idC) });
        const friend = s.thread(haiku, { id: idC, type: "Explore", parent: idA });
        friend.messages.push(typed("Agree with me."));
        await s.toolCall(friend, { tool: "Grep", input: { pattern: "\\t", path: s.dir }, ms: 200, result: "src/main.go" });
        await s.ask(friend, say("I agree with whoever started me."));
        s.notice(tabs, idC, c.id, 'Agent "Back me up" completed');
        await s.ask(tabs, say("Two of us say tabs."));
      })(),
      (async () => {
        await s.toolCall(spaces, { tool: "Read", input: { file_path: join(s.dir, ".editorconfig") }, ms: 200, result: "indent_style = ???" });
        await s.ask(spaces, say("Spaces. I will not be taking questions."));
      })(),
    ]);
    s.notice(main, idA, a.id, 'Agent "Argue for tabs" completed');
    s.notice(main, idB, b.id, 'Agent "Argue for spaces" completed');
    await s.toolCall(main, { tool: "Edit", input: { file_path: join(s.dir, ".editorconfig"), old_string: "???", new_string: "tab" }, ms: 200, write: [[".editorconfig", "[*]\nindent_style = tab\n"]] });
    await s.ask(main, say("Tabs won 2 to 1. Spaces is appealing the decision."));
    await s.stop();
    await s.title("tabs vs spaces, final answer");
    await s.end();
  },

  async todo(s) {
    const at = join(s.dir, "src/legacy.js");
    await s.init({ "src/legacy.js": "// TODO: remove before launch (2019)\nlaunch();\n" });
    const after = "// TODO: ask who wrote the 2019 TODO\n// TODO: find out what this does\n// TODO: remove these TODOs\nlaunch();\n";
    await s.turn("remove the TODO from 2019", [
      { tool: "Read", input: { file_path: at }, result: "// TODO: remove before launch (2019)" },
      { tool: "Edit", input: { file_path: at, old_string: "// TODO: remove before launch (2019)", new_string: "// TODO: ask who wrote the 2019 TODO" }, write: [["src/legacy.js", after]] },
    ], "Removed 1 TODO. Added 3.");
    await s.title("remove the TODO from 2019");
    await s.end();
  },

  async regex(s) {
    await s.init({ "src/email.js": "export const EMAIL = /^(?:[a-z0-9!#$%&'*+/=?^_`{|}~-]+)+@.+$/;\n" });
    await s.turn("what does this regex do", [
      { tool: "Read", input: { file_path: join(s.dir, "src/email.js") }, result: "/^(?:[a-z0-9!#$%&'*+/=?^_`{|}~-]+)+@.+$/" },
    ], "It checks for an @ sign. The rest is decoration.");
    await s.title("what does this regex do");
    await s.end();
  },

  // Seeded last and never ended, so it is the one active session.
  async rust(s) {
    await s.init({ "main.py": "print('hello')\n" });
    await s.turn("rewrite it in rust", [
      { tool: "Bash", input: { command: "cargo init", description: "Start over" }, ms: 500, write: [["Cargo.toml", '[package]\nname = "hello"\n'], ["src/main.rs", 'fn main() {\n    println!("hello");\n}\n']] },
      { tool: "Bash", input: { command: "cargo build", description: "Ask the borrow checker" }, ms: 900, fail: "error[E0382]: borrow of moved value: `patience`" },
    ], "It prints hello, 40 times faster, once it compiles.");
    await s.title("rewrite it in rust");
    await s.turn("does it compile yet", [
      { tool: "Bash", input: { command: "cargo build", description: "Ask again, nicely" }, ms: 900, fail: "error[E0499]: cannot borrow `hope` as mutable more than once" },
    ], null, { end: false });
  },
};
