# UI design rules

These rules hold for every page of the web UI, and every review of a UI change checks them. What the
pages show is in [ui.md](ui.md); the values behind the names here are the tokens at the top of
`internal/ui/web/style.css`.

## First of all

1. **Line up.** Parts that stand side by side start and end on the same line. Columns run on from one
   row of the page to the next. Two parts of the same kind have the same size, whatever they hold.
2. **No dead space.** An empty area needs a reason. If it has none, let the content fill it, put
   something useful there, or make the box smaller. Room around text is not dead space. A box that
   keeps its size so that nothing moves may have some.
3. **Fit the window.** At 1512x860 the main thing on a page and its buttons are visible without
   scrolling the page. One thing scrolls at a time.
4. **Every number and chart answers a question.** The spec or the PR text names the question. If
   nobody can name it, it goes. A chart has a title and says its most important value in words. It has
   both axes with their units, unless every part has its value written beside it.
5. **Nothing moves by itself.** Loading, live updates and a change of filter keep every part in its
   place.
6. **Check it before asking.** At 1280x720, 1440x790, 1512x860 and 2082x1326, in both styles, light
   and dark, with very little data, normal data and a lot. A change of layout is shown to the human as
   a picture before it is built.

## Look

- **Type:** 20 px for a page's title and its main number; 16 for a section, a dialog's title and a
  number; 14 for prompts, answers and row titles; 13 for everything else; 12 for a second line, a
  label and code. Weights 400, 500 and 600.
- **Space:** 4, 8, 12, 16, 24 and 32 px. A row is 56 px with two lines and 36 px with one. A control is
  32 px, a small one 28.
- **Breakpoints:** 640, 960 and 1280 px, and 1400 px, where the Sessions page has two columns.
- **Color:** green is live, active, ok and added. Red is failed, deleted and removed. Amber needs a
  look. Ink, violet in Stark, is the main button, a link and what is picked. Charts are ink and grey.
  No meaning hangs on color alone.
- Lean and Stark have one layout. Stark has its own colors, square corners and label font.

## Parts

- **Buttons:** main, normal, small, link and danger, each with hover, focus, disabled and loading.
- **Pick one:** a switch for two to four choices, a dropdown for more or for names, tabs for the parts
  of one page.
- **Lists:** a page's main list has 50 rows, Previous, Page N of M, Next and the count. A list inside a
  page shows its first 10 rows (tools: 5), then "Show all N"; one of over 200 rows links to a page of its
  own. A table beside the main list holds every row and scrolls in its box.
- **Dialogs:** only for a decision or for one item's detail, all through `modal.js`. The title is top
  left, ✕ top right, the buttons bottom right with the main one last. The body scrolls, the frame does
  not.
- **States:** nothing yet, loading and failed stand in the content's own place, in plain words and with
  one action. A new range or filter keeps the old content until the new one is here, and fades it when
  that takes over 0.4 s. A number that is not complete yet is not shown.

## Text

- **Long text:** a title is one line, cut, with all of it on hover and on its own page. A path keeps its
  file name and loses folders. A command is one line in a list and whole when opened. A table never cuts
  a model's name; "X and 1 more" names the main agent's model first. A number is never cut or wrapped
  and stands at the right in a table. Prompts, answers and output wrap, and scroll in their box when
  long.
- **Words:** session, turn, prompt, model call, tool call, step, side call, main agent, subagent, needs a
  look, no model calls, not tied to a session, the agent's own traffic, Formatted and Raw. Help explains
  them, from `terms.js`.
- **Formats:** 24-hour time: 04:39 today, 25 Dec 18:20 this year, 25 Dec 2025 before, seconds only on
  hover. Tokens 7.3k, exact on hover. Cost $0.08, "< $0.01", "≥ $0.12". Durations 0.4s, 25s, 4m 10s, and
  49m or 1h 52m where room is short. "—" means not known and is never 0.
