// The one place where times, tokens, durations, counts and sizes become text (073 AC8); money is
// cost.js, the one module that writes an amount. No page formats a number or a time by itself:
// formats.test.js looks for it. "—" means not known, and is never written for a 0.

export const DASH = "—";
const two = (n) => String(n).padStart(2, "0");
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const dateOf = (iso) => {
  const d = iso instanceof Date ? iso : new Date(iso || "");
  return Number.isNaN(d.getTime()) ? null : d;
};
const hhmm = (d) => `${two(d.getHours())}:${two(d.getMinutes())}`;
const sameDay = (a, b) => a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();

// when is an instant in local time, 24-hour: 04:39 today, 25 Dec 18:20 this year and
// 25 Dec 2025 before that. exact() is what its hover holds.
export function when(iso, now = new Date()) {
  const d = dateOf(iso);
  if (!d) return DASH;
  if (sameDay(d, now)) return hhmm(d);
  const day = `${d.getDate()} ${MONTHS[d.getMonth()]}`;
  return d.getFullYear() === now.getFullYear() ? `${day} ${hhmm(d)}` : `${day} ${d.getFullYear()}`;
}

// dayWhen is an instant a day or so ahead: "today, 09:14", "tomorrow, 09:14", and any other day
// as when() says it.
export function dayWhen(iso, now = new Date()) {
  const d = dateOf(iso);
  if (!d) return DASH;
  if (sameDay(d, now)) return `today, ${hhmm(d)}`;
  if (sameDay(d, new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1))) return `tomorrow, ${hhmm(d)}`;
  return when(d, now);
}

// exact is an instant in full, seconds included: 26 Dec 2026, 04:38:12; "" when unknown.
export function exact(iso) {
  const d = dateOf(iso);
  return d ? `${d.getDate()} ${MONTHS[d.getMonth()]} ${d.getFullYear()}, ${hhmm(d)}:${two(d.getSeconds())}` : "";
}

// span is from when to when: the day is said once when both are on it.
export function span(from, to, now = new Date()) {
  const a = dateOf(from);
  const b = dateOf(to);
  if (!a || !b) return when(a || b, now);
  const [x, y] = [when(a, now), when(b, now)];
  if (x === y) return x;
  if (sameDay(a, b)) return a.getFullYear() === now.getFullYear() ? `${x} to ${hhmm(b)}` : x;
  return `${x} to ${y}`;
}

// timeNode is a <time> with when() as its text and exact() on hover.
export function timeNode(iso, cls = "", now = new Date()) {
  const t = el("time", cls, when(iso, now));
  if (dateOf(iso)) {
    t.dateTime = iso;
    t.title = exact(iso);
  }
  return t;
}

// dur renders milliseconds as 0.4s, 32s, 2m 05s or 1h 03m; "—" when unknown.
export function dur(ms) {
  if (ms === null || ms === undefined) return DASH;
  const tenths = Math.round(ms / 100) / 10;
  if (tenths < 10) return `${tenths.toFixed(1)}s`;
  const total = Math.round(ms / 1000);
  if (total < 60) return `${total}s`;
  const m = Math.floor(total / 60);
  if (m < 60) return `${m}m ${two(total % 60)}s`;
  return `${Math.floor(m / 60)}h ${two(m % 60)}m`;
}

// durShort is dur where little room is: whole minutes from ten on (49m), hours with minutes
// (1h 52m), and whole hours from a hundred (312h).
export function durShort(ms) {
  if (ms === null || ms === undefined || ms < 599500) return dur(ms);
  const m = Math.round(ms / 60000);
  if (m < 60) return `${m}m`;
  return m < 6000 ? `${Math.floor(m / 60)}h ${two(m % 60)}m` : `${num(Math.round(m / 60))}h`;
}

// num renders a count with digit grouping; "—" when unknown, never 0.
export const num = (n) => (n === null || n === undefined ? DASH : Number(n).toLocaleString("en-US"));

// tokens renders a token count as 850, 7.3k, 95k or 15.1M; its hover holds num(). A value that
// is not a number stays as it is.
export function tokens(v) {
  if (v === null || v === undefined || v === "") return DASH;
  const n = Number(v);
  if (Number.isNaN(n)) return String(v);
  if (n < 1000) return String(n);
  if (n < 9950) return `${(n / 1e3).toFixed(1)}k`;
  if (n < 999500) return `${Math.round(n / 1e3)}k`;
  if (n < 999.95e6) return `${(n / 1e6).toFixed(1)}M`;
  return `${(n / 1e9).toFixed(1)}B`;
}

// signedTokens and signed render a change with its sign, short and whole; "—" when unknown.
export const signedTokens = (n) => (n === null || n === undefined ? DASH : `${n >= 0 ? "+" : "−"}${tokens(Math.abs(n))}`);
export const signed = (n) => (n === null || n === undefined ? DASH : `${n >= 0 ? "+" : "−"}${num(Math.abs(n))}`);

// exactTokens is the hover of a token count, the whole number; "" when unknown.
export const exactTokens = (n) => (n === null || n === undefined ? "" : `${num(n)} tokens`);

// bytes renders a size in the 1024 units, one decimal from KB up; "—" when unknown.
export function bytes(n) {
  if (typeof n !== "number" || !Number.isFinite(n) || n < 0) return DASH;
  if (n < 1024) return `${n} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let v = n / 1024;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(1)} ${units[i]}`;
}

// plural is "1 file" or "3 files".
export const plural = (n, one, many = `${one}s`) => `${num(n ?? 0)} ${n === 1 ? one : many}`;

// el builds an element; all text goes in through textContent, never as HTML.
export function el(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined && text !== null) e.textContent = String(text);
  return e;
}

// reconcile makes parent's children exactly `want`, in order, touching only what differs, so
// a node kept in the list stays in the document (no remove and re-insert, which would reset
// its scroll position and focus).
export function reconcile(parent, want) {
  const keep = new Set(want);
  for (const c of [...parent.children]) if (!keep.has(c)) c.remove();
  want.forEach((node, i) => {
    if (parent.children[i] !== node) parent.insertBefore(node, parent.children[i] || null);
  });
}

// skeleton is what a part of the page shows while its data loads (027 C4): one line saying
// what is coming, read out as a status, over a few shimmering bars of the size of the
// rows to come. cls adds a shape ("rows", "lines", "cards").
export function skeleton(label, bars = 3, cls = "") {
  const box = el("div", `loading${cls ? ` ${cls}` : ""}`);
  box.setAttribute("role", "status");
  box.append(el("p", "muted-note", label));
  for (let i = 0; i < bars; i++) {
    const bar = el("div", "skel");
    bar.setAttribute("aria-hidden", "true");
    box.append(bar);
  }
  return box;
}

// button builds a real button that runs onClick.
export function button(cls, text, onClick) {
  const b = el("button", cls, text);
  b.type = "button";
  if (onClick) b.addEventListener("click", onClick);
  return b;
}

// mark is a status as glyph and word ({ glyph, word } from the view); the glyph alone
// when alone is set (an ok tool line).
export const markText = (m, alone = false) => (m ? (alone ? m.glyph : `${m.glyph} ${m.word}`) : "");
