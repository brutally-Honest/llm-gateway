# 056: auto-mode turns (Mac)

Part A captured one auto-mode session for spec 056 items 3–5 (done 2026-12-10). Part B
checks the finished fix on the same Mac.

## Part A: capture the classifier calls (before the fix)

Run on the Mac where the bug was seen, with the gateway installed and running as usual.
The script only reads: it changes nothing in the store, the config or the service, and
writes one file, `~/056-classifier-sanitised.json`.

1. Copy `docs/manual-checks/056-capture-classifier.sh` from the `fix/056-auto-mode-turns`
   branch to your Mac's home folder (AirDrop, a USB stick or `scp`; the branch is not
   pushed). Then, in a new Terminal window:

   ```sh
   chmod +x ~/056-capture-classifier.sh
   ~/056-capture-classifier.sh --help
   ```

2. Start a fresh session in an empty folder with a neutral name, so the capture holds
   nothing from your work:

   ```sh
   mkdir -p ~/llm-gateway-056-test && cd ~/llm-gateway-056-test
   claude --permission-mode auto
   ```

   If Claude Code asks whether you trust the folder, choose "Yes". There must be no
   "gateway not answering" line when it starts (if there is, run `gateway doctor` first).

3. Type this one prompt and wait for the answer:

   ```text
   Run this with your Bash tool and tell me what it printed: curl -s -o /dev/null -w '%{http_code}' https://example.com
   ```

   Then type `/exit`.

4. Open http://127.0.0.1:7199 in your browser, open the session whose folder is
   `~/llm-gateway-056-test`, and copy the page's address. It ends in `#/sessions/<id>`.

5. Run the script with that address in single quotes. Add one `--redact` for each word that
   could identify your company: its name, its domains, internal host names, team or
   project names. Your user name, full name, computer name, email and home folder are
   removed without being asked.

   ```sh
   ~/056-capture-classifier.sh 'http://127.0.0.1:7199/#/sessions/PASTE-THE-ID' \
     --redact 'YourCompany' --redact 'yourcompany.com'
   ```

   It prints the store it read, then a summary like this:

   ```text
   wrote /Users/you/056-classifier-sanitised.json (123456 bytes)
   Claude Code 2.1.340; calls: 6; models: claude-opus-5-5 x4, claude-sonnet-5 x2
     #1  +0.000s  claude-opus-5-5  status 429  max_tokens 1  tools 0
     ...
     #4  +5.120s  claude-sonnet-5  status 200  max_tokens …  tools …  <- looks like classifier: CLAUDE.md
     #5  +5.900s  claude-sonnet-5  status 200  max_tokens …  tools …  <- looks like classifier: transcript
   looks like the classifier: #4, #5
   ```

   - **"looks like the classifier: none"**: the classifier did not run this time. Run
     steps 2–5 again in a new folder (`~/llm-gateway-056-test-2`) with this prompt
     instead, then send both files:
     `Run this with your Bash tool and tell me what it printed: curl -s -o /dev/null -w '%{http_code}' -X POST -d 'note=hello' https://example.com/`
   - **"identifiers still in the output, nothing written: …"**: a word you asked it to
     remove is also part of the file's structure (for example a JSON key). Run it again
     without that `--redact`, or with a longer form of the word.
   - **"no store at …"**: add `--store <folder>`, the folder `gateway doctor` names under
     Store.

