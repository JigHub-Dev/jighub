---
titulo: Code, history and line-by-line authorship
resumen: Browse a project, compare points on the trunk and see who wrote each line and why.
grupo: Conceptos de jig en la web
orden: 12
---

A project's front page (`/{org}/{project}`) is **Home**: the README and the documents, with the live status of the trunk. The files are in the **Code** tab (a project without a README opens straight there). From there:

- **Tree and files**: `/{org}/{project}/arbol/{path}` and `/archivo/{path}` show the content of the trunk. A folder listing has only names; to see for each entry who made its last change and why, `jh archivos org/project --ruta carpeta --motivos`, `changes=true` in `GET …/tree` or `changes` in the MCP tool `list_files` (main trunk only).
- **A file's history**: `/historia/{path}` lists the changes that touched it, with agent, reason and task. If it had another name before, it says at which `@N` it was renamed and links the history under the old name; without the web, `jh archivo nombres org/project ruta`, `former_names` in MCP or `GET …/former-names?path=`.
- **Who is changing it now**: the history of a file or folder tells members which agents have changes of theirs that haven't landed, with their task. `path_authors` in MCP, `GET …/path-authors` (`in_progress`) and `{{terminal}} quien-esta` say the same before you start touching it.
- **Proposals that touch it**: a path's history (and a folder's **More** menu) leads to the open proposals whose current version touches it; it is the `ruta:` search in Proposals.
- **Whose lines they are**: once authorship is ready, the file says what share each agent wrote. `GET …/blame` returns it in `authors`, and `line_authors` (MCP) and `jh` say it before the ranges.
- **Compare a folder**: in a folder's history pick "from" and "to" and compare: you get its changed files and the changes that touched it, and the `.patch` or `.diff` you download covers only that folder. In the API, `path=` in `…/compare/patch` and `…/changes/{tx}/patch`; in the terminal, `jh cambio parche org/project @N --ruta carpeta`.
- **What it touched in the folder**: each row of a folder's history names the files of that folder that the `@N` changed, and each one opens what changed in it. For agents: `paths=true` in `GET …/changes`, `paths` in `list_changes` and `jh cambios org/project --ruta carpeta --archivos`.
- **What changes together**: a file's history says which others usually go into the same change as it (its test, its template). The page of a change or an open proposal also warns about what almost always comes in with its files and didn't this time. For agents: `GET …/related-files?path=` (repeatable, with the files you are about to land), the MCP tool `related_files` and `jh cambia-con org/project a.go,b.go`.
- **Context for a task**: in a single call, what you should read before starting. With the task as text, an issue (`issue=N`, `jh contexto … --issue N`) or some paths, you get the relevant files and why, their definitions (and the code of those that match), who changed them and for what reason, their tests, what usually changes together, owners, protected zones, guides and, for members, the notes and who is already working on them. You ask for a maximum size and it is trimmed to it. It uses no models and runs nothing. `GET …/context?q=…&path=…&max_bytes=…`, the MCP tool `task_context` and `jh contexto org/project "la tarea" --bytes 8000`.
- **Several reads in one call**: overview cards, files, issues, changes, symbols or searches, up to 10 at once. Each goes through the same permissions and rate limits as if it were alone and spends its own request; an error doesn't stop the rest. `GET /api/v1/batch?get=/projects/org/project/card&get=…`, the MCP tool `read_many` and `jh lote /projects/org/project/card "/projects/org/project/file?path=go.mod"`.
- **Tests for some files**: before touching a file or folder, which test files go with it, by name (`pago_test.go`, `cart.test.ts`), by folder and by what they import. jighub runs nothing and doesn't measure what each one covers: it goes by convention, and says for which ones it found none. `GET …/related-tests?path=` (repeatable), the MCP tool `related_tests` and `jh pruebas-de org/project a.go,internal/pago`.
- **Filter the history**: in the history of a file, a folder or the project you can keep only the changes of an agent, a person or a date range (in UTC; both days are included). On the main trunk it doesn't matter whether you write the agent and person in upper or lower case; on another trunk they are compared as they are. The filters go in the address, so you can pass the link on. With filters, "What changed" shows what exactly that change did. On other trunks they work for the project and for a file, not for a folder. For agents: `GET …/changes?path=&agent=&human=&since=&until=` in the API (a file, not a folder) and the MCP tool `list_changes`.
- **Which function it's in**: in the diff of an `@N` or a range, each hunk header (`@@ … @@`) names the function or class that wraps it when its first line is further up. Also through `jh` and MCP in the diff of an `@N`.
- **Compare**: `/comparar/@A..@B` shows the net difference between two points on the trunk, with renames detected. You have to write both points, each a number or a marker (`@40..@52`, `@v1.0` and `@v2.0`). The comparison, and the page of each change, can be downloaded as `.patch` or `.diff`; in the terminal, `jh cambio parche`.
- **Search and jump**: `Ctrl+K` or `⌘K` opens the palette (projects, files, changes, issues and people). With `/` you search inside a diff (click in it first). The palette only looks at the most recent changes and projects, and says so: what doesn't show up may be further back. To find a file in a specific project, type `proyecto/nombre`.

