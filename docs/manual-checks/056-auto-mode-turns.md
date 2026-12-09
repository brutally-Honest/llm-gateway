# 056: auto-mode turns (Mac)

Part A captures one auto-mode session for spec 056 items 3–5 and is done first. Part B
checks the finished fix and is written at the end of the build.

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

Written at the end of the build: one auto-mode prompt that runs Bash and what the session
page must show, then each stop, start and restart command from `docs/install.md` run once.
