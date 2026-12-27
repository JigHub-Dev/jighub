---
titulo: Find and replace in a project
resumen: Change a text in many files at once, seeing the diff first, and have it land as a single change or a single proposal.
grupo: Conceptos de jig en la web
orden: 19
---

In a project, **Find and replace** (from the Search page) changes a text in every file where it appears. It's for renaming a function, changing an address or removing a repeated line without cloning anything.

You look first and write afterwards:

1. Type what to search for and what to replace it with. With nothing in "Replace with", the text is removed.
2. **Preview changes** shows each file with its lines before and after, computed on a specific `@N`. It writes nothing.
3. Uncheck what you don't want, write the reason and confirm.

**A single change** lands with all the checked files, or nothing lands.

## What it searches

By default, the text as it is, line by line. It's case-sensitive unless you check "Ignore case"; "Whole words only" leaves out `NewClientPool` when you search for `NewClient`. Line endings and each file's execute permission are kept.

### Wildcards and regular expressions

- **With wildcards**, each `*` is any text on the same line, as short as possible: `log.Printf(*)` finds each call. The pattern begins and ends with text, without `**`, with up to 8 `*`.
- **Regular expression** (RE2), only where the installation has them turned on: `^` and `$` are the start and end of the line.

In both, "Replace with" can use `$1` to `$9` (what each `*` or each parenthesis matched, up to 20 times) and `$$` for a `$`; any other `$` stays as it is. A match on a line longer than 16 KiB isn't changed with a pattern, and the page names the file. In `jh`, `--comodines` or `--regex`; in the API and MCP, the `mode` parameter.

"Only in" and "Skip" narrow by path: `src/**`, `*.go` (any folder) or `docs/`.

Binaries, files over 1 MiB, those not in UTF-8 (latin1, for example), `jig.toml` and what jig doesn't let you write aren't changed. The preview (on the web, `jh`, the API and MCP) names those that aren't in UTF-8 and the others it skips, up to 100, and says how many more there are; binaries are only counted. To change a file that isn't in UTF-8, do it from a jig folder.

## Across several projects

From the same page, **Across projects** (`/orgs/{org}/reemplazar`) makes the replacement in up to 20 projects of the organization you can write to:

1. Type what to search for and check the projects.
2. **See what would change** says how many matches there are in each one and on which `@N`; "View the diff" opens the project's detail.
3. **Propose in each project** opens one proposal per checked project. Nothing goes straight to the trunk, even if you could.

Each proposal is reviewed and merged like any other. The state of all of them is in **Replacement batches** (`/orgs/{org}/reemplazos`); only the projects you can read appear, and those that didn't get a proposal, only to whoever can write in them. What fails in a project (a file that seems to hold a secret, a file that moved) doesn't stop the others and is stated with its reason. A batch adds up to at most 1,000 files.

Over the API: `GET` and `POST /api/v1/orgs/{org}/replace` and `GET /api/v1/orgs/{org}/replacements`. Over MCP: `replace_in_projects` and `replace_batches`. With `jh`: `jh reemplazar varios`, `jh reemplazar lotes` and `jh reemplazar lote`.

## Who can and what is checked

You need to be able to propose in the project. On writing the same is checked as with any other submission:

- If you can land on the trunk, it lands; if not, or if you choose "Propose for review", it becomes a [proposal](/ayuda/revision).
- A protected zone holds it until it's approved ([Review and approvals](/ayuda/revision)).
- If the project has `[scan]` rules, a file that seems to hold a secret may have to be confirmed by its path.
- If any of the files changed on the trunk after the `@N` you saw, nothing is written: look again.

## How far

A submission has a cap on files and bytes, the same as a land or a proposal. Also at most 3,000 files, 64 MiB and 30 seconds are read, and it spends from the same time quota as search. If it doesn't all fit, the page says so and doesn't let you apply a list halfway: narrow it with "Only in".

## Over the API, MCP and `jh`

- API: `GET /api/v1/projects/{org}/{project}/replace?find=…&with=…` looks and `POST` to the same route writes, with the `base_tx` the preview gave.
- MCP: `replace_text`, without `apply` to look and with `apply` and `base` to write.
- `jh`: `jh reemplazar org/proyecto viejo nuevo`, and the same command with `--aplicar --base @N`.
