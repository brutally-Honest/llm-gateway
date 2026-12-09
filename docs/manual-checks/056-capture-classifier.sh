#!/bin/bash
# Spec 056, items 3-5: capture one session's calls and hook events from the installed
# gateway's store, sanitised on this machine, into one JSON file to send to the developer.
#
#   bash docs/manual-checks/056-capture-classifier.sh '<session page URL or id>'
#
# Options:
#   --store DIR      the capture store (default: capture.dir from the config, else
#                    $XDG_DATA_HOME/llm-gateway as launchd sees it, else
#                    ~/.local/share/llm-gateway)
#   --config FILE    the gateway config (default ~/.config/llm-gateway/config.yaml)
#   --gateway FILE   the gateway binary (default ~/.local/bin/gateway)
#   --out FILE       the output (default ~/056-classifier-sanitised.json; never overwritten
#                    unless --force)
#   --redact TERM    one more word to remove everywhere, case-insensitive (repeat it; use
#                    it for your company's name, domains, project and team names)
#   --force          overwrite --out
#
# Read only. It reads the store with `sqlite3 -readonly` (URI mode=ro) and `gateway dump`,
# which opens the store read-only too. It never runs doctor, install or launchctl other than
# `launchctl getenv`, and never writes to the store, the config or the service. The raw
# dumps are kept in a private temporary folder (mode 700) only while the script runs, and
# deleted when it exits, whatever happens.
#
# What is removed before the file is written:
#   - everything inside <user_claude_md>...</user_claude_md> (replaced by made-up
#     CLAUDE.md text) and inside every <system-reminder> (replaced by its first line, its
#     size and a hash);
#   - "Contents of <file>:" bodies, git status sections, thinking text and signatures,
#     request metadata (device and account ids);
#   - your user name, full name, host and computer names, home path, git name and email,
#     every email address, every URL whose host is not example.com, anthropic.com,
#     claude.com, claude.ai or localhost, the lines of your autoMode environment settings
#     (user and managed), every line of ~/.claude/CLAUDE.md, and each --redact term;
#   - UUIDs and SHA-256 hashes (replaced by stable placeholders, so links between calls
#     survive), MCP tool names, descriptions and schemas;
#   - every header value except the protocol headers listed in KEEP_HEADERS below;
#   - absolute times (kept as offsets from the session's first event).
# The system prompt and tool descriptions are kept (scrubbed) only for calls that look like
# the classifier; for other calls only their shape (first line, headings, size) is kept.
# The script stops without writing if any of your identifiers is still found in the output.
# Read the file before you send it.
#
# Needs only what macOS ships: bash 3.2, sqlite3, openssl, sed, osascript (JavaScript).
set -eu

die() { echo "056-capture: $*" >&2; exit 1; }

session="" store="" force=0
config="$HOME/.config/llm-gateway/config.yaml"
gateway="$HOME/.local/bin/gateway"
out="$HOME/056-classifier-sanitised.json"
extra=""
while [ $# -gt 0 ]; do
	case "$1" in
	--store) [ $# -ge 2 ] || die "--store needs a folder"; store=$2; shift 2 ;;
	--config) [ $# -ge 2 ] || die "--config needs a file"; config=$2; shift 2 ;;
	--gateway) [ $# -ge 2 ] || die "--gateway needs a file"; gateway=$2; shift 2 ;;
	--out) [ $# -ge 2 ] || die "--out needs a file"; out=$2; shift 2 ;;
	--redact) [ $# -ge 2 ] || die "--redact needs a word"; extra="$extra
$2"; shift 2 ;;
	--force) force=1; shift ;;
	-h | --help) sed -n '2,20p' "$0"; exit 0 ;;
	-*) die "unknown option $1 (see --help)" ;;
	*) [ -z "$session" ] || die "one session only"; session=$1; shift ;;
	esac
done
[ -n "$session" ] || die "give the session page URL or its id (see --help)"
[ -x "$gateway" ] || die "no gateway binary at $gateway (use --gateway)"
[ -f "$config" ] || die "no config at $config (use --config)"
if [ -e "$out" ] && [ "$force" -ne 1 ]; then die "$out exists; remove it or add --force"; fi

