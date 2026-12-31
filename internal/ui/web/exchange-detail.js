import { getBody } from "./api.js";
import { DASH, dur, el, exactTokens, skeleton, timeNode, tokens } from "./fmt.js";
import { cell, chip, factList, failedBox, keepFocus, loadingBox, stateBox, strip, table, titleRow } from "./parts.js";
import { breadcrumb } from "./route.js";
import { clientName } from "./terms.js";
import { copyButton } from "./tool-card.js";

// One call's own page (#/exchanges/ID, specs 013 and 017 AC12, 073 AC13): how it ended, its
// tokens and times, its details, its headers (the Headers link of a call lands on them, research
// D43 of spec 017) and its two bodies, each read when it is first opened.

// notProxied says that the call did not come through the gateway (076), so it may lack what only
// the proxy sees: headers, method, path, status, the time to the first byte.
const notProxied = (x) => Boolean(x.origin) && x.origin !== "proxy";

// statusOf is the call's status: under 400 is ok; from 400 on, or with none recorded, it failed.
export function statusOf(x) {
  // a call read from a session file may have no status: that is not a failure
  if (!x.status && !x.status_word && notProxied(x)) return { tone: "", glyph: "–", text: "status not known" };
  const word = x.status_word || (x.status ? `status ${x.status}` : "no status");
  return x.status && x.status < 400 ? { tone: "ok", glyph: "✓", text: word } : { tone: "bad", glyph: "✗", text: word };
}

const spaced = (s) => String(s || "unknown").replace(/_/g, " ");

// parseText is how the stored bodies were read, as glyph and word.
export function parseText(p) {
  if (p === "ok") return "✓ ok";
  if (p === "failed") return "✗ failed";
  return `– ${spaced(p)}`;
}

// usageFacts are the call's four counts, whole on hover; "—" where the call did not report one, never 0.
function usageFacts(u) {
  const has = u && u.has_usage;
  const why = u ? (has ? "" : `no count: ${spaced(u.no_usage)}`) : "not a model call";
  if (!has) return [{ key: "tokens", value: DASH, label: `tokens, ${why}` }];
  return [["input", "tokens in"], ["output", "tokens out"], ["cache_write", "cache write"], ["cache_read", "cache read"]].map(([k, label]) => ({
    key: k,
    value: tokens(u[k]),
    label: u.partial ? `${label}, so far` : label,
    title: [exactTokens(u[k]), u.partial ? "The answer broke off, so the count may be too low." : ""].filter(Boolean).join("\n"),
  }));
}

function headersTable(title, h) {
  const names = Object.keys(h || {}).sort();
  if (names.length === 0) return el("p", "muted", "No headers stored.");
  const t = table({ label: title, columns: [{ text: "Name", cls: "hname" }, { text: "Value", cls: "hvalue" }] });
  for (const n of names) {
    const tr = el("tr");
    tr.append(cell(n, "hname"), cell((h[n] || []).join(", "), "hvalue"));
    t.body.append(tr);
  }
  return t.el;
}

// headersSection folds one header table behind a native <details>; its summary counts them.
function headersSection(title, h, id) {
  const d = el("details", "hdrs");
  d.append(el("summary", "", `${title} (${Object.keys(h || {}).length})`), headersTable(title, h));
  if (id) {
    d.id = id;
    d.tabIndex = -1;
  }
  return d;
}

// captureFacts are what went wrong while the call was recorded; none means it is here in full.
function captureFacts(x) {
  const bad = (text) => chip("warn", text, { glyph: "!" });
  return [
    x.request_truncated && ["Request", bad("cut, the stored copy is shorter")],
    x.request_incomplete && ["Request", bad("incomplete, the client did not send all of it")],
    x.response_truncated && ["Response", bad("cut, the stored copy is shorter")],
    x.client_disconnected && ["Client", bad("disconnected before the end")],
    x.upstream_aborted && ["Provider", bad("broke off the answer")],
    x.gateway_error && ["Gateway error", bad(x.gateway_error)],
  ].filter(Boolean);
}

// bodySection is closed until opened. The raw body is fetched on the first open only, and
// a body the call's own facts say is not stored is never requested.
function bodySection(id, part, stored, captureTruncated, missing = "") {
  const title = part === "request" ? "Request body" : "Response body";
  const d = el("details", "body");
  d.append(el("summary", "", title));
  const holder = el("div");
  d.append(holder);
  if (!stored) {
    holder.append(el("p", "muted", missing ? `The request is not recorded: ${missing}.` : "This body was not stored."));
    return d;
  }
  if (captureTruncated) holder.append(el("p", "muted", "This body was cut while it was recorded: what is here is not all of it."));
  let loaded = false;
  d.addEventListener("toggle", async () => {
    if (!d.open || loaded) return;
    loaded = true;
    const notice = skeleton("Loading the body…", 4, "lines");
    holder.append(notice);
    try {
      const { text, truncated } = await getBody(id, part);
      notice.remove();
      holder.append(copyButton(() => text), el("pre", "", text));
      if (truncated) holder.append(el("p", "muted", "Only the first 5 MB are shown."));
    } catch (e) {
      notice.remove();
      if (e.code === "body_not_stored") {
        holder.append(el("p", "muted", "This body was not stored."));
      } else {
        // a failed load may be retried by opening the section again
        loaded = false;
        holder.append(el("p", "error", e.message));
      }
    }
  });
  return d;
}