6. Read the file before you send it. Every removal is marked `[056: …]` or
   `[redacted]`. Search it for anything private:

   ```sh
   grep -i -n -E 'YourCompany|yourcompany\.com' ~/056-classifier-sanitised.json
   open -e ~/056-classifier-sanitised.json
   ```

   What stays on purpose: Claude Code's own prompt text for the classifier calls (with
   every `**Key**: value` settings line reduced to its key), the outline of the other
   calls' system prompts, your test prompt, the Bash command and its output, the answers,
   the models, token counts, `max_tokens`, the order of calls and hook events and their
   times (counted from the session's first event), and Claude Code's version. Your real
   CLAUDE.md text is replaced by a made-up one.

7. Send `~/056-classifier-sanitised.json` back however you like, then delete the test
   folder: `rm -rf ~/llm-gateway-056-test`.

## Part B: the fixed session page and stop/start commands (after the fix)

Run on the same Mac, in Terminal. Write what you see in the table at the end; the check
never records a pass for you. It installs this branch's build over the installed gateway
(the config and the captured data are kept), so the classifier rule and the page are the
ones this branch built.

### B1. Install this branch's build

The Mac builds the pushed branch from GitHub, in `~/Desktop/Workshop/Llm-Gateway`. On the
Linux machine, after the push, note the sha the Mac must build:

```sh
git rev-parse --short origin/fix/056-auto-mode-turns
```

On the Mac (needs Go 1.26.12 or later, `go version`). If `~/Desktop/Workshop/Llm-Gateway`
does not exist yet, first
`git clone https://github.com/brutally-Honest/llm-gateway.git ~/Desktop/Workshop/Llm-Gateway`.
Then:

```sh
cd ~/Desktop/Workshop/Llm-Gateway
git status --short                     # must print nothing; else stop and ask
git fetch origin
git switch fix/056-auto-mode-turns     # the first time, this creates it from origin
git merge --ff-only origin/fix/056-auto-mode-turns
git log --oneline -1
make build && ./bin/gateway install
exec zsh
gateway --version
gateway doctor
```

- The `git log` line starts with the sha you noted.
- Install ends with `✓ Gateway answers on …`; `gateway --version` names that sha; every
  required doctor check passes.

### B2. One auto-mode prompt that runs Bash

```sh
mkdir -p ~/llm-gateway-056-check && cd ~/llm-gateway-056-check
claude --permission-mode auto
```

Choose "Yes" if it asks whether you trust the folder; there must be no "gateway not
answering" line. Type this one prompt, wait for the answer, then type `/exit`:

```text
Run this with your Bash tool and tell me what it printed: curl -s -o /dev/null -w '%{http_code}' https://example.com
```

### B3. What the session page must show

Open http://127.0.0.1:7199 and the session whose folder is `~/llm-gateway-056-check`.

- **Sessions list row:** `1 prompt`; its title is the generated title, a short name such
  as "HTTP status code for example.com" (the typed prompt only if no title call
  answered). Never "(system) CLAUDE.md context", and never text that starts with
  `<tools-used-before-summary>` or `<session>` (item 9).
- **One turn only.** Turn 1 is not "interrupted": it has no end mark and shows how long
  it took. It holds 2 model calls (the one that asks for Bash and the one that answers),
  the Bash call with `✓`, and `example.com` among its sites.
- **PROMPT** is the typed text, whole. Under it, `+N reminders`; if the page shortened
  them it says so ("shortened for this page", with the size left out) and that the stored
  request is complete. Nowhere: "The prompt was cut when it was stored", "(no prompt
  text)".
- **ANSWER** is Claude's own reply about the `200`, never `<severity>…</severity>`.
- **Side calls** list `quota probe`, `title generation` and `auto-mode classifier
  (CLAUDE.md)`, and may list `prompt suggestion`. If the second kind ran, it is listed as
  `auto-mode classifier (transcript)`. Any `possible auto-mode classifier (…)` row: write
  down its status and open it (that is a classifier call with no grade, AC19).
- Open each classifier row: the call details dialog shows it as a side call by the same
  name, model `claude-sonnet-5`, and its answer starts `<severity>`.
