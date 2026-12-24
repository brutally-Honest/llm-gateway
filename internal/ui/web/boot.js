// boot.js runs before the first paint (a plain script in <head>, not a module, which would
// wait for the page), so a page saved as light or stark never shows a moment of dark lean
// first (spec 027). It applies the same rules as loadTheme and loadStyle in theme.js, which
// webtest/theme.test.js checks case by case; app.js applies them again once it loads.
(function () {
  var root = document.documentElement;
  var read = function (name, allowed, fallback) {
    try {
      var v = window.localStorage.getItem(name);
      return allowed.indexOf(v) >= 0 ? v : fallback;
    } catch (e) {
      return fallback;
    }
  };
  root.setAttribute("data-theme", read("theme", ["dark", "light"], "dark"));
  root.setAttribute("data-style", read("style", ["lean", "stark"], "lean"));
  // The sessions list first shows with its rows (spec 064 AC11), so a reload goes from the page's
  // background straight to the rows, with no loader between. app.js shows the page once the
  // list answered; a slow answer does not hold it back longer than this.
  if (/^(#\/?(\?.*)?)?$/.test(window.location.hash)) {
    root.setAttribute("data-boot", "list");
    setTimeout(function () { root.removeAttribute("data-boot"); }, 400);
  }
})();
