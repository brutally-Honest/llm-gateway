# Auto-mode classifier and title request fixtures (spec 056)

Three Claude Code sessions in auto mode, each one typed prompt that runs one Bash command.
Each `NN-name.json` is a request body in the order Claude Code sent it, and
`NN-name.answer.json` or `.answer.sse` is the upstream's answer to it (the quota probe's
answer is a 429).

- `one_classifier/`: the Mac capture of 2026-12-10 (Claude Code 2.1.341): quota probe,
  title generation, the turn's call that asks for Bash, the classifier (CLAUDE.md kind),
  the call that answers after the Bash result, a prompt suggestion.
- `two_classifiers/`: the first Mac session (2.1.340), with the second classifier kind
  (transcript) after the first.
- `two_classifiers_new_title/`: `two_classifiers/` with its title call in the newer format
  seen on 2026-12-16 (Mac 2.1.341, Linux 2.1.348): `"tools": []`, an `output_config` JSON
  schema asking for `title`, and one user text holding
  `<tools-used-before-summary>…</tools-used-before-summary>`, the conversation in
  `<session>…</session>`, then the request for a title. Its answer names a different title
  ("Fixture echo check"), so a test can tell which call titled the session. The
  `unreadable-tools-used-before-summary` text is Claude Code's own placeholder.
- Shape kept from the capture: models, `max_tokens`, tools offered or not, `thinking`,
  streamed or not, the classifier's system blocks and user-message block layout
  (the CLAUDE.md message, then `<tools-used-before-summary>`, `<transcript>`, one JSON line
  per entry, `</transcript>`, the closing instruction), and the answer's form.
- Made up: every text. The typed prompt, command, answer, CLAUDE.md, reminder and titles
  are invented; system prompts are placeholders; the closing instructions are cut to the
  sentence asking for the grade; tool definitions are cut to Bash and Read.
- Guessed (056 research D13): the second kind was seen only on the session page, so its
  system prompt, `max_tokens` (4096 here) and tools (none here) are not known.