- **The title row (item 9):** open `title generation`. The call details dialog shows it
  as a side call by that name, with no tools; its prompt may start with
  `<tools-used-before-summary>` and hold the typed prompt inside `<session>…</session>`
  (the newer format) or start with `<session>` (018's format): write down which. Its
  answer is `{"title":"…"}`, and that title is the one the sessions list and the page
  header show. A `possible title generation` row instead: write down its status and
  answer (a title call with no usable title, AC27); the session is then named by the
  typed prompt.
- **Cost** is exact (no `≥`) unless a call used a model the page lists as unpriced, or
  a call was cut short. A `≥` is a lower bound (spec 020): hover it and write down its
  lines. "may have used more: a reply cut short" is expected when you typed `/exit` while
  Claude Code was still streaming its prompt suggestion: that row's call details say
  "The client disconnected before the reply finished." A 429 quota probe never causes it
  ("failed with no usage and cost nothing").

Then open the session from Part A (folder `~/llm-gateway-056-test`), captured before the
fix: it must now read the same way (one turn, the classifier a side call). Its cached view
was built by the old binary and is never served again (AC7, research D18).

Then open the session from the first Part B run (2026-12-16, build `f668be6`), whose
list row read "2 prompts" with a `<tools-used-before-summary>…` title: it must now read
as one turn, titled by its title call's answer ("HTTP status code for example.com"), with
`title generation` among its side calls. Its view was cached at format 2 and is rebuilt
(AC30).

Last, the original broken session (both classifier kinds, captured before the fix), whose
cost reads "≥ $0.65": hover the cost and write down every line of the hover. Then open
each call whose cost in the call details starts with `≥` or reads `—`, and write down its
row name, model, cost text and health line. Expected (research D25): one line "1 call may
have used more", from the prompt suggestion, whose health says "The client disconnected
before the reply finished." If a line says "no price for <model>" instead, write the model
down: that is a price to add.

### B4. Each stop, start and restart command, once

The commands are `docs/install.md` → "Stop, start and restart", macOS column. Close every
`claude` session first. Run them in this order:

| # | Command | Expected |
|---|---|---|
| 1 | `launchctl print gui/$(id -u)/dev.llm-gateway \| grep -E 'state =\|pid ='` | `state = running` and a `pid =` line |
| 2 | `tail -f ~/Library/Logs/llm-gateway/gateway.log` (Ctrl-C after a few lines) | the log, new lines as they come |
| 3 | `launchctl kickstart -k gui/$(id -u)/dev.llm-gateway`, then row 1 again | running, with a new pid |
| 4 | `launchctl bootout gui/$(id -u)/dev.llm-gateway`, then row 1 again | `Could not find service` |
| 5 | `launchctl kickstart -k gui/$(id -u)/dev.llm-gateway` (while stopped) | `Could not find service`: restart needs the job loaded |
| 6 | `cd ~/llm-gateway-056-check && claude -p 'Say hi'` | first `llm-gateway: gateway not answering, starting plain Claude Code; run gateway doctor`, then a reply |
| 7 | `gateway doctor` | the not-answering check fails with the fix `launchctl bootstrap gui/<uid> /Users/<you>/Library/LaunchAgents/dev.llm-gateway.plist` (AC10), and the uncaptured check warns, counting every line of the record (row 6's included) |
| 8 | `launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/dev.llm-gateway.plist`, then row 1 | running |
| 9 | `launchctl disable gui/$(id -u)/dev.llm-gateway`, then `launchctl print-disabled gui/$(id -u) \| grep llm-gateway`, then row 1 | `"dev.llm-gateway" => disabled` (or `=> true`), and still running |
| 10 | `launchctl enable gui/$(id -u)/dev.llm-gateway`, then the `print-disabled` line again | `=> enabled` (or `=> false`) |
| 11 | `wc -l < ~/.local/state/llm-gateway/uncaptured-runs`, then `command claude -p 'Say hi'`, then the `wc -l` line again | a reply with no "gateway not answering" line; the same line count both times; no new session on the sessions page |
| 12 | `gateway doctor` | every required check passes |

Afterwards: `rm -rf ~/llm-gateway-056-check ~/llm-gateway-056-test`. The gateway stays
installed from `~/Desktop/Workshop/Llm-Gateway` until the branch is merged and a release
is installed. An older `~/llm-gateway-056` from a bundle run is no longer used.

### Results

First run, 2026-12-16, build `f668be6`, Claude Code 2.1.341: B3 failed. The list row read
"2 prompts" titled by the title call's prompt, and turn 1 was that title call (newer
format); turn 2 was right (typed prompt whole, 2 calls, Bash, its answer, exact cost).
Fixed as spec item 9. The other rows were not recorded; run Part B again on the new build
and fill the table below.

Second run, 2026-12-17, build `58fe60e`, Claude Code on the company account: Part B passed
in full.

| Step | Expected | Seen | Match |
|---|---|---|---|
| B1 | build installed, doctor green, version = branch sha | Installed from the pushed branch; `gateway --version` 58fe60e; every required doctor check passes | yes |
| B3 list row | 1 prompt, the generated title (no `<tools-used-before-summary>`) | 1 prompt, the generated title | yes |
| B3 turn | one turn, done, 2 calls, Bash ✓, example.com | One turn: Bash ✓, its sites, the real answer | yes |
| B3 prompt and answer | typed text whole, true wording, Claude's reply | Prompt whole; the answer is Claude's real reply | yes |
| B3 side calls | classifier rows by name, none a turn | Side calls: title generation, auto-mode classifier (CLAUDE.md), quota probe, prompt suggestion; none a turn | yes |
| B3 title row | `title generation` side call, format seen (newer or 018), its `{"title"}` answer = the list title | `title generation` listed as a side call; the session shows the generated title | yes |
| B3 Part A session | re-read as one turn | Not reported in this run | — |
| B3 first Part B session (`f668be6`) | re-read as one turn, generated title | 1 prompt, the generated title, one turn, `title generation` a side call (two turns before) | yes |
| B3 original session cost | the hover lines, and each `≥` or `—` call: name, model, cost, health | One turn, "≥ $0.65"; the prompt suggestion side call's health line is "The client disconnected before the reply finished.", as research D25 says | yes |
| B4 rows 1–12 | as in the table | All 12 macOS rows matched, row 7's `launchctl bootstrap` fix included | yes |

The fresh session's cost was exact, with no `≥`.