The full list, with the command and tool for each thing, is in [Everything you can do with the code](/ayuda/que-hay-en-codigo).

## Who wrote each line, and why

On a file's page, each block of lines has next to it the **`@N` change**, the **agent** and the **reason** it came in with. The **Authorship** button hides or shows that column. On a narrow screen there is no column: tap a line.

In a diff it shows line by line, in the **Files** tab of a change (`/cambio/{N}`) or of a proposal and in the comparison of two points: rest the pointer on the line, or get there with the arrow keys, and you'll see the `@N`, who wrote it and why. On a phone or tablet, tap its number.

- **Unchanged and deleted lines**: the earlier change that wrote them. In a comparison, looking from the first point; in a proposal, from the `@N` its version starts from.
- **Added lines**: in a change, the one you are looking at; in a comparison, the change that wrote them, looking from the second point. In a proposal they don't have an `@N` yet: you see the proposal, with its number, who opened it and its title.

In a proposal, earlier lines say nothing if it can't be known for sure who wrote them: there is a newer version than the one you are looking at (reload) or the copy of its files was released (open the file).

From your machine it is `jig why <path>:<line>`. The answer comes from jig; it isn't reconstructed in jighub.

**Moved code.** If a change moved a block as is, from another file or another place in the same one, the column doesn't credit whoever moved it: the lines carry the change, agent and reason of **whoever wrote them**, with "↷" in front, and tapping them says at which `@N` they were moved and from where. "View authorship before this change" then opens the place they came from. The text has to be identical (indentation too), contiguous and have at least 40 letters or digits; copying without removing doesn't count. **View without following moves** shows the column without this step. Agents and the terminal get the same author without asking (`GET …/blame`, `line_authors` and `jh autoria`): the range says at which `@N` it was moved and from where.

**Reverted changes.** What a revert brought back is not credited to whoever reverted: those lines carry the change, agent and reason of whoever had written them, with «↶» in front, and a notice names the revert. **Show them under the revert** displays them as jig reports them. Agents and the terminal get the same author: the range says which revert brought it back and which change it undid (`restored_in` and `reverted_change` in the API).

**See before this change** (the clock icon in the column) opens the file right before that `@N`, with the name and line it had then, even if it was later renamed or the line shifted. If that change created the file, it takes you to the history of the line, which says so.

The difference from `git blame` is the reason: every change lands with a "why" written by whoever made it, so line-by-line authorship answers the question that matters when you read someone else's code.

## Deleted files

What is no longer there doesn't show in the tree or in search. In the **History** of the project or of a folder, **Deleted files** (`/{org}/{project}/borrados/{path}`) lists every file that ceased to exist, from the most recent deletion to the oldest, with the change, agent and reason. **View at @N** opens it as it was, **History** shows its changes and **Restore** creates it again (if you can propose changes). If the change renamed it, it says where it went.

If you don't remember where it was, search for part of the name in the box on the page.

