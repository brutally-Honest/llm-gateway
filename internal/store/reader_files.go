package store

// Reads for the file history (spec 070, lane 1): changed files over a range, and one file's
// changes across sessions, both from effects of kind file_change through the index
// effects_file_changes. Every query keeps to rows no cleanup has marked (liveEffect).
