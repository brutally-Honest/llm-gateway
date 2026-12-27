import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createSessionsPage, uncapturedText } from "../web/sessions-page.js";
import { StubElement, installDom, textOf, withClass } from "./dom-stub.js";

// spec 051 (#24) AC21, E14: the line beside the heading say how many runs missed the gateway in the range.
test("uncapturedTextSaysNothingUnlessKnownAndAboveZero", () => {
  assert.equal(uncapturedText(null), "");
  assert.equal(uncapturedText({ known: false, count: 0 }), "", "an install from before 051 says nothing");
  assert.equal(uncapturedText({ known: true, count: 0 }), "");
  assert.equal(uncapturedText({ known: true, count: 1 }), "1 run not captured: the gateway was down");
  assert.equal(uncapturedText({ known: true, count: 3 }), "3 runs not captured: the gateway was down");
});

function mount() {
  installDom();
  Object.assign(document, {
    createDocumentFragment: () => new StubElement("fragment"),
    createTextNode: (text) => Object.assign(new StubElement("text"), { textContent: text }),
  });
  const page = createSessionsPage({ onMore() {} });
  page.update({ items: [], loaded: true });
  return page;
}
const line = (page) => withClass(withClass(page.el, "title-row")[0], "sl-missed")[0];
const totals = { sessions: 1, calls: 1, changed: 0, sites: 0, input: { value: 1, unreported: 0 }, output: { value: 1, unreported: 0 } };

// spec 066 AC10: the line is always there, empty when there is nothing to say, so the list
// below never moves
test("theUncapturedLineSaysSoOnlyWhenThereAreRunsAndKeepsItsPlace", () => {
  const page = mount();
  const first = line(page);
  assert.equal(textOf(first), "", "before any answer");
  page.update({ items: [], loaded: true, today: { ...totals, uncaptured: { known: true, count: 2 } } });
  assert.equal(textOf(line(page)), "2 runs not captured: the gateway was down");
  page.update({ items: [], loaded: true, today: { ...totals, uncaptured: { known: true, count: 0 } } });
  assert.equal(textOf(line(page)), "", "zero runs: nothing said");
  assert.equal(line(page).title, "");
  page.update({ items: [], loaded: true, today: { ...totals, uncaptured: { known: false, count: 0 } } });
  assert.equal(textOf(line(page)), "", "not known: nothing said");
  page.update({ items: [], loaded: true, today: null, todayLoading: true });
  assert.equal(textOf(line(page)), "", "while the first range loads: nothing said");
  assert.equal(line(page), first, "one line, never rebuilt");
  const css = readFileSync(new URL("../web/style.css", import.meta.url), "utf8");
  const [, body] = css.match(/\n\.sl-missed \{([^}]*)\}/);
  assert.match(body, /flex: 1 1 0; min-width: 0/, "it takes what the row has left, never a new line");
  assert.match(body, /white-space: nowrap/);
  // in a narrow window it shares the second line with the account, which keeps its place while unseen
  assert.match(css, /\.sl-missed \{ order: 3; flex-basis: calc\(100% - 12rem\); \}\n\.sl-account \{ order: 4; \}/);
  assert.match(css, /\n\.sl-account\.off \{ visibility: hidden; \}/, "so its line is there while both are away");
});
