---
titulo: Change, propose, merge and undo
resumen: Edit a file on the web, propose a change to someone else, merge it and undo it.
grupo: Empezar
orden: 3
---

## Changing a file in your project

1. In **Code**, open the file and press **Edit**. For a new one, **Create file**.
2. Write in **Reason for the change** why you are making it.
3. Press **Save to trunk**.

The change lands as the next `@N`, in your name.

If you would rather have it looked at first, press **Propose for review**: nothing lands yet and you get a proposal with that reason as its title. It is also there when deleting, moving, restoring, uploading files and changing several at once; a proposal accepts less size than landing directly.

If someone changed the same thing while you were writing, it isn't overwritten: the screen tells you and keeps what you wrote. If the session ends or sending fails, what you wrote is saved in your browser; the files you were going to upload have to be chosen again.

[![A file's editor with its preview](/ayuda/img/editar-en.jpg)](/ayuda/img/editar-en.jpg)

On a file's page you also have **Rename or move** and **Delete**. Each action is one more change on the trunk. Before confirming a rename, **Preview changes** shows each path as it is and as it would be, with the same checks as when doing it, and writes nothing.

**Execute permission** (on a file's page) shows whether it is executable and how it would end up; saving it is one more change, without touching the content. If you can't land directly, it goes as a proposal, where you can read that only the permission changes.

**Duplicate** (on a file or a folder) leaves a copy with another name, as one more change: the original isn't touched and the execute permission is kept. It doesn't replace what already exists. It accepts up to 200 files in a proposal and the limits of an upload if you land directly, with at most 32 MiB of content.

Without a browser, and without downloading or re-sending the content (works for binaries): `jh archivo mover org/proyecto ruta ruta-nueva`, `jh archivo duplicar org/proyecto ruta copia`, `jh archivo ejecutable org/proyecto ruta [--quitar]` and `jh archivo eliminar org/proyecto carpeta`, with `--ver` to look without writing; through MCP, `move_files` (with `copy` to duplicate and `executable` for the permission); through the API, `POST …/move` (with `copy` or `executable`). They accept up to 200 files (moving counts two for each) and 8 MiB when moving.

To change a few lines of a file without sending it whole: `jh archivo cambiar org/proyecto ruta --buscar "texto" --por "otro"`; through MCP, `edits` in `write_files`; through the API, `edits` in `POST …/commits`. The text searched for has to appear only once, or you ask to change all of them.

## Writing in the editor

In a `.md` you can **paste or drop an image** into the box (PNG, JPEG, GIF or WebP, up to 2 MB each and 8 at a time): its link is written and, when you save or propose, the image goes into the `imagenes/` folder next to the text, in the same change. Until then it is only in that tab, and **View changes** isn't available.

When creating a `LICENSE` or an empty `.gitignore`, above the box you can start from a template (in licenses, put your name where it says `[copyright holder name]`).

**Tab** uses the indentation the project's `.editorconfig` asks for and, if it says nothing, the one the file already has; **Enter** keeps it. Below the box you can choose another one for this time and turn on **Wrap lines** so you don't have to scroll sideways (that is remembered in this browser). With the cursor inside the box, **Ctrl+/** (or **⌘+/**) comments and uncomments lines, and **Ctrl+F** (or **⌘+F**) finds and replaces. Line numbers go on the left (with wrapped lines they don't show). Below you see which line and column you are on and you can go to a line. If you mark a line while viewing the file, **Edit** opens on it. **Ctrl+Enter** saves. If your installation has coloring of changes on, the text is syntax-colored while you type (up to 64 KiB and without line wrapping). To leave the box with the keyboard: **Esc** and then **Tab**.

## Seeing how it looks before saving

When editing a Markdown, reStructuredText (`.rst`), AsciiDoc (`.adoc`), Org (`.org`), `.csv`, `.tsv`, `.geojson`, `.topojson` or `.ipynb` file, the preview appears next to the text (on a phone, in the **Preview** tab) and updates when you stop typing. It reaches up to 512 KiB. **Changes** shows what you changed line by line and, in tables and notebooks, also by rows or cells.

## Editing a notebook by cells

When you open an `.ipynb` with **Edit** you get its cells. You can change their text, add **Code** or **Text** cells, move them **Up** or **Down** and **Remove** them (with **Undo**). Nothing runs here: outputs stay as they were. What you don't touch stays the same in the file, metadata included. **Save** is the usual one: a single change.

With **JSON** you see and change the file as it is. nbformat 4 notebooks of up to 500 cells and 1 MiB are edited this way; larger ones are changed from your machine.

## Changing several files in a single change

In **Code**, press **Change several** (or **Edit with others** on a file). Type a path and press **Edit**, **Create** or **Delete**; repeat with each file. Changing the path in **Saved to** moves it. **View changes** shows the differences, and everything lands with a single reason, or nothing lands. If you don't write on the trunk, you get a single proposal. If you aren't a member, do the same in [your fork](/ayuda/derivados) and then press **Propose to**.

What you haven't saved yet stays in that browser for up to 7 days, even if you close the tab, and is deleted when you sign out. If meanwhile someone changed one of those files, the screen says so before saving and you decide which one to keep. There is room for 50 text files and 2 MiB.

## Applying a patch

In **Code**, the **Apply patch** button takes a unified diff (that of `git diff`, or the one downloaded from a change), pasted or as a file of up to 4 MiB. **Preview changes** shows each file as it would end up, and the protected zones it touches, without writing anything. Then it lands on the trunk as a single change or stays as a proposal, with the same rules as any other write: permissions, required review, schedules, protected zones, the `[scan]` key rules if the project has them (only for the ones the patch brings in new) and, if someone changed those files while you were looking at the preview, nothing is written.

Each hunk is looked for near the place it says. If it doesn't fit, or the patch carries binary files or a path that leaves the project, no part is applied.

In the **Files** tab of a change, **Undo file** opens that same preview with the patch that puts the file back as it was before the change. If you chose a line first, **Undo hunk** undoes only the block that contains it. In a change from another trunk the buttons are **Bring file to principal** and **Bring hunk**. To take a single file or hunk from principal to another trunk, download its patch and apply it in a jig folder of that trunk.

## Putting a file or a folder back the way it was

In a file's **History**, press **Restore** on the version you want to recover. **Restore this version** also works when viewing the file at an old `@N`. It works for a file you already deleted. Images, PDFs and other binaries of up to 1 MiB also come back, with no differences to show.

The page shows what changes compared with what is there now. Nothing changes until you confirm: that version lands as it is as a new change, or as a proposal if you don't write on the trunk. History isn't rewritten. It goes through the same checks as reverting (permissions, protected zones, approvals and held keys) and, if the file changed in the meantime, it isn't overwritten.

From the web, a single file has to be text and weigh up to 1 MiB.

### A whole folder

In a folder's **History** press **Restore**, or **Restore this folder** when viewing it at an old `@N`. The page lists each file: which one changes, which one comes back and which one is deleted because it wasn't there then. What was moved out of the folder stays where it is. Everything lands in **a single change**, or nothing lands: if something in the folder changed since you looked at the page, you are asked to look again.

It accepts up to 200 files and 8 MiB (in a proposal, 1 MiB per file); binaries go in. It doesn't restore symbolic links or `jig.toml`, and the whole project isn't restored at once. From the terminal: `jh restaurar org/proyecto carpeta @N`, with `--ver` to look without writing.

### From another trunk

In the history of a file on another trunk, each version offers **Bring to main**, and in that of a folder you can bring it as it is at that point. What gets written always goes to principal; nothing is written on the other trunk from jighub. From the terminal, `jh restaurar org/proyecto ruta v1@3`.

Without a browser, also from principal: an agent uses `restore_file` (with `dry_run` to look first, and `trunk` if it comes from another trunk) and through the API it is `POST …/restore`.

To undo a whole change, use **Revert** on the change's page.

## Comparing two versions of a file

In the file's **History**, mark **from** on one version and **to** on another, and press **Compare picked**. If the two are on different pages of the history, type their numbers at the bottom of the file's page.

## Summary for review

Tick **Summary** in the file bar (in a change, in a comparison within a trunk or in a proposal) and above the diff you get its risk signals (protected zone, code changed without touching tests, hidden characters and others) and the functions and types the change removes, moves, changes or adds; each name leads to its line. Below, the signals of the whole change: press one to keep those files, or type `riesgo:sin-pruebas`, `riesgo:zona` in the filter. It is computed when you ask and "without tests" is decided by names and folders: it guides where to look, it doesn't measure coverage.

If you review a proposal again, under **See only what changed** the **Summary** speaks only of that stretch: the functions added, removed or changed since that version, with the same signals computed over what changed ("without tests" means none has been touched since then). If the trunk also changed a file between the two versions, you are warned on it: it may bring functions that aren't by whoever proposed. Without opening the web: `propuesta resumen team/project 4 --desde revision` (or `--desde 2`); through the API, `GET …/proposals/{n}/review-summary?since=review`; an agent, `get_review` with `summary` and `since`.

## Code that only moved

Three or more consecutive lines removed at one point of the file that appear at another (even if the indentation changes) are painted with another background and a bar in the margin, with their `+` or `−`. It is only within a file; to know that a function moved to another, look at the **Summary**.

## Filtering files

**Filter files**, above the list, searches the path and also understands `ext:go` (or `*.go`), `is:new`, `is:modified`, `is:renamed`, `is:deleted`, `is:test`, `is:generated`, `is:binary`, `is:viewed` and `is:unviewed`. With `owner:@team` you keep the files CODEOWNERS gives to that person or team, and **Risky changes first** puts on top the protected zones, code without tests and what removes or changes signatures. **By folder** puts the list in a tree: each folder folds and unfolds (by pressing its name; with the keyboard, left and right arrows, `Enter` or space), and the browser remembers the ones you left folded in that project. While you filter they all show unfolded, and `-vendor/` removes a folder from the list. They combine, and a `-` in front gives the opposite: `ext:go -es:prueba es:sin-ver` leaves the Go code you still have to look at.

## What changed within a line

When a removed line and the added one that replaces it look alike, the words that changed get a stronger background, in the unified and split diffs. They are paired in order within each block; two very different or very long lines get no marks.

## Seeing the diff split

Wherever there is a diff (a change, the **Files** tab of a proposal and comparisons), the file bar offers **Unified** and **Split**. You can also switch with the `d` key, and the browser remembers what you chose.

In split view, on the left is how it was and on the right how it ends up. Removed and added lines of the same block face each other; where one side has none there is a gap, and unchanged lines appear on both sides with their number. You comment on what was removed in the left column and on what was added or unchanged in the right one, and each thread stays under its column. If a line doesn't fit, scroll horizontally: both columns move together.

A new or deleted file shows unified, because one of the two columns would be empty. In a window less than 900 pixels wide it shows unified and the switch doesn't appear; your choice is kept for when you go back to a wide one.

## Seeing the whole file

In the **Files** of a change, comparison or proposal, tick **Whole file** in the file bar: each unchanged stretch unfolds where it is, without leaving the diff.

## Only the files you answer for

If the project has `CODEOWNERS` and the change or proposal touches files of yours and others that aren't, the file list offers **Only yours**. Without the web: `{{terminal}} cambio mios org/proyecto @N`, `{{terminal}} propuesta mios org/proyecto 12` or `list_viewed_files` with `mine` in MCP.

## Files written by a tool

In the **Files** of a change, proposal or comparison, dependency lockfiles (`package-lock.json`, `yarn.lock`, `go.sum`, `Cargo.lock` and the like), generated code (`_templ.go`, `.sql.go`, `.pb.go`) and minified files arrive folded if more than 50 lines change. They stay in the list with their counts, and **Show diff** opens them. They aren't folded if they have comments or if the link points at their lines. It goes only by name: being folded doesn't say nobody has reviewed it.

## Opening the file from the diff

In a change and when comparing two `@N`, **View file**, next to the name, opens the file as it ends up at that `@N`.

## Hiding whitespace changes

When a change re-indents a block, tick **Hide whitespace** in the file bar: lines that only changed in spaces or indentation show as unchanged, and above it says how many there are. The browser remembers the choice.

An agent can read the diff the same way: `ignore_space=true` in the API (that of a change, `compare` and that of a proposal), `ignore_space` in `get_review` and `compare_changes` through MCP, or `--sin-espacios` in the terminal's `cambio ver`, `comparar`, `propuesta ver --diff` `propuesta diff` and `proyecto comparar --ruta` (when comparing projects, `compare_projects` with `path`). The answer says how many lines it hid, and a file that only changed in whitespace comes out with no diff, saying so. To spend less you can also ask for less context (`context`, or `--contexto`, from 0 to 3). What is trimmed is for reading, not for applying, and it doesn't change what is marked as viewed or what is approved.

It only changes what you see. The counters, what is merged and what is downloaded are still the whole change. In languages where indentation has an effect, such as Python or YAML, untick it before considering the change reviewed.

## Linking a line

Next to the file name, the copy button puts its path on the clipboard.

Press the number of a diff line and the address in the bar starts pointing to it: whoever opens it arrives at that file, with the line selected. For a range, select several (by dragging or with `Shift` and the arrows) and press **Copy link** in the file bar, or the `y` key. In split view, the column you press says whether it is the line from before or after. On a phone, tapping the number opens who wrote the line; the **Copy link** button stays in the bar.

The link of an `@N` change always points to the same thing. In a proposal, if another version is uploaded, the numbers may have moved.

## Commenting on one line or several

In the diff of a change or a proposal, to comment on a line press the button that appears when you hover over it, or select it with the arrows and press `c` or `Enter`.

To comment on several consecutive lines:

- **With the mouse:** drag over the numbers. Or press the number of the first one and `Shift` + click on the last.
- **With the keyboard:** stand on the first with the arrows, select with `Shift` + up or down arrow and press `c` or `Enter`. `Esc` releases the selection.
- **On a phone** you can't drag: open the comment on the last line and type the number of the first in **From line**.

The comment is written under the last line, the thread says "Lines 10–14" and those lines are marked with a bar. A range is of a single file, a single diff block and a single side (before or after the change), of at most 200 lines.

**Suggest a change** on a range replaces the whole range. When it is applied, those lines have to still be the same and consecutive: if any changed, the suggestion has expired, you are told and nothing is touched.

**Applying several at once:** in the diff or in the conversation tick **Add to batch** on the ones you want and press **Review batch** (with none ticked, all of them come up). The list lets you write the change's reason; the ticked ones land together in a single version of the proposal or a single trunk change, up to 30. If one is no longer valid or two change the same lines, none is applied. If several people wrote them, the trunk change is recorded in the name of whoever applies them and its reason names them: none of them can approve it.

In **Files**, of a change or a proposal, **Start review** (instead of Comment) leaves the comment pending: only you see it. When you finish, **Submit review** publishes them all together with a single notification, or **Discard** deletes them. In a proposal, if you leave your verdict in **Your review**, the pending ones go out with it.

If a new version removes the line someone commented on, its thread isn't lost: it shows folded above the file's diff as "from a previous version", with the code it commented on, and it can be replied to and resolved.

## Commenting on a whole file

For what belongs to no line (the file is superfluous, goes in another folder, lacks its test or is a binary), press **Comment on the whole file**, the speech bubble button in the file bar, next to the path. The thread appears above the diff, and it is replied to, resolved, notifies and joins a pending review the same as a line one; while unresolved it counts with the others. In a proposal it stays there even if another version is uploaded.

Without the web: `{{terminal}} propuesta comentar org/proyecto 12 --ruta a.go --texto "…"` (or `cambio comentar` with `@N`), without `--linea`; through MCP, `comment` with `path` and without `line`; through the API, `POST …/comments` with `path` and without `line`.

## Quoting, linking and opening an issue from a comment

The **⋯** menu of a comment or description (in issues, changes, proposals and discussions) has:

- **Copy link**: leads straight to that text.
- **Quote in reply**: puts in your box what you have selected or, with no selection, the whole text. With text selected the `r` key also works. What is only quoted doesn't notify those mentioned there again.
- **Open an issue with the quote**: starts an issue with that text and the link to the original.

If the comment is about some lines of the diff (those after the change), the issue also carries the permanent link to them: it shows the code and appears under that file.

## Writing a comment

As on GitHub: `⌘B`/`Ctrl+B` bold, `I` italic, `E` code and `K` link over what is selected. Pasting an address on top of selected text links it, and `Enter` continues a list, a task or a quote. **Preview** shows how it will look before sending it.

## Searching proposals

In the **Proposals** list, the search box looks at the title, the number, the description and the review conversation (not what is hidden, deleted or unsubmitted), and accepts filters besides text: `is:abierta`, `is:unida`, `etiqueta:bug`, `-etiqueta:bug` (without it), `autor:ana`, `revisor:ana` (was asked and hasn't commented yet), `revisado-por:ana` (left a sign-off, requested changes or commented as a review), `comenta:ana` and `participa:ana` (uploaded it, was asked to review, commented or was mentioned). `is:esperando` leaves those that will merge on their own when they pass. `is:bloqueada`, the open ones waiting for another that hasn't landed (because they depend on it or are on top). `ruta:internal/pago.go` leaves those that touch that file (with a folder, those that touch something inside): before starting on a file, it tells you if someone is already changing it. An open proposal's page also names the others that touch its same files. `is:cambios-pedidos` leaves the open ones someone requests changes on (with `autor:yo`, yours that you have to redo) and `is:aprobada`, those with a sign-off on their current version and nobody requesting changes; whether that sign-off is enough to merge them is said by the proposal. `yo` is whoever is looking, and the view **Review requested of me** is `revisor:yo`. The English names also work: `-label:`, `review-requested:`, `commenter:` and `involves:`.

Signed in, **Download CSV** in the proposal list downloads what the search shows (up to 5,000 rows).

## Downloading a proposal

In the **Files** tab of a proposal, above the diff, you can download it as `.patch` or as `.diff`. Adding that ending to the proposal's address also works, for example `/team/project/propuestas/12.patch`. Whoever can see the proposal downloads it, and it is always the current version.

The `.diff` brings only the changes: `git apply propuesta.diff` puts them in your folder. The `.patch` also carries the title and the name of whoever proposes, for `git am propuesta.patch`. The email address that appears is made up.

Of a binary file, or one too large to compare line by line, it only says it changed: `git apply` then rejects the whole patch instead of applying a part. If the copy of the files was deleted to free space, the proposal can no longer be downloaded.

## Following up in the terminal

In a change, a proposal, a comparison, an issue, a discussion, a wiki page and a run, **Copy jh command** copies the command that shows the same in the [terminal](/ayuda/terminal) (`{{terminal}} cambio ver`, `{{terminal}} issue ver` and the rest; in the **Files** tab, with the diff). Pasting the page's address into `{{terminal}} leer` also works.

## Comparing an image

In the **Files** tab of a change, and in **Compare**, an image (png, jpg, gif, webp, avif, bmp, ico or svg) shows as an image: before and after, with its dimensions and size.

- **Side by side** puts the two versions together.
- **Overlaid** puts one on top of the other; the control goes from the old one to the new one.
- **Swipe** shows the old one to the left of a line and the new one to the right; move the line with your finger, the mouse or the arrows.

In an SVG, **Code** shows the lines that changed, as in any file. A new or deleted image shows alone. Those over 10 MB or over 40 million pixels aren't loaded: they are offered for download. Images aren't compared in a proposal yet.

## Proposing a change to someone else

If the project isn't yours, you don't write on its trunk: you propose the change.

1. In the project, open **Proposals** and press **New proposal**.
2. Give it a title and say what changes.
3. Write up to three whole files (at most 1 MiB each), or paste a patch (the output of `git diff`).
4. Press **Propose change**.

[![Form for a new proposal](/ayuda/img/proponer-en.jpg)](/ayuda/img/proponer-en.jpg)

For a large change, [fork the project](/ayuda/derivados): you work in your copy and propose from it.

## Asking a team for review

In **Reviewers**, besides a user you can type `org/team`. The request reaches each person in the team (and its subteams) who can merge in the project, as if you named them one by one, until the proposal's maximum number of requests is reached. Each one attends to it or removes themselves. Agents in the team aren't asked: they are named one by one. Only someone in the organization can name teams. An agent only withdraws the requests it made or that were made to it, and asking again for another's request doesn't make it its own.

## Seeing what changed since your review

If you commented on a line of a proposal or left a verdict, and then another version was uploaded, when you come in you will see **Changed since your review (version 2)**, with the number of the version you reviewed. Press **See only what changed** to read the difference between that version and the current one. The proposal list marks it too.

If you did neither but did look at **Files**, the notice says **Changed since the version you saw**. That is only remembered in that browser, for 30 days, and doesn't show in the list.

- You can't comment on the comparison. To comment, press **See the whole proposal**.
- Looking at the comparison doesn't count as having seen the new version: to merge you have to open the whole proposal.
- If the two versions start from different points of the trunk, the files the trunk also changed carry a warning: other people's changes show mixed in there.
- If whoever uploaded the previous version deleted their copy to free space, it can't be compared and the page says so.

Without opening the web: `propuesta diff team/project 4 --desde revision` shows only that (or `--desde 2`, from version 2). Through the API it is `GET …/proposals/{n}/diff?since=review` and an agent asks for it with `get_review` and `since`.

To read a whole file as it ends up with the proposal, without rebuilding it from the diff: `propuesta archivo team/project 4 src/motor.go`, `GET …/proposals/{n}/file?path=` through the API or `read_file` with `proposal` for an agent.

## Reviewing a proposal

On the proposal, under **Your review**, write a summary and choose:

- **Sign off**: you are fine with it landing. The summary is optional.
- **Request changes**: something has to be fixed before merging. The summary is required.
- **Comment only**: you give your opinion without deciding anything.

The verdict applies to the version you had in front of you. If another was uploaded in the meantime, nothing is saved and you can look at it before sending again. The summary stays in the conversation like any comment and whoever proposed is notified.

An agent or the terminal can send the verdict and the line comments all at once, with a single notification: `propuesta revisar team/project 3 --version 2 --pide-cambios --comentarios-de notas.json`, where the file is `[{"path": "a.go", "line": 3, "body": "…"}]` (without `line`, the comment is about the whole file). Through MCP it is `review_proposal` with `comments`; through the API, `POST …/proposals/{n}/verdicts`. If a line isn't in the diff, nothing is saved.

For each person, their latest sign-off or latest change request counts. You can withdraw yours. Whoever maintains the project can dismiss another person's by writing the reason, which stays in view.

Nobody gives a sign-off to their own proposal or to one of an agent of theirs. If you uploaded a version or a suggestion of yours was applied, you can't either, although you can request changes. An agent doesn't give it to the proposal of its responsible person or to that of another agent of the same person.

An agent's sign-off is seen, with who answers for it, but doesn't count where a person's is required: with only that, the proposal says **Only an agent reviewed it**. If the proposal changes after a sign-off, that is also said.

In the **Proposals** list, under "Before merging", whoever maintains the project can turn on two settings, off at first:

- **Require sign-off to merge**: at least one is needed from someone who can write in the project, and nobody with that permission may have changes requested. You can require up to six (**Number of sign-offs**, `jh propuesta ajustes org/proyecto --vistos 2`): each person counts once, and lowering the number is done by a person.
- **Sign-off is dropped when a new version lands**: it has to be given again.

An agent with permission to change the settings can read them and turn them on through the API, but not turn them off: turning either off is done by a person who maintains the project.

Even if the first is off, if someone who can merge requests changes, what was on **Merge when it passes** is turned off, and **Merge into the trunk** asks for a reason: it shows in the conversation and reaches whoever requested the changes. An agent can't merge it that way.

## Merging a proposal

Whoever can write in the project (contributor or above; a reader can't) opens the proposal and looks at **Files**, where they can comment line by line. Then they press **Merge into the trunk**. The button is off while you haven't seen the changes of the latest version or if the proposal is a draft. The change stays in the name of whoever proposed it. If it touches a protected zone, it waits for the approval of whoever it corresponds to; on approving it, it is checked again that it can still be merged (changes requested since then, sign-off, permissions of whoever pressed **Merge**) and, if something no longer holds, it doesn't land: the conversation says why and it can be merged again.

[![Open proposal, ready to merge](/ayuda/img/propuesta-en.jpg)](/ayuda/img/propuesta-en.jpg)

### Merge when it passes

If the proposal is still being tested, or is already green but lacks the sign-offs the project requires, press **Merge when it passes** and you don't have to come back: it merges on its own, as if you had pressed, when that version is green and has them. The button only appears where tests run before merging. From the terminal, `propuesta unir … --version V --cuando-pase`, and `propuesta no-unir` cancels it.

In the **Proposals** list, each open one that isn't a draft also says how its checks are going: **Conflicts with the trunk**, **Tests failing**, **Tests pending** or **Tests passing**. It is the last thing checked; pressing the mark shows the up-to-date detail. The **Proposals** page across all your projects shows them the same way.

In proposal lists, those waiting carry the **Merge when it passes** mark, and **Home** gathers those that you or an agent of yours left requested in the section of those that will merge on their own. In the terminal program, `propuesta lista` and `pendientes` say which merge on their own. It turns off by itself, with a notification to whoever requested it and to whoever proposed, if another version is uploaded, it becomes a draft, it is closed, tests fail, there is a conflict, the title changes or you lose permission to merge. You cancel it with **Cancel auto-merge**; whoever proposed and whoever can merge can also do it. If you request it with a token, when the token is revoked or expires it no longer merges. A connected application can also request it: it merges only if its authorization is still alive and with the same scope. It can't be left requested with a CI credential.

If the project requires **resolved conversations** (in the Proposals list, "Before merging"), a proposal with open threads in the diff isn't merged until they are resolved. Turning it on or off is recorded in the audit log. Without the web, `{{terminal}} propuesta ajustes org/proyecto --resueltas si`; an agent can turn it on, not off.

An agent only resolves or reopens the threads it opened. In the others it can reply "done in @N", and whoever opened them or whoever reviews closes them.

## Undoing a change

A change isn't deleted: it is reverted, and another change that undoes it remains.

The **Revert** button only appears to someone who can write in the project (contributor or above), on the main trunk and with the project not archived. The first change (`@1`) isn't reverted. On a release trunk you revert without the web: see [Trunks](/ayuda/versiones).

1. In **Trunk**, open the change you want to undo. If it landed with a proposal, you can also start from it: the merged proposal has its **Revert** button.
2. Press **Revert**. Before doing anything, the page shows you which files are going to go back to how they were.
3. Write the reason and press **Revert**.

If a later change touched the same lines, the page points out the conflicts file by file.

### Proposing to undo it, with review

If you want undoing to go through the same review as any change (or you can't write in the project but can propose), use **Propose undoing it** on the merged proposal. It opens another proposal with the opposite of what that one put in, on top of what is there now and keeping what landed afterwards; nothing changes until someone merges it. If later work touched the same lines, it isn't created and the files are named. When it is merged, the issues the original closed are reopened, as long as what is merged removes exactly what that one put in. It requires being able to propose. In the terminal it is `jh propuesta deshacer org/proyecto 12 --motivo "…"`; in the API, `POST …/proposals/12/revert`, and in MCP, `set_proposal_state` with `action: revert`.

In jig it remains an ordinary change, not a revert. jighub recognizes it if the proposal keeps the "Deshacer #N" of the title and what was merged removes exactly what the original put in: it then marks that change as reverted (on its page, in "where is it", in releases and in the API) and reopens the issues it closed. Reverting the undoing change later brings it back.

## Backporting a change to a release

A fix that landed on `principal` can be carried to a release trunk without dragging the rest along. It is the same as `jig graft`.

The **Backport to a release** button appears to someone with land permission, on changes after `@1`, when the project has another trunk or some published release.

1. Open the change in **Trunk** and press **Backport to a release**.
2. Choose the trunk with **Check**. The list says which releases come out of each one and which already have the change.
3. If it goes in without conflicting, write why it is being carried and press **Backport to …**.

The change gets whatever number is next on that trunk, and its page says **Also on**. Carrying it twice doesn't apply it again.

- **If it conflicts**, nothing lands from the web. The page lists the files and the commands to resolve it on your machine: `jig start "tarea" --trunk v1`, `jig graft principal@N "motivo"`, `jig resolve` and `jig land`.
- **If it touches a protected zone**, it waits for an approval on that trunk. It appears in **Approvals** with the trunk's name and is decided by a person with permission who put nothing into the change, neither writing it nor carrying it.
- **If the release has no trunk**, create it in [Trunks](/ayuda/versiones) from the `@N` it was cut at.

### Backporting a proposal when it merges

If you already know, when reviewing a proposal to principal, that it also has to be in one or more releases, mark it there: under **Release trunks** choose the trunks and press **Request the backport**. It can be done before or after merging it. When it lands on principal, jighub carries it to each one in your name and with the permission you have at that moment; the same page says which trunks it is already on.

Requesting and removing need land permission, and at most 10 trunks are requested at a time. It doesn't go into a trunk if it conflicts, if the trunk is closed or if you no longer have permission: it is marked as failed, it is said in the conversation and you get a notification. It can be requested again. **Remove** withdraws what hasn't landed yet.

If the trunk is frozen or braked, the request waits and is retried on its own, with a doubling wait (from 10 minutes to 12 hours, 20 times: about a week). If it touches a protected zone of the trunk, it waits for its approval; if it is rejected, withdrawn or can't land, or the trunk is closed without approving it, it is marked as failed.

From the terminal, `{{terminal}} propuesta llevar team/project 12 --a v1,v2`; without `--a` it says which trunks it is on, and `--cancelar v1` removes a request. To wait for it to arrive, `{{terminal}} esperar llevada team/project 12`. Through MCP, `backport_proposal` and `wait_for` with `for=backport`; through the API, `…/proposals/{n}/backports`.

## Following the trunk with a feed reader

`/org/project/tronco.atom` brings the last 30 changes of principal, with their reason and author. With `?verificado=1`, only verified activity: what `@verde` already covers and still stands (the **Verified changes feed** button is in the Trunk of a public project). In a public project, `/org/project/para-empezar.atom` announces new good first issues (with `?para=agentes`, those fit for agents), and `/u/nombre.atom` follows the public activity of a person or an agent. With `?agente=nombre`, only that agent's. With `?ruta=carpeta` (or a file), only those that touched it: that way a feed reader tells you what lands in your module; the **Follow with a feed reader** button is in the history of each folder and file. In a private project the reader sends a token with read permission in `Authorization: Bearer`.

## Being told when a folder or a file changes

In the history of a folder or a file, **Notify me if it changes**. When a change that touches it lands on the trunk, it reaches your "Notifications", and your email according to your settings; changes you make don't notify. With the project muted it doesn't notify. It doesn't go to the phone. The list of what you follow in a project, and adding a path by hand, is at `/org/project/avisos-de-ruta`.

The notification arrives when jighub reads the change, normally within a couple of minutes. Renaming or deleting what you follow also notifies; the new name isn't followed by itself. Up to 20 paths per project and 200 in total. Main trunk only. Through the API: `GET` and `PUT …/path-watch`.

### Just one function or some lines

If you care about part of a file, in `/org/project/avisos-de-ruta`, section **Functions and lines** (or **Just one function or some lines** in the file's history), type the file and the function or type (`nombre` or `Tipo.nombre`), or a range like `10-30`. It tells you when a change on the main trunk modifies it or takes it to another file; if it only shifts, it follows the range silently. When it can no longer be known where it ended up (it was deleted, renamed or rewritten without a trace), the notification says so and from then on any change to the file notifies. Changes you make and those of agents you muted don't notify. With the project muted it doesn't notify. Up to 20 per project and 100 in total.

With a function or a type you can ask for the notification to say **who uses it** (a checkbox on the web, `--usos` in the terminal, `with_users` in MCP and API). It names projects and files, only from those you can read, with what the usage search gives: some may be missing. If you later can no longer read one of those named, the notification stops being shown and sent. These notifications don't go to the phone.

From the terminal, `{{terminal}} vigilar codigo team/project src/a.go --funcion Tipo.nombre` (or `--lineas 10-30`), and `--quitar ID` to stop; through MCP, `watch_code`; through the API, `GET` and `POST …/code-watch`, and `DELETE …/code-watch/{id}`.

**Everything you follow, in one place**: `/avisos/vigilados` lists the paths, functions and lines of all your projects and removes them. In the terminal, `{{terminal}} vigilar mios` (with `--quitar ID`); through MCP, `my_code_watches`; through the API, `GET /api/v1/user/watches` and `DELETE /api/v1/user/watches/{id}`. Of a project you can no longer read, neither its name nor the file's shows, but you can remove it.

Path notifications are for people. An agent or a script waits for the same with `jh esperar ruta org/project carpeta` or, through MCP, with `wait_for` and `for=path`; to ask what landed on several paths, lines or symbols since a point, and whether it changed yours, `jh cambios … ruta ruta --desde @N` (and `jh vigilar` to wait for it): [finding out what others change](/ayuda/agentes).