// exchangeTitle is the page's title: the call's number in its session, else "Call".
export const exchangeTitle = (x) => (x && x.call_n ? `Call #${x.call_n}` : "Call");

// createExchangePage returns { el, render(state) }; state = { exchange, err, focus, retry }, the
// call as the API answers it or null while it loads. focus "headers" opens the request headers,
// scrolls to them and moves the focus there once they are drawn.
export function createExchangePage() {
  const box = el("div", "page loose-page exchange-page");
  const carded = (node) => {
    const c = el("div", "card");
    c.append(node);
    return c;
  };
  let h1 = null; // takes the focus when "Try again" is gone
  return {
    el: box,
    render: (state) => keepFocus(box, () => draw(state), () => h1),
  };
  function draw({ exchange: x, err = null, focus = "", retry = null }) {
    const trail = breadcrumb({ name: "exchange", id: x ? x.id : "" }, x ? { sessionId: x.session_id || "", sessionTitle: x.session_title || "" } : null);
    const head = titleRow({ title: exchangeTitle(x), trail });
    h1 = head.h1;
    if (err) {
      const gone = err.status === 404;
      const state = gone
        ? stateBox({ title: "This call is not here", text: "It was deleted by a cleanup, or the address is wrong.", action: { text: "All sessions", href: "#/" } })
        : failedBox("this call", err, retry);
      return box.replaceChildren(head.el, carded(state));
    }
    if (!x) return box.replaceChildren(head.el, carded(loadingBox("Loading the call…")));
    const st = statusOf(x);
    head.el.append(chip(st.tone, st.text, { glyph: st.glyph }), el("code", "", [x.method, x.path].filter(Boolean).join(" ") || "method and path not known"));

    const numbers = strip("The call in numbers");
    numbers.set([
      ...usageFacts(x.usage),
      { key: "ttfb", value: dur(x.ttfb_ms), label: "to the first byte" },
      { key: "took", value: dur(x.duration_ms), label: "in all" },
    ]);
    let session = "none";
    if (x.session_id) {
      session = el("a", "", x.session_title || "this session");
      session.href = `#/sessions/${encodeURIComponent(x.session_id)}`;
    }
    const problems = captureFacts(x);
    const details = factList([
      ["Session", session],
      ["Model", x.model || "none recorded"],
      ["Client", x.client && x.client !== "unknown" ? clientName(x.client) : "unknown", x.client],
      ["Protocol", x.protocol || "unknown"],
      ["Started", timeNode(x.started_at)],
      ["Ended", timeNode(x.ended_at)],
      // how it was sent is not known of a call that did not pass through
      notProxied(x) ? null : ["Answer", x.stream ? "streamed" : "sent in one piece"],
      x.parse === "ok" ? null : ["Read by the gateway", parseText(x.parse)],
      ...(problems.length || notProxied(x) ? problems : [["Recorded", "in full"]]),
    ]);
    // a call that did not pass through has no headers, and no heading for them
    const has = (h) => !notProxied(x) || Object.keys(h || {}).length > 0;
    const reqHead = has(x.request_headers) ? headersSection("Request headers", x.request_headers, "headers") : null;
    const folds = el("div", "card xp-folds");
    folds.append(
      ...[reqHead, has(x.response_headers) ? headersSection("Response headers", x.response_headers) : null].filter(Boolean),
      bodySection(x.id, "request", x.request_body_stored, x.request_truncated, x.request_missing),
      bodySection(x.id, "response", x.response_body_stored, x.response_truncated),
    );
    const note = x.origin_note ? [el("p", "muted-note", x.origin_note)] : [];
    box.replaceChildren(head.el, ...note, numbers.el, details, folds);
    if (focus === "headers" && reqHead) {
      reqHead.open = true; // the Headers link asked for them
      if (typeof reqHead.scrollIntoView === "function") reqHead.scrollIntoView({ block: "start" });
      if (typeof reqHead.focus === "function") reqHead.focus();
    }
  }
}

// createUnknownPage is what an address that names no page shows: what happened and the way on.
export function createUnknownPage() {
  const box = el("div", "page loose-page unknown-page");
  box.append(
    titleRow({ title: "There is no page at this address" }).el,
    carded404(),
  );
  return { el: box };
}

function carded404() {
  const c = el("div", "card");
  c.append(stateBox({ title: "Nothing to show here", text: "The address may be old, or a part of it is missing.", action: { text: "All sessions", href: "#/" } }));
  return c;
}