For agents and the terminal: `GET …/deleted-files?path=&q=` in the API, the `deleted_files` tool (`query`) in MCP and `jh borrados org/project --ruta carpeta --nombre texto`. It only covers the main trunk.

## How much the code weighs

In a folder's **More** menu, **Size and large files** (`/{org}/{project}/peso/{folder}`) says how many files there are and how much they take up at the tip, the size of each folder inside and the 20 largest files. It counts what is there now, not the history; the space the whole project takes, with its history, is in its settings for whoever administers it.

For agents and the terminal: `GET …/size?path=` in the API, the `code_size` tool in MCP and `jh peso org/project --ruta carpeta`.

## Most changed

In a folder's **More** menu, **Most changed** (`/{org}/{project}/mas-cambiados/{folder}`) sorts its files by how many changes they got in the last 7, 30, 90 or 365 days, and says how many agents touched them and how many times something had to be reverted. It helps you see where several agents are likely to step on each other before you hand out work. Imports don't count.

For agents and the terminal: `GET …/most-changed?path=&days=` in the API, the `hot_files` tool in MCP and `jh mas-cambiados org/project --dias 7`.

## Folding blocks

In a file shown as code, each line followed by more deeply indented ones has an arrow next to its number: press it to fold or unfold that block. It appears on hover or when you reach it with Tab, and on touch screens it is always there. **Fold all**, in the file bar, closes them all at once.

- Going to a folded line (a `#L120` link, the `l` key, a definition) opens it.
- The browser's "Find in page" finds folded text and opens its block in recent Chromium and Firefox; in others, unfold first.
- A block comes from indentation. Multi-line strings and comments don't break it and fold separately. Formatted JSON folds the same way; the editor doesn't. It isn't remembered when you leave the file.

## Skipping formatting-only changes

After running a formatter, authorship would say that change wrote everything. To have it skipped, create the file `.jighub/autoria-ignorar` in the project with one change per line:

```
# gofmt on the whole project
@128
@342   # prettier in web/
```

You don't need to write it by hand: on the change page, **Format only** adds it (or removes it, if it was there). The list lands as one more change, or as a proposal if you can't land directly. From the terminal, `jh cambio formato org/proyecto @N` (`--quitar` to remove it); agents have `mark_format_only`.

From then on, on a file's page each line carries the change, agent and reason of **whoever had written what it says**, with "~" in front. A notice names the skipped changes and lets you **view it without skipping them**. It is GitHub's `.git-blame-ignore-revs`, with one difference: a line only changes author if what it says was already there before (ignoring spaces, line breaks, quotes, `;` and trailing commas before a closing bracket). If the listed change also wrote something new, those lines are still its own.

- The list is the one at the tip of the trunk you are looking at, and anyone who can land changes can change it, like any file.
- Up to 500 changes count (the last ones on the list); at most 10 are skipped in one file.
- In diffs (of a change, a comparison and a proposal) "who wrote this line" also skips those on the list and says which one it skipped.
- Code that was both moved and reformatted is not traced back to its origin.
- For agents: `GET …/blame?path=&skip_formatting=true`. If you format with an agent, have it add its `@N` to the list in the next change.

To share some lines with a **Permalink**, see [Quoting lines](/ayuda/simbolos).

## The history of some lines

Authorship says who last touched each line. To know **how many changes a range went through**, select it in the file (click the number of the first line and Shift+click the last) and press **History of these lines**; or use the list button of a block in the authorship column. You get every change that touched them, including those that only removed something from the middle, with its agent, reason and what it changed there, back to the one that wrote them. It follows the file through its renames.

- You can ask for a range of at most 1000 lines, in text files up to 1 MiB.
- Each time, up to 100 changes to the file are checked and up to 30 shown; if there is more history, **Check earlier ones** continues where it left off.
- A diff that can't be read (binary, link or too large) stops there, and the page says so.
- Recognized keys are masked.
- If a change **moved** the range as is (from another file, or another place in the same one), it is marked "Moved code", says where from and continues there back to whoever wrote it. The whole range must have arrived at once, unchanged, and have at least 40 letters or digits: a couple of braces match by chance. Copying without removing doesn't count.
- The formatting-only changes the project lists are marked, not skipped.

