# 053: the claude function's reasons, doctor's identity row, the kept settings keys

Covers spec 053 #24 (AC18, AC19), #11 (AC20) and #4/#22 (AC7-AC10a).

Status: **run 2026-12-07** (2026-12-06 and 2026-12-07, in the container of 053-container.md,
Claude Code stub). Findings F1-F8 are fixed on this branch; 053-recheck.md re-runs them.

Setup: `053-container.md` steps 1-5, a reset, then `~/gateway install --yes`. `claude` is the
stub: it prints `claude stub: <its arguments>`, so `--settings …` in its output means the
function sent it through the gateway. `zsh -ic` loads `~/.zshrc`, as a new terminal does.

## 1. Gateway up: no line (AC19)

```sh
zsh -ic 'claude -p hi'; echo "exit $?"; ~/.local/bin/gateway doctor | grep -i identity
```

Expected: `claude stub: --settings /home/gw/.config/llm-gateway/claude-settings.json -p hi`
(or `$HOME`-expanded), no `llm-gateway:` line, `exit 0`; doctor's row
`✓ Gateway identity … the gateway on 127.0.0.1:7197 proved its identity`.

Seen: 2026-12-07, pass: the function printed the reason and doctor matched it.

## 2. Gateway stopped

```sh
systemctl --user stop llm-gateway.service; wc -l < ~/.local/state/llm-gateway/uncaptured-runs 2>/dev/null; zsh -ic 'claude -p hi'; wc -l < ~/.local/state/llm-gateway/uncaptured-runs; ~/.local/bin/gateway doctor | grep -i -A1 identity; systemctl --user start llm-gateway.service
```

Expected: `llm-gateway: gateway not answering, starting plain Claude Code; run gateway doctor`
on one line, then `claude stub: -p hi`; the record's line count grows by one; doctor's row is
`! … gateway not answering` with the start command as its fix.

Seen: 2026-12-07, pass: the function printed the reason and doctor matched it. Found F6: doctor's
identity row has no fix line for this reason.

## 3. Token file readable by others

```sh
chmod 644 ~/.local/state/llm-gateway/gateway-token; zsh -ic 'claude -p hi'; ~/.local/bin/gateway doctor | grep -i identity; systemctl --user restart llm-gateway.service
```

Expected: `llm-gateway: token file refused (readable by group or others), starting plain
Claude Code; run gateway doctor`; doctor says the same reason. The restart writes a fresh 0600
token.

Seen: 2026-12-07, pass: the function printed the reason and doctor matched it. Found F6: doctor's
identity row has no fix line for this reason.

## 4. A token the gateway does not hold

```sh
head -c 32 /dev/urandom > ~/.local/state/llm-gateway/gateway-token; chmod 600 ~/.local/state/llm-gateway/gateway-token; zsh -ic 'claude -p hi'; ~/.local/bin/gateway doctor | grep -i identity; systemctl --user restart llm-gateway.service
```

Expected: `llm-gateway: identity check failed (wrong answer), starting plain Claude Code; run
gateway doctor`; doctor says the same reason.

Seen: 2026-12-07, pass: the function printed the reason and doctor matched it.

## 5. The binary missing

```sh
mv ~/.local/bin/gateway ~/gateway.moved; zsh -ic 'claude -p hi'; mv ~/gateway.moved ~/.local/bin/gateway
```

Expected: `llm-gateway: gateway binary missing, starting plain Claude Code; run gateway
doctor`, then `claude stub: -p hi`.

Seen: 2026-12-07, pass: the function printed the reason and doctor matched it.

## 6. The user's settings keys survive a reinstall (#4, #22)

```sh
python3 - <<'EOF'
import json, os
p = os.path.expanduser('~/.config/llm-gateway/claude-settings.json')
d = json.load(open(p))
d.setdefault('sandbox', {}).setdefault('network', {})['allowAllUnixSockets'] = True
d.setdefault('env', {})['FOO'] = 'bar'
d['env']['ANTHROPIC_API_KEY'] = 'sk-not-a-real-key'
d['env']['ANTHROPIC_BASE_URL'] = 'http://127.0.0.1:9999'
d = {k: d[k] for k in reversed(list(d))}
json.dump(d, open(p, 'w'), indent=4)
EOF
~/.local/bin/gateway install --yes | tee /tmp/reinstall.txt; grep -c sk-not-a-real-key /tmp/reinstall.txt; python3 -c "import json,os; d=json.load(open(os.path.expanduser('~/.config/llm-gateway/claude-settings.json'))); print(d['env']['FOO'], d['env']['ANTHROPIC_API_KEY'], d['env']['ANTHROPIC_BASE_URL'], d.get('sandbox',{}).get('network',{}).get('allowAllUnixSockets'))"
```

Expected:
- The Plan shows `settings  update` with a diff of only `ANTHROPIC_BASE_URL`
  (`-…:9999`, `+http://127.0.0.1:7197…`); Notes say once that the file's keys were put in a
  stable order and nothing of yours was removed.
- `0`: the fake key never appears in the output.
- The last line: `bar sk-not-a-real-key http://127.0.0.1:7197… True` (the sandbox value is
  `None` if the sandbox was off at install; the key is still kept).
- Run `~/.local/bin/gateway install --yes | grep -c 'stable order'` again: `0`.

Seen: 2026-12-07, pass: the user's keys kept, only ANTHROPIC_BASE_URL corrected, the fake key not
printed, the stable-order note once. Found F7: ANTHROPIC_API_KEY sorted next to the changed
ANTHROPIC_BASE_URL but did not show as diff context; whether that masking is by design is
answered in the 053 PR description.
