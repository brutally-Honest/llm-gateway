import test from "node:test";
import assert from "node:assert/strict";
import { createSessionsPage, uncapturedText } from "../web/sessions-page.js";
import { StubElement, installDom, textOf, withClass } from "./dom-stub.js";

// spec 051 (#24) AC21, E14: the tiles say how many runs missed the gateway in the range.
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
const line = (page) => withClass(withClass(page.el, "today")[0], "uncaptured")[0];
const totals = { sessions: 1, calls: 1, changed: 0, sites: 0, input: { value: 1, unreported: 0 }, output: { value: 1, unreported: 0 } };

test("tilesShowTheUncapturedLineOnlyWhenThereAreRuns", () => {
  const page = mount();
  page.update({ items: [], loaded: true, today: { ...totals, uncaptured: { known: true, count: 2 } } });
  assert.equal(textOf(line(page)), "2 runs not captured: the gateway was down");
  page.update({ items: [], loaded: true, today: { ...totals, uncaptured: { known: true, count: 0 } } });
  assert.equal(line(page), undefined, "zero runs: no line");
  page.update({ items: [], loaded: true, today: { ...totals, uncaptured: { known: false, count: 0 } } });
  assert.equal(line(page), undefined, "not known: no line");
  page.update({ items: [], loaded: true, today: { ...totals, uncaptured: { known: true, count: 2 } }, todayLoading: true });
  assert.equal(line(page), undefined, "while the range loads: no line");
});
