# The code search of `jighubd`

Finds text, regular expressions and definitions in a project, at its tip or at any `@N`. Off unless the
environment says `JIGHUBD_CODE_SEARCH=true`; while it is off, and while an index is not ready, jighub answers with its other search.

| Crate | What it does |
|---|---|
| `grams` | Folding, trigrams, shapes, and what an expression asks of the index |
| `source` | Reads changes and contents from the store `jighubd` has open |
| `index` | Immutable segments over the whole history, and the folder of a project's index |
| `symbols` | Definitions in 19 grammars, with tree-sitter |
| `engine` | One query at one `@N`: candidates, permission, check against the real text, bounds |

`../jighubd/src/buscador.rs` keeps the indexes up to date and answers `code_search`.

- **The index only discards.** Every line returned was matched in the real content with ripgrep's own libraries.
- **Only text someone reads is searched.** Not what has a NUL or is not UTF-8, is over 1 MiB, or has a line over 20,000 bytes: the same that
  jighub's other search leaves out. The index does not even read the big ones.
- **An expression without words is found by its shape.** `\b[A-Z]{3}_[0-9]{3}\b` has no trigram worth asking for. The index also keeps which kinds
  of character surround each digit, and the long runs of digits, hexadecimal, letters and vowels: see `grams/src/shapes.rs`.
- **Definitions are parsed once.** The index keeps where each one is, so a query parses only the contents it has not analysed yet.
- **Definitions are taken out in another process.** The grammars are C code given anybody's files: one that ends the process, or takes too much
  time or memory, only leaves that file without definitions. See `symbols/src/apart.rs`.
- **Permission comes before everything.** The engine gets one project, already authorized and open, and which paths the reader may
  not see. Those leave the list of candidates before anything is read, counted or cut.
- **Nothing depends on it.** It lives in `<home>/code-index/<project>/`, outside the project, is not in backups, and is made again when it is
  missing, damaged or of another history. A `land` never waits for it.

Third-party notices: [AVISOS.md](AVISOS.md).
