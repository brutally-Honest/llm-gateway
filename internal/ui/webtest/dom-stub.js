// Minimal DOM stubs: just enough for the page builders to run under node. Elements keep
// their children, class names, text and listeners so tests can walk the tree.
export class StubElement {
  constructor(tag) {
    this.tagName = tag;
    this.parentNode = null;
    this.className = "";
    this.children = [];
    this.textContent = "";
    this.attrs = {};
    this.listeners = {};
    this.open = false;
    this.styleProps = {};
    this.style = { setProperty: (k, v) => { this.styleProps[k] = v; } };
    this.dataset = {};
    this.value = "";
    this.classes = new Set();
    this.classList = { add: (c) => this.classes.add(c), contains: (c) => this.classes.has(c), remove: (c) => this.classes.delete(c) };
  }
  get textContent() {
    return this.ownText;
  }
  // setting the text removes the children, as in a browser
  set textContent(v) {
    for (const c of this.children) c.parentNode = null;
    this.children = [];
    this.ownText = String(v);
  }
  // adopt moves nodes here as the DOM does: out of any parent they had.
  adopt(nodes) {
    for (const n of nodes) {
      if (n && n.parentNode) n.remove();
      if (n && typeof n === "object") n.parentNode = this;
    }
  }
  append(...items) {
    const nodes = items.map(asNode);
    this.adopt(nodes);
    this.children.push(...nodes);
  }
  prepend(...items) {
    const nodes = items.map(asNode);
    this.adopt(nodes);
    this.children.unshift(...nodes);
  }
  replaceChildren(...items) {
    const nodes = items.map(asNode);
    for (const c of this.children) {
      if (c && typeof c === "object") {
        c.blur();
        c.parentNode = null;
      }
    }
    this.children = [];
    this.ownText = ""; // the text goes with the children, as in a browser
    this.adopt(nodes);
    this.children = [...nodes];
  }
  insertBefore(node, ref) {
    this.adopt([node]);
    const i = ref ? this.children.indexOf(ref) : -1;
    if (i < 0) this.children.push(node);
    else this.children.splice(i, 0, node);
    return node;
  }
  contains(node) {
    for (let n = node; n; n = n.parentNode) if (n === this) return true;
    return false;
  }
  // blur drops the focus when the focused element is this one or under it, as taking a node
  // out of the document does in a browser.
  blur() {
    for (let n = globalThis.document && globalThis.document.activeElement; n; n = n.parentNode) {
      if (n === this) globalThis.document.activeElement = null;
    }
  }
  remove() {
    const p = this.parentNode;
    if (!p) return;
    this.blur();
    const i = p.children.indexOf(this);
    if (i >= 0) p.children.splice(i, 1);
    this.parentNode = null;
  }
  setAttribute(k, v) {
    this.attrs[k] = String(v);
  }
  removeAttribute(k) {
    delete this.attrs[k];
  }
  addEventListener(type, fn) {
    (this.listeners[type] ||= []).push(fn);
  }
  focus(options) {
    this.focusOptions = options;
    globalThis.document.activeElement = this;
  }
  fire(type, event = {}) {
    for (const fn of this.listeners[type] || []) fn(event);
  }
}

// asNode turns a string into a text node, as append() does in a browser.
function asNode(n) {
  if (typeof n !== "string") return n;
  const t = new StubElement("#text");
  t.textContent = n;
  return t;
}

// a page left on screen by a test may have a wait of 30 s before its next read, which must not
// keep the run open. A short wait does: it may be the test's own, and Node 22 ends a test that
// waits on nothing else
const setTimer = globalThis.setTimeout;
globalThis.setTimeout = (fn, ms, ...args) => {
  const timer = setTimer(fn, ms, ...args);
  if (ms >= 1000) timer.unref();
  return timer;
};

export function installDom() {
  globalThis.document = {
    activeElement: null,
    createElement: (tag) => new StubElement(tag),
  };
}

// all returns every element under root, root included.
export function all(root) {
  return [root, ...root.children.flatMap(all)];
}

export const withClass = (root, cls) => all(root).filter((e) => e.className.split(" ").includes(cls) || e.classes.has(cls));
export const byTag = (root, tag) => all(root).filter((e) => e.tagName === tag);

// textOf is the text of the whole subtree, as a person would read it.
export const textOf = (root) => all(root).map((e) => e.textContent).join(" ");