# The session id is the last part of the page URL (#/sessions/<id>): base64url of
# ["<principal>","<client>","<session key>"].
id=${session##*#/sessions/}
id=${id%%[/?#]*}
case "$id" in '' | *[!A-Za-z0-9_-]*) die "that is not a session id: $id" ;; esac
b64=$(printf '%s' "$id" | tr '_-' '/+')
while [ $((${#b64} % 4)) -ne 0 ]; do b64="$b64="; done
decoded=$(printf '%s\n' "$b64" | openssl base64 -d -A 2>/dev/null) || die "cannot decode the session id"
field() { printf '%s' "$decoded" | sed -n 's/^\["\([^"]*\)","\([^"]*\)","\([^"]*\)"\]$/\'"$1"'/p'; }
principal=$(field 1) client=$(field 2) key=$(field 3)
for v in "$principal" "$client" "$key"; do
	case "$v" in '' | *[!A-Za-z0-9._:@-]*) die "unexpected session id contents" ;; esac
done

# The store: as the gateway under its service finds it, unless --store says.
if [ -z "$store" ]; then
	store=$(sed -n 's/^[[:space:]]*dir:[[:space:]]*//p' "$config" | head -n 1 | sed "s/^[\"']//; s/[\"'][[:space:]]*\$//; s/[[:space:]]*#.*\$//")
fi
if [ -z "$store" ] && [ "$(uname)" = Darwin ]; then
	xdg=$(launchctl getenv XDG_DATA_HOME 2>/dev/null || true)
	[ -n "$xdg" ] && store="$xdg/llm-gateway"
fi
[ -n "$store" ] || store="${XDG_DATA_HOME:-$HOME/.local/share}/llm-gateway"
[ -f "$store/gateway.db" ] || die "no store at $store (use --store)"
echo "store: $store"

umask 077
work=$(mktemp -d "${TMPDIR:-/tmp}/056-capture.XXXXXX")
trap 'rm -rf "$work"' EXIT INT TERM HUP

db="file:${store// /%20}/gateway.db?mode=ro"
q() { sqlite3 -readonly -batch -noheader -separator '	' "$db" "$1"; }
where="principal_id='$principal' AND client='$client' AND session_key='$key'"
base="(SELECT min(t) FROM (SELECT started_at AS t FROM exchanges WHERE $where UNION ALL SELECT received_at FROM hook_events WHERE $where))"
q "SELECT request_id, started_at - $base, ended_at - $base FROM exchanges WHERE $where ORDER BY started_at, request_id" >"$work/exchanges.tsv"
q "SELECT h.id, h.seq, hex(h.phase), hex(h.source_name), hex(h.tool_name), hex(coalesce(h.tool_use_id,'')), hex(h.agent_id), hex(h.agent_type), h.received_at - $base, coalesce(c.location,''), coalesce(c.size,0), CASE WHEN c.location = 'inline' THEN hex(c.data) ELSE '' END, hex(coalesce(h.work_dir,'')) FROM hook_events h LEFT JOIN content c ON c.hash = h.payload_hash WHERE h.principal_id='$principal' AND h.client='$client' AND h.session_key='$key' ORDER BY h.received_at, h.seq, h.id" >"$work/hooks.tsv"
n=$(wc -l <"$work/exchanges.tsv" | tr -d ' ')
[ "$n" -gt 0 ] || die "no calls stored for that session"
echo "calls: $n, hook events: $(wc -l <"$work/hooks.tsv" | tr -d ' ')"

i=0
while IFS='	' read -r rid _ _; do
	i=$((i + 1))
	GATEWAY_CAPTURE_DIR="$store" "$gateway" dump -config "$config" "$rid" >"$work/dump-$i.txt" 2>&1 ||
		die "gateway dump failed for call $i: $(head -c 300 "$work/dump-$i.txt")"
done <"$work/exchanges.tsv"

# Words that identify you, one per line; the sanitiser drops ones under 3 characters.
# names.txt holds people's names, which are also removed word by word.
{
	id -un
	if [ "$(uname)" = Darwin ]; then
		scutil --get ComputerName 2>/dev/null || true
		scutil --get LocalHostName 2>/dev/null || true
		scutil --get HostName 2>/dev/null || true
	fi
	hostname 2>/dev/null || true
	hostname -s 2>/dev/null || true
	git config --global user.email 2>/dev/null || true
	printf '%s\n' "$HOME"
	printf '%s\n' "$extra"
} >"$work/terms.txt"
{
	if [ "$(uname)" = Darwin ]; then
		id -F 2>/dev/null || true
	else
		getent passwd "$(id -un)" 2>/dev/null | cut -d: -f5 | cut -d, -f1 || true
	fi
	git config --global user.name 2>/dev/null || true
} >"$work/names.txt"
printf '%s\n' "$HOME/.claude/settings.json" "$HOME/.claude/settings.local.json" \
	"/Library/Application Support/ClaudeCode/managed-settings.json" \
	"/etc/claude-code/managed-settings.json" >"$work/settings-files.txt"
printf '%s\n' "$HOME/.claude/CLAUDE.md" >"$work/claude-md-files.txt"
printf '%s\t%s\t%s\n' "$principal" "$client" "$key" >"$work/session.tsv"

cat >"$work/sanitise.js" <<'JS'
'use strict';
// The 056 sanitiser. Runs under `osascript -l JavaScript` (macOS) or node (the test).
var MADE_UP_CLAUDE_MD = '# Made-up CLAUDE.md (056 capture)\n\n- Prefer small, focused commits.\n' +
	'- Run the tests before you push.\n- Explain trade-offs in one or two lines.\n';
var SAFE_HOSTS = ['example.com', 'anthropic.com', 'claude.com', 'claude.ai', 'localhost', '127.0.0.1'];
var KEEP_HEADERS = ['accept', 'accept-encoding', 'anthropic-beta', 'anthropic-version', 'content-type',
	'content-length', 'content-encoding', 'user-agent', 'x-app', 'x-claude-code-session-id',
	'x-stainless-arch', 'x-stainless-lang', 'x-stainless-os', 'x-stainless-package-version',
	'x-stainless-retry-count', 'x-stainless-runtime', 'x-stainless-runtime-version', 'x-stainless-timeout',
	'transfer-encoding', 'cache-control'];
var SALT = Math.floor(Math.random() * 4294967296) >>> 0;

function makeIO() {
	if (typeof ObjC !== 'undefined') {
		ObjC.import('Foundation');
		return {
			read: function (p) {
				var s = $.NSString.stringWithContentsOfFileEncodingError(p, $.NSUTF8StringEncoding, null);
				return (s && !s.isNil()) ? ObjC.unwrap(s) : null;
			},
			write: function (p, text) {
				if (!$(text).writeToFileAtomicallyEncodingError(p, true, $.NSUTF8StringEncoding, null)) {
					throw new Error('cannot write ' + p);
				}
			}
		};
	}
	var fs = require('fs');
	return {
		read: function (p) { try { return fs.readFileSync(p, 'utf8'); } catch (e) { return null; } },
		write: function (p, text) { fs.writeFileSync(p, text, { mode: 384 }); }
	};
}

function h(s) {
	var x = (0x811c9dc5 ^ SALT) >>> 0;
	for (var i = 0; i < s.length; i++) { x ^= s.charCodeAt(i); x = Math.imul(x, 0x01000193) >>> 0; }
	return ('0000000' + x.toString(16)).slice(-8);
}
function bytes(s) { return unescape(encodeURIComponent(s)).length; }
function fromHex(hex) {
	if (!hex) return '';
	try { return decodeURIComponent(hex.replace(/(..)/g, '%$1')); } catch (e) { return null; }
}
function escapeRe(s) { return s.replace(/[.*+?^${}()|[\]\\\/]/g, '\\$&'); }
// termRe matches a term as a whole word where its ends are word characters, so a short
// name part never eats the middle of another word ("Pro" never matches inside "prompt").
function termRe(t) {
	var pre = /^\w/.test(t) ? '(^|[^A-Za-z0-9])' : '()';
	var post = /\w$/.test(t) ? '(?![A-Za-z0-9])' : '';
	return new RegExp(pre + escapeRe(t) + post, 'gi');
}
function lines(text) { return (text || '').split('\n').map(function (l) { return l.trim(); }); }

var S = {
	uuids: {}, uuidN: 0, uuidOut: {}, shas: {}, shaN: 0,
	exact: [],   // long literal lines removed wherever they appear (env settings, CLAUDE.md)
	terms: [],   // identifying words, case-insensitive
	termRes: []
};

function uuidFor(u) {
	var k = u.toLowerCase();
	if (S.uuidOut[k]) return u;
	if (!S.uuids[k]) {
		S.uuidN++;
		var v = '00000000-0000-4000-8000-' + ('000000000000' + S.uuidN).slice(-12);
		S.uuids[k] = v; S.uuidOut[v] = true;
	}
	return S.uuids[k];
}
function shaFor(x) {
	if (!S.shas[x]) { S.shaN++; S.shas[x] = 'sha-' + S.shaN; }
	return S.shas[x];
}
function hostSafe(host) {
	host = host.toLowerCase().replace(/:\d+$/, '');
	for (var i = 0; i < SAFE_HOSTS.length; i++) {
		var s = SAFE_HOSTS[i];
		if (host === s || host.slice(-(s.length + 1)) === '.' + s) return true;
	}
	return false;
}

// generic removes identifiers from any text.
function generic(s) {
	for (var i = 0; i < S.exact.length; i++) {
		if (s.indexOf(S.exact[i]) >= 0) s = s.split(S.exact[i]).join('[056: removed line #' + h(S.exact[i]) + ']');
	}
	s = s.replace(/\bhttps?:\/\/[^\s"'<>`)\]\\]+/g, function (u) {
		var m = /^https?:\/\/([^\/?#]+)/.exec(u);
		return (m && hostSafe(m[1].replace(/^[^@]*@/, ''))) ? u : 'https://redacted.example/' + h(u);
	});
	s = s.replace(/[A-Za-z0-9._%+-]+@([A-Za-z0-9-]+\.)+[A-Za-z]{2,}/g, function (e) {
		return /@anthropic\.com$/i.test(e) ? e : 'user@example.com';
	});
	s = s.replace(/\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b/g, uuidFor);
	s = s.replace(/\b[0-9a-f]{64}\b/g, shaFor);
	s = s.replace(/\bmcp__[A-Za-z0-9_-]+/g, function (n) { return /^mcp__redacted_/.test(n) ? n : mcpName(n); });
	s = s.replace(/\/(Users|home)\/[^\/\s"'\\:]+/g, '/$1/user');
	s = s.replace(/-(Users|home)-[A-Za-z0-9._]+/g, '-$1-user');
	for (var j = 0; j < S.termRes.length; j++) s = s.replace(S.termRes[j], '$1[redacted]');
	return s;
}

// contentsLine keeps a "Contents of <path> (<what>):" line with the path cut to its file
// name: a project folder's name can identify a company.
function contentsLine(l) {
	return l.replace(/^Contents of (\S+)/, function (m, p) {
		var base = p.split('/').pop();
		return 'Contents of [folder #' + h(p.slice(0, p.length - base.length)) + ']/' + base;
	});
}

// reminderShape keeps a reminder's first line (Claude Code's own preamble, cut to 100
// characters), its "Contents of" lines and its size. Headings are dropped: inside a
// reminder they are usually the user's own CLAUDE.md text.
function reminderShape(inner) {
	var first = '';
	var ls = inner.split('\n');
	for (var i = 0; i < ls.length; i++) { if (ls[i].trim()) { first = ls[i].trim(); break; } }
	var heads = ls.filter(function (l) { return /^Contents of \S+.*:\s*$/.test(l) && l !== first; });
	return '\n' + generic(first.slice(0, 100)) + '\n' +
		heads.map(function (l) { return generic(contentsLine(l).slice(0, 200)); }).join('\n') + (heads.length ? '\n' : '') +
		'[056: reminder text removed, ' + bytes(inner) + ' bytes, #' + h(inner) + ']\n';
}

// scrub removes private blocks, then identifiers.
function scrub(s) {
	if (typeof s !== 'string' || s === '') return s;
	s = s.replace(/<user_claude_md>([\s\S]*?)(<\/user_claude_md>|$)/g, function (m, inner, close) {
		return '<user_claude_md>\n' + MADE_UP_CLAUDE_MD + '[056: ' + bytes(inner) + ' bytes of real CLAUDE.md text removed, #' +
			h(inner) + ']\n' + close;
	});
	s = s.replace(/<system-reminder>([\s\S]*?)(<\/system-reminder>|$)/g, function (m, inner, close) {
		return '<system-reminder>' + reminderShape(inner) + close;
	});
	s = s.replace(/(Contents of [^\n]*:)\n\n([\s\S]*?)(?=\n\nContents of |\n*<\/|$)/g, function (m, head, body) {
		return contentsLine(head) + '\n\n' + MADE_UP_CLAUDE_MD + '[056: ' + bytes(body) + ' bytes removed, #' + h(body) + ']';
	});
	s = s.replace(/(#\s*gitStatus\b|\bgitStatus:)[\s\S]*?(?=\n# |\n<\/|$)/g, function (m, head) {
		return head + '\n[056: git status removed, ' + bytes(m) + ' bytes]';
	});
	return generic(s);
}

// shape keeps a long text's outline only: first line, top-level headings (Claude Code's
// own section names; deeper ones name MCP servers and skills), bare tags, size.
function shape(text, what) {
	var ls = text.split('\n');
	var first = '';
	for (var i = 0; i < ls.length; i++) { if (ls[i].trim()) { first = ls[i].trim(); break; } }
	var heads = ls.filter(function (l) { return /^# /.test(l) || /^<\/?[a-z_-]+>$/.test(l.trim()); });
	return generic(first.slice(0, 160)) + '\n' + heads.map(function (l) { return generic(l.slice(0, 120)); }).join('\n') +
		'\n[056: ' + what + ' removed, ' + bytes(text) + ' bytes, #' + h(text) + ']';
}

// fullSystem keeps a classifier's system text, scrubbed, with "**Key**: value" lines
// (the autoMode environment format) reduced to their key.
function fullSystem(text) {
	text = text.replace(/^(\s*[-*]?\s*\*\*[^*\n]+\*\*\s*:)[^\n]*$/gm, function (m, key) {
		return key + ' [056: value removed #' + h(m) + ']';
	});
	return scrub(text);
}

function walk(v) {
	if (Array.isArray(v)) return v.map(walk);
	if (v && typeof v === 'object') {
		// An MCP tool's definition, wherever it appears (tools list, or a tool block sent
		// mid-conversation): its server and tool names and its texts can name a company.
		if (typeof v.name === 'string' && /^mcp__/.test(v.name) && ('description' in v || 'input_schema' in v)) return tool(v, false);
		var o = {};
		Object.keys(v).forEach(function (k) { o[k] = walkKey(v[k], k); });
		return o;
	}
	return typeof v === 'string' ? scrub(v) : v;
}
function mcpName(n) { return 'mcp__redacted_' + h(n.split('__')[1] || '') + '__' + h(n); }
function walkKey(v, k) {
	if (k === 'thinking' && typeof v === 'string') return '[056: thinking removed, ' + bytes(v) + ' bytes]';
	if ((k === 'signature' || k === 'data') && typeof v === 'string') return '[056: removed]';
	if (k === 'metadata' && v && typeof v === 'object' && !Array.isArray(v)) {
		var m = {};
		Object.keys(v).forEach(function (x) { m[x] = '[056: removed]'; });
		return m;
	}
	if (k === 'name' && typeof v === 'string' && /^mcp__/.test(v)) return mcpName(v);
	return walk(v);
}

function tool(t, keepText) {
	if (!t || typeof t !== 'object') return walk(t);
	var o = {};
	var mcp = typeof t.name === 'string' && /^mcp__/.test(t.name);
	Object.keys(t).forEach(function (k) {
		if (k === 'description' && typeof t[k] === 'string') {
			o[k] = (keepText && !mcp) ? scrub(t[k]) : shape(t[k], 'tool description');
		} else if (k === 'input_schema' && mcp) {
			o[k] = { '056': 'MCP tool schema removed' };
		} else {
			o[k] = walkKey(t[k], k);
		}
	});
	return o;
}

function requestBody(raw, keepText) {
	var b;
	try { b = JSON.parse(raw); } catch (e) { return { '056_unparsed_text': scrub(raw) }; }
	var o = {};
	Object.keys(b).forEach(function (k) {
		if (k === 'system') {
			var sys = b.system;
			var fix = function (t) { return keepText ? fullSystem(t) : shape(t, 'system text'); };
			if (typeof sys === 'string') o.system = fix(sys);
			else if (Array.isArray(sys)) {
				o.system = sys.map(function (blk) {
					if (!blk || typeof blk !== 'object') return walk(blk);
					var c = {};
					Object.keys(blk).forEach(function (x) { c[x] = (x === 'text' && typeof blk[x] === 'string') ? fix(blk[x]) : walkKey(blk[x], x); });
					return c;
				});
			} else o.system = walk(sys);
		} else if (k === 'messages' && Array.isArray(b.messages)) {
			// A system-role message in the conversation (Claude Code sends the environment,
			// folders, skills and MCP notes this way) is treated like the system prompt.
			var sysFix = function (t) { return keepText ? fullSystem(t) : shape(t, 'system message text'); };
			o.messages = b.messages.map(function (m) {
				if (!m || typeof m !== 'object' || m.role !== 'system') return walk(m);
				var c = {};
				Object.keys(m).forEach(function (x) {
					if (x !== 'content') { c[x] = walkKey(m[x], x); return; }
					if (typeof m.content === 'string') { c.content = sysFix(m.content); return; }
					c.content = Array.isArray(m.content) ? m.content.map(function (blk) {
						if (!blk || typeof blk !== 'object') return walk(blk);
						var bb = {};
						Object.keys(blk).forEach(function (y) { bb[y] = (y === 'text' && typeof blk[y] === 'string') ? sysFix(blk[y]) : walkKey(blk[y], y); });
						return bb;
					}) : walk(m.content);
				});
				return c;
			});
		} else if (k === 'tools' && Array.isArray(b.tools)) {
			o.tools = b.tools.map(function (t) { return tool(t, keepText); });
		} else {
			o[k] = walkKey(b[k], k);
		}
	});
	return o;
}

// sse parses a stream, merges each content block's deltas into one (so a word split
// across deltas is still found), then scrubs.
function sse(raw) {
	var evs = [];
	raw.split('\n').forEach(function (line) {
		if (line.indexOf('event: ') === 0) evs.push({ event: line.slice(7) });
		else if (line.indexOf('data: ') === 0) {
			var d = line.slice(6);
			var last = evs[evs.length - 1];
			var parsed;
			try { parsed = JSON.parse(d); } catch (e) { parsed = undefined; }
			if (last && !('data' in last) && !('data_text' in last)) {
				if (parsed === undefined) last.data_text = d; else last.data = parsed;
			} else evs.push(parsed === undefined ? { data_text: d } : { data: parsed });
		} else if (line.trim() !== '' && line.charAt(0) !== ':') evs.push({ line: line });
	});
	var out = [];
	evs.forEach(function (e) {
		var prev = out[out.length - 1];
		var d = e.data, pd = prev && prev.data;
		if (d && pd && d.type === 'content_block_delta' && pd.type === 'content_block_delta' &&
			d.index === pd.index && d.delta && pd.delta && d.delta.type === pd.delta.type) {
			var f = { text_delta: 'text', input_json_delta: 'partial_json', thinking_delta: 'thinking' }[d.delta.type];
			if (f) { pd.delta[f] = (pd.delta[f] || '') + (d.delta[f] || ''); prev.merged = (prev.merged || 1) + 1; return; }
		}
		out.push(e);
	});
	return out.map(function (e) {
		var o = {};
		Object.keys(e).forEach(function (k) { o[k] = (k === 'data') ? walk(e[k]) : (k === 'event' || k === 'merged') ? e[k] : scrub(e[k]); });
		return o;
	});
}

function headers(hd) {
	var o = {};
	Object.keys(hd || {}).forEach(function (k) {
		o[k] = KEEP_HEADERS.indexOf(k.toLowerCase()) >= 0 ? (hd[k] || []).map(scrub) : ['[056: removed]'];
	});
	return o;
}

function parseDump(text) {
	var ls = text.split('\n');
	var row = JSON.parse(ls[0]);
	var sec = {}, cur = null, notes = {};
	for (var i = 1; i < ls.length; i++) {
		var m = /^== (request body|response body|events)(.*)$/.exec(ls[i]);
		if (m) { cur = m[1]; sec[cur] = []; notes[cur] = m[2].trim(); continue; }
		if (cur) sec[cur].push(ls[i]);
	}
	return { row: row, sec: sec, notes: notes };
}

function looksLike(reqRaw, respRaw) {
	if (/<user_claude_md>/.test(reqRaw)) return 'classifier: CLAUDE.md';
	if (/<transcript>/.test(reqRaw)) return 'classifier: transcript';
	if (/<severity>/.test(reqRaw) || /<severity>/.test(respRaw || '')) return 'classifier: other';
	return '';
}

function run(argv) {
	var io = makeIO();
	var work = argv[0], outPath = argv[1];
	var readOr = function (p) { var t = io.read(p); if (t === null) throw new Error('cannot read ' + p); return t; };

	// What identifies the user.
	var terms = lines(readOr(work + '/terms.txt')).filter(function (t) { return t.length >= 3; });
	lines(readOr(work + '/names.txt')).forEach(function (n) {
		if (n.length < 3) return;
		terms.push(n);
		n.split(/\s+/).forEach(function (p) { p = p.replace(/['’]s$/i, ''); if (p.length >= 3) terms.push(p); });
	});
	terms.slice().forEach(function (t) {
		var at = t.indexOf('@');
		if (at > 0) {
			terms.push(t.slice(0, at));
			var dom = t.slice(at + 1);
			if (!/^(gmail|googlemail|icloud|me|mac|outlook|hotmail|live|yahoo|proton|protonmail)\./i.test(dom)) {
				terms.push(dom);
				if (dom.split('.')[0].length >= 3) terms.push(dom.split('.')[0]);
			}
		}
		if (/\.local$/i.test(t)) terms.push(t.replace(/\.local$/i, ''));
	});
	var seen = {};
	S.terms = terms.filter(function (t) { var k = t.toLowerCase(); if (t.length < 3 || seen[k]) return false; seen[k] = 1; return true; })
		.sort(function (a, b) { return b.length - a.length; });
	S.termRes = S.terms.map(termRe);

	// autoMode settings lines and CLAUDE.md lines are removed wherever they appear.
	var exact = [];
	var collect = function (v) {
		if (typeof v === 'string') { v.split('\n').forEach(function (l) { if (l.trim().length >= 12) exact.push(l.trim()); }); }
		else if (Array.isArray(v)) v.forEach(collect);
		else if (v && typeof v === 'object') Object.keys(v).forEach(function (k) { collect(v[k]); });
	};
	lines(readOr(work + '/settings-files.txt')).forEach(function (p) {
		if (!p) return;
		var t = io.read(p);
		if (t === null) return;
		try { var j = JSON.parse(t); if (j && j.autoMode) collect(j.autoMode); } catch (e) { /* not JSON: skipped */ }
	});
	lines(readOr(work + '/claude-md-files.txt')).forEach(function (p) {
		if (!p) return;
		var t = io.read(p);
		if (t !== null) lines(t).forEach(function (l) { if (l.length >= 24) exact.push(l); });
	});
	var seenX = {};
	S.exact = exact.filter(function (l) { if (seenX[l]) return false; seenX[l] = 1; return true; })
		.sort(function (a, b) { return b.length - a.length; });

	var sess = readOr(work + '/session.tsv').replace(/\n$/, '').split('\t');
	var exRows = readOr(work + '/exchanges.tsv').split('\n').filter(Boolean).map(function (l) { return l.split('\t'); });

	var calls = [], models = {}, claudeVersion = '';
	exRows.forEach(function (r, i) {
		var d = parseDump(readOr(work + '/dump-' + (i + 1) + '.txt'));
		var reqRaw = (d.sec['request body'] || []).join('\n');
		var respRaw = (d.sec['response body'] || []).join('\n');
		var kind = looksLike(reqRaw, respRaw);
		var row = d.row;
		var ua = ((row.request_headers || {})['User-Agent'] || [''])[0];
		var mv = /claude-cli\/([0-9][^ ]*)/.exec(ua);
		if (mv) claudeVersion = mv[1];
		var req = reqRaw ? requestBody(reqRaw, kind !== '') : null;
		var ct = (((row.response_headers || {})['Content-Type'] || [''])[0] || '').toLowerCase();
		var resp;
		if (!respRaw) resp = null;
		else if (ct.indexOf('text/event-stream') === 0) resp = { kind: 'sse', events: sse(respRaw) };
		else { try { resp = { kind: 'json', body: walk(JSON.parse(respRaw)) }; } catch (e) { resp = { kind: 'text', text: scrub(respRaw) }; } }
		var rh = row.request_headers, sh = row.response_headers;
		delete row.request_headers; delete row.response_headers;
		row.started_at = Number(r[1]); row.ended_at = Number(r[2]);
		var crow = walk(row);
		crow.request_headers = headers(rh); crow.response_headers = headers(sh);
		var model = req && req.model ? String(req.model) : '';
		models[model || '(none)'] = (models[model || '(none)'] || 0) + 1;
		calls.push({
			n: i + 1, offset_ms: Math.round(Number(r[1]) / 1e6), looks_like: kind,
			row: crow, request_body_note: d.notes['request body'] || '', response_body_note: d.notes['response body'] || '',
			request: req, response: resp,
			events: (d.sec.events || []).filter(Boolean).map(function (l) { try { return walk(JSON.parse(l)); } catch (e) { return scrub(l); } })
		});
	});

	var hookCounts = {}, blobs = 0;
	var hooks = readOr(work + '/hooks.tsv').split('\n').filter(Boolean).map(function (l) {
		var c = l.split('\t');
		var o = {
			id: Number(c[0]), seq: Number(c[1]), phase: fromHex(c[2]), source_name: fromHex(c[3]), tool_name: fromHex(c[4]),
			tool_use_id: scrub(fromHex(c[5])), agent_id: scrub(fromHex(c[6])), agent_type: scrub(fromHex(c[7])),
			received_at: Number(c[8]), offset_ms: Math.round(Number(c[8]) / 1e6), payload_location: c[9], payload_size: Number(c[10]),
			work_dir: scrub(fromHex(c[12]))
		};
		hookCounts[o.source_name] = (hookCounts[o.source_name] || 0) + 1;
		if (c[9] === 'inline') {
			var t = fromHex(c[11]);
			try { o.payload = walk(JSON.parse(t)); } catch (e) { o.payload_text = scrub(t || ''); }
		} else {
			blobs++;
			o.payload_note = 'stored as a compressed blob (over 4 KiB); not read';
		}
		return o;
	});

	var doc = {
		format: 'llm-gateway-056-capture/1',
		claude_code_version: claudeVersion,
		session: { principal: generic(sess[0]), client: sess[1], key: generic(sess[2]) },
		times: 'nanoseconds from the session\'s first call or hook event',
		notes: ['Sanitised on the capturing machine by docs/manual-checks/056-capture-classifier.sh.',
			'Every [056: ...] marker is a removal; equal originals have equal markers within this file.'],
		calls: calls,
		hooks: hooks
	};
	var text = JSON.stringify(doc, null, 1) + '\n';

	// Last check: nothing identifying may remain.
	var left = [];
	S.terms.forEach(function (t) { if (termRe(t).test(text)) left.push(t); });
	S.exact.forEach(function (l) { if (text.indexOf(l) >= 0) left.push('a settings or CLAUDE.md line'); });
	if (left.length) throw new Error('identifiers still in the output, nothing written: ' + left.join(', '));
	io.write(outPath, text);

	var sum = [];
	sum.push('Claude Code ' + (claudeVersion || '(unknown)') + '; calls: ' + calls.length + '; models: ' +
		Object.keys(models).map(function (m) { return m + ' x' + models[m]; }).join(', '));
	calls.forEach(function (c) {
		var mt = c.request && c.request.max_tokens !== undefined ? c.request.max_tokens : '-';
		var nt = c.request && Array.isArray(c.request.tools) ? c.request.tools.length : 0;
		sum.push('  #' + c.n + '  +' + (c.offset_ms / 1000).toFixed(3) + 's  ' + ((c.request && c.request.model) || '-') +
			'  status ' + c.row.status + '  max_tokens ' + mt + '  tools ' + nt + (c.looks_like ? '  <- looks like ' + c.looks_like : ''));
	});
	var cl = calls.filter(function (c) { return c.looks_like; }).map(function (c) { return '#' + c.n; });
	sum.push('looks like the classifier: ' + (cl.length ? cl.join(', ') : 'none'));
	sum.push('hook events: ' + hooks.length + ' (' + Object.keys(hookCounts).map(function (k) { return k + ' ' + hookCounts[k]; }).join(', ') +
		')' + (blobs ? '; ' + blobs + ' payloads too big to read here' : ''));
	sum.push('removed: ' + S.terms.length + ' identifying words, ' + S.exact.length + ' settings/CLAUDE.md lines, ' +
		S.uuidN + ' UUIDs, ' + S.shaN + ' hashes');
	return sum.join('\n');
}

if (typeof process !== 'undefined' && process.argv && typeof ObjC === 'undefined') {
	try { console.log(run(process.argv.slice(2))); } catch (e) { console.error('056-capture: ' + e.message); process.exit(1); }
}
JS

if [ -n "${JS_ENGINE:-}" ]; then
	summary=$("$JS_ENGINE" "$work/sanitise.js" "$work" "$out")
elif [ "$(uname)" = Darwin ]; then
	summary=$(osascript -l JavaScript "$work/sanitise.js" "$work" "$out")
else
	summary=$(node "$work/sanitise.js" "$work" "$out")
fi
chmod 600 "$out"
echo "wrote $out ($(wc -c <"$out" | tr -d ' ') bytes)"
printf '%s\n' "$summary"
echo "Read it before you send it, for example: grep -i -n '<your company>' '$out'"