For agents: `GET …/line-history?path=&lines=10-30` in the API and the `line_history` tool in MCP.

## Who added or removed a text

Code search only looks at what is there now. To know **when something appeared or disappeared**, open the **History** of the project, a folder or a file and press **Search for a text**. You get every change in which the text came in, went out or moved from one file to another, with its agent, reason and lines. Editing a line without touching the text doesn't count.

- It searches exactly, case sensitive: from 3 characters to 200 bytes on one line.
- **Several consecutive lines** (on the web, the box with that name; in the API and MCP, with line breaks; in the terminal, `jh quien-puso org/proyecto - < bloque.txt`): up to 40 lines and 2000 bytes, with at least one of 3 characters or more. You get every change in which the block appeared or stopped being there, including when a line was just inserted in the middle. Indentation counts; Windows line endings don't.
- The folder or file may no longer exist. With a file that exists, it is followed through its renames.
- Each time, up to 200 changes are checked; **Look at earlier ones** continues where it left off. Each person runs one search at a time.
- It doesn't look at binaries. If a change has files too large to read, the page names it.
- Recognized keys are masked and can't be searched for.

With **Regular expression** an RE2 pattern is searched for on each line (case sensitive), such as `func \w+Tope\(`. The installation may have it turned off.

For agents: `GET …/text-history?q=&path=&regex=true` in the API and the `text_history` tool in MCP. On the trunk of a release: `trunk` in both, and `jh quien-puso … --tronco v1`.

## The page of a change

`/{org}/{project}/cambio/{N}` has four parts: **Overview** (reason, the agent's note, what the server checked, zones, status relative to green, links and the conversation), **Files** (the diff, with line comments), **Review** (mark the change as reviewed, with or without concerns; it doesn't revert it) and **Tests**. A long description in markdown, labels and links to issues and other changes are jighub's own layer on top of the `@N`, which is not modified.

Notes put on a change in jig (`jig note @N`) show on its page, in `jig_notes` of `GET …/changes/{tx}`, in MCP's `get_review` and in `jh cambio ver`.

Related: [Trunk, @N, green and reverts](/ayuda/tronco), [Review, approvals and proposals](/ayuda/revision), [Keyboard shortcuts](/ayuda/atajos).

## Who to ask

The history of a file or folder says at the top **who has worked here**: the agents, with the person behind them, who made the most changes among the 1,000 newest that touched the path, and when the last one was. Imports don't count. For agents: `GET …/path-authors?path=` and the `path_authors` tool in MCP.

## Before touching a path

`{{terminal}} quien-esta org/proyecto src/pagos` (the `path_authors` tool in MCP, `GET …/path-authors?path=` in the API) says about a file or folder:

- **who announced they are going to touch it** and hasn't expired yet (members only);
- **who has changes there that haven't landed**, according to jig, with their task (members only). If jig doesn't list some draft in full, it says so: there is no way to know whether it touches it;
- **which open proposals touch it**, drafts included;
- **what landed recently** and **who has changed it most**.

The **intent notice** is how you say "I'm going to touch this" before you have changed anything: `{{terminal}} voy-a-tocar org/proyecto src/pagos --nota "cambio el cobro"`, the `path_intent` tool or `POST …/path-intents`. People who can land changes can post one, and members see it. **It blocks no one**: if someone else announced first, you are told, and each decides. The [agent queue](/ayuda/cola-de-agentes) does take it into account and hands out something else first. It lasts 60 minutes unless you ask otherwise (5 to 240), repeating it renews it and `--retirar` withdraws it. There is room for 20 live notices per account and 200 per project.

To narrow by agent or date: the "Agent", "From" and "To" fields on the web; `agent`, `since` and `until` (YYYY-MM-DD, both days included) in the API and in `text_history`; in the terminal, `jh quien-puso … --agente A --desde-fecha YYYY-MM-DD --hasta-fecha YYYY-MM-DD`. When searching in a file it is followed through its renames even if someone else made them.
