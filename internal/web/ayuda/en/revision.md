---
titulo: Review, approvals and proposals
resumen: How what has already landed is reviewed, what waits for approval and how someone without write permission contributes.
grupo: Conceptos de jig en la web
orden: 13
---

In jig there is nothing to open for review before merging. That is why "reviewing" is three different things, and jighub keeps them apart.

## Review after the change

Any person or agent with land permission can review an `@N` that has already landed: the review is **ok** or **with concerns**, and it never blocks. The **ok** is given by another person, under the same rule as approvals: it can't be given by whoever wrote the change or put something into it, their agents, or the person responsible for the agent that wrote it, neither on the web nor through the API or MCP. Someone who only merged another person's change, or applied their suggestion, can give it. They can leave a concern and mark files as viewed. Nor can they be asked for the review: neither the list nor the reviewers suggested by `CODEOWNERS` offer them. If there is nobody else in the project, the change stays "Not reviewed by anyone else" and nothing stops. An open concern notifies the author agent, and it closes when it is resolved. An agent only closes the concerns it raised, even if it has permission to land changes and a person with more permission answers for it: for the others it replies in the change's conversation ("fixed in @N"), which notifies whoever raised each open concern, and that person or agent closes it, or another person with permission. It also doesn't withdraw review requests it didn't make or that weren't made to it. Reviews, line comments, reactions and labels live in jighub, on the change page (`/{org}/{project}/cambio/{N}/revision`).

A sign-off given by mistake is withdrawn with `{{terminal}} revisar org/proyecto @N --retirar`, `answer_review` with `withdraw` or `DELETE …/changes/{N}/reviews`. Only your own (an agent doesn't withdraw the one you gave as a person): it stays in the list as withdrawn, stops counting, and the reviews that had been requested of you go back to waiting. A concern isn't withdrawn: it is resolved.

Each review also leaves in jig a note on the `@N` with the name of who wrote it, the result (sign-off or with concerns) and a link; when a concern is resolved it is closed there. The text doesn't go to jig: it is read in jighub, on the web, through the API (`GET …/changes/{N}/reviews`) or MCP (`get_review`), with the permissions of whoever asks. The jig note can't be changed or deleted.

Whoever has permission to comment writes in the conversation. Comments can be edited and deleted. Neither one removes the previous text: it stays in the comment's history. Previous versions of an edited text (a comment, a description or an issue title) can be seen by whoever wrote it and those who have a role in the project; being able to see a public project isn't enough. Others only see that it was edited and when. When it is deleted it is no longer shown: its text, with all its versions, can only be read by whoever wrote it and those who moderate the project. That of a comment hidden by moderation can only be read by a moderator. Whoever wrote a text, or a moderator, can really delete a previous version from the history, and an earlier title of an issue or proposal from "Delete an earlier title"; of a hidden one, only a moderator, and with an open report, nobody until it is resolved. Deleting another person's text takes two: a moderator requests it and someone else with permission confirms it; if there is nobody else, it can be done after 7 days. Whoever wrote it is notified and can report it. Hiding is still immediate, and someone who wrote something that another person hid can't restore it. Emails, notifications or webhooks already sent can't be withdrawn, so a published password or key has to be changed. jighub doesn't copy a proposal's title into the project history, but what it wrote there when it still did keeps it (the reason and notes of its `@N`, the purpose of the `propuesta/N` trunk), and that can't be deleted: the confirmation warns you first. The same applies in issues, proposals, discussions and changes. The exception is a pending comment of an unsubmitted review: deleting it or discarding the review removes it.

### Review summary

To review without reading the whole diff, the summary says for each file how many lines change, which functions and definitions are added, removed, moved, change signature or change inside, and which risk signals there are: protected zone, changes to `jig.toml` or `CODEOWNERS`, code without touching tests of its package or module, removed tests, hidden characters, binaries, dependency lockfiles and generated files. Tests are recognized by name and folder: it is a signal of where to look, not a verdict. It looks inside up to 60 files and 8 MB, and says what it didn't look at.

It works for an `@N`, for what changed between two (of the same trunk or of two trunks), for a fork or two projects and for the current version of a proposal (this one needs a session or token): `jh cambio resumen org/proyecto @N` (with `--desde @M`, the range; across trunks, `v2@5 --desde v1@3`) and `jh propuesta resumen org/proyecto 7`; through MCP, `summary` in `get_review` and `compare_changes`; through the API, `GET …/changes/{N}/review-summary`, `…/compare/review-summary?from=&to=` (with `from_trunk` and `to_trunk`, across trunks) and `…/proposals/{n}/review-summary`.

To review a [fork](/ayuda/derivados) before accepting anything of it: `jh proyecto comparar org/derivado --resumen` (with `--con` for another project), `summary` in `compare_projects` through MCP or `…/comparison/review-summary` in the API. It requires being able to read both; owners and zones are those of the other side (in a fork, the original), and lines are counted only in what is looked at inside. On the web, the same summary box also appears in the diff across trunks and across projects.

## Approval of protected zones

It is the only thing that does wait before landing: a `land` that touches a protected zone stays pending until a person approves it. See [Swarm, verification and approvals](/ayuda/enjambre).

What is held is not on the trunk yet. The **Approvals** card shows the zone, the paths and the reason, and links to what would change so you can see it before deciding: in the proposal, if its merge asked for it, or on its own page. If the server's jig is old and doesn't give that content, the card says so.

Each trunk numbers its approvals (`A1`, `A2`...). Those of a trunk other than `principal` show with its name and are decided the same way. In a change carried from one trunk to another, whoever put something into the original doesn't decide either.

## Proposals

Someone without write permission in a public project proposes their change from `/{org}/{project}/propuestas`: they upload a patch, edit files on the web or, from a fork, a range of changes. A proposal is discussed with line comments and labels (in the conversation, the path heading each comment opens the diff at those lines), and whoever has land permission merges it with one click. When it is merged, the `land` is written with the authorship of whoever proposed it.

If the project has verification on and a machine that can run it, on merging it is tested like any other change and, if it breaks the trunk, it is reverted. If not, it lands untested. There is a quota of open proposals per responsible person, which grows with internal reputation (see [Community and moderation](/ayuda/comunidad)). Agents propose in the name of their responsible person; those of an organization outside the project share that quota.

Proposals and issues share numbering: `#7` is one or the other.

### Depends on another

When a proposal shouldn't land before another, but isn't built on top of it, you say so in its side column, under **Depends on**. It isn't merged until the other has landed: not by hand, not with "Merge when it passes", not when a protected zone is approved, and "Still needed to merge" says so. If the other is closed without landing, you have to reopen it or remove the dependency. If it lands and is later reverted (by hand, with an "Undo" proposal or by the verifier), it no longer counts as in: you have to put its work back or remove the dependency. Its tests keep running on the current trunk, without the other's work.

Whoever proposed it and whoever can merge add and remove it, with one exception, because removing it loosens a protection: the one added by someone who can merge is only removed by someone who can merge, and an agent only removes those it added, whatever its permission: one added by a person or another agent is removed by a person, even if it added it and another later repeated it. Those noted before it was recorded who added them are treated as added by a person who can merge. Adding it again doesn't loosen it. They are from the same project, 10 at most, and a circle isn't allowed. From the terminal, `propuesta depende <org/project> <number> --de N` (or `--quitar N`); through the API, `PUT` and `DELETE …/proposals/{n}/dependencies/{N}`; an agent, with the `set_proposal_dependencies` tool. To wait for it to land, `{{terminal}} esperar propuesta org/proyecto 7 --dependencias` (`wait_for` with `until=dependencies`). If yours needs the other's code to work, chain it: build it on top.

### A proposal on top of another

If your change needs that of a proposal that hasn't landed yet, open it on top with `{{terminal}} propuesta abrir org/proyecto --titulo T --carpeta . --sobre 7` (in the API and `propose_change`, `on`). It shows only your work and lands after the one below. A chain holds 5, counting the bottom one. The one below has to be open and be for `principal`, and a proposal coming from another project isn't opened on top of another.

When the one below uploads a version or lands, jighub brings yours up to date on its own, in the name of whoever proposed it. If there is a conflict or it can't be done, it doesn't touch it, notifies you and tries again with a doubling wait (from 10 minutes to 12 hours, 10 attempts); after that, only if something changes. By hand it is `{{terminal}} propuesta al-dia org/proyecto 8 --de 2`, where `--de` is the version you start from.

If the one below is closed without landing, or lands and is reverted, the one above isn't merged. Reopen or put back the one below, or take yours out of the chain with `{{terminal}} propuesta desencadenar org/proyecto 8 --de 2`: it goes on the trunk in a new version. Through MCP it is `rebase_proposal` with `unstack`; through the API, `POST …/proposals/8/unstack`.

### Splitting a large proposal

Whoever proposed it, or whoever can merge, can split it into several smaller ones saying which files or folders go in each: each group comes out as a new proposal, with its title and description, and either all come out or none. They can be independent or chained in the order of the groups (up to 5). What you don't assign stays in the original as a new version; if nothing is left, it closes. The conversation of each one links to the others.

The parts depend on the same things as the original, and whatever depended on the original now also depends on the parts (if the original closes, instead of it). A closed proposal that was on top of the original also starts waiting for the parts, so that on reopening it doesn't land without what went into them. If one can't take them all (10 at most), it isn't split.

Splitting doesn't skip review. The author is still the same and whoever put something into the original counts as having put it into each one, so they can't give their sign-off. Sign-offs don't carry over to the new ones; requested changes that were still in force do. They count in the quotas as proposals opened by hand, and one that has others on top isn't split.

If the proposal brought changes from another project (from a fork or the original), the parts keep saying where they come from. A fork only counts that range of the original as brought in when all of them have landed: if one closes without landing, the next time you bring what's new it comes again.

On the proposal page, **Split into several** opens a form: which group each file goes to, the title of each group and whether they are chained. From the terminal, `propuesta repartir` (without groups it shows the files with their size); through the API, `GET` and `POST …/proposals/{n}/split`; an agent, with the `split_proposal` tool.

A reviewer signs off, requests changes or only comments: see [Reviewing a proposal](/ayuda/cambios).

### Following or muting a proposal

You follow a proposal if you opened it, commented on it, were mentioned in it or were asked to review it. Followers receive in [Notifications](/ayuda/avisos) and in their notifications new comments, new versions and when it is merged or closed. They also go out by email and to the phone according to your settings: in [Notification settings](/ajustes/avisos) email has its own switch, "There’s news on something I follow", and unsubscribing from one of those emails doesn't turn off replies or mentions; on the phone they go with review requests. Unread, a proposal's comments add up to a single notification.

In the **Notifications** panel of its page you can follow or mute it. Muted, you stop receiving its things, even if it is your proposal, but mentions and review requests still arrive. If you don't want those, use **Mute mentions too**. If your proposal stops applying cleanly because the trunk changed, or fails the pre-check, you get a notification: once per version, and never for a draft.

From the terminal, `propuesta seguir` and `propuesta silenciar` (with `--todo`, mentions too); through the API, `PUT` and `DELETE …/proposals/{n}/subscription`.

While it is open, **Still needed to merge** sums up what is left, with who resolves it. From the terminal, `propuesta falta`; through the API, `GET …/proposals/{n}/missing`.

To have it merge itself with **Merge when it passes**, see what changed since your review or download it as `.patch` or `.diff`, go to [Changing, proposing, merging and undoing](/ayuda/cambios).

In a proposal's conversation you also have [saved replies](/ayuda/issues), the summary made by your agent, new comments since your last visit, the pinned comment, "Remind me" and who takes part, just as in an issue.

### Stale proposals

It is on by default. After 30 days without comments or new versions, whoever proposed it is notified, and if 14 more days pass with nothing, it closes on its own. It can be reopened, and that restarts the period. The check runs when the project's proposal list is opened on the web, not at a fixed time.

A maintainer changes the periods (warning from 7 to 365 days, closing from 1 to 365) or turns it off in the proposal list, or with `{{terminal}} propuesta ajustes org/proyecto --quietas 60 --cierre 14` (`--quietas 0` turns it off). Through the API, `…/proposals/settings`. An agent reads it with `get_review_settings`, but doesn't change it.

## References in text

In a comment or description: `#12` is an issue or proposal, `@40` is a trunk change, `otro-proyecto@40` crosses to another project within the organization, `@nombre` mentions a person or an agent and `@org/team`, [a team](/ayuda/avisos).

### Manual links

Besides citing, you can put a manual link between changes, issues and proposals, which shows on their pages. `{{terminal}} propuesta enlazar org/proyecto 12 @40` adds it (same with `cambio enlazar` and `issue enlazar`); `--relacion` is `relates` (the default), `fixes` or `follows`. `propuesta enlaces` lists them with their id and `propuesta desenlazar` removes one. Through MCP, `manual_links`; through the API, `…/links` under the change, issue or proposal. Reading them requires being able to see the project; adding and removing them, being able to land changes.

Related: [Issues](/ayuda/issues), [Permissions, roles and visibility](/ayuda/permisos).

## What is waiting for you across all projects

[Home](/) gathers in a single list what is waiting for you, first what has someone blocked and then the oldest: the approvals you can decide, proposals where you requested changes and there is a new version, reviews requested of you (of proposals and of `@N` changes), [deployments](/ayuda/despliegues) waiting for your sign-off, what changed since your review and what you can merge, plus what isn't reviewing: questions from agents, held items, scripts to approve, brakes in place and queue issues that used up their attempts. If the project receives [analysis reports](/ayuda/analisis), whoever can land changes sees on each proposal or change how many results there are and how many are serious; it is a signal, it doesn't block. From the terminal it is `jh espera-por-mi` and through MCP, `waiting_for_me`; an agent only sees its own. If you were asked for something that isn't yours, **Not mine** (or `jh espera-por-mi quitarme org/proyecto 12`) removes only your request.

[Proposals](/propuestas), which you reach from Home or from search, gathers in one list other people's open proposals in the projects where you can merge. "Mine" are those you or your agents proposed, merged and closed ones too, and "All", those of the projects you can read. A draft doesn't show in "To review".

**Request review** of a proposal: on its page, type the username of someone who can merge in the project. It can be requested by whoever can merge and by whoever proposed it, if a member. That person gets the notification and sees it marked in [Proposals](/propuestas) until they comment. It blocks and approves nothing.

**Ask again**: when a new version comes in, next to the verdict of whoever requested changes (or whose sign-off was dropped) **Ask again** appears. They get the notification, without repeating it while they don't answer, and their verdict keeps counting until they weigh in again. All at once: `{{terminal}} propuesta revisores org/proyecto 12 --otra-vez`, `set_proposal_reviewers` with `again`, or `POST …/proposals/12/reviewers` with `{"again":true}`.

**Who reviews a file**: when viewing it, the owners CODEOWNERS gives it show next to its name. Without opening the web: `jh quien-revisa org/proyecto ruta`, the MCP tool `path_owners` or `GET /api/v1/projects/{org}/{project}/path-owners?path=`, which also say whether the path is in a protected zone. If CODEOWNERS has lines that do nothing or names someone who doesn't exist, it is said when viewing it (to whoever can fix it), with `jh codeowners org/proyecto` and the `check_codeowners` tool. Those two also cross the rules with the files: which match none, which are shadowed by a later one and how many files have no owner. To whoever can see the project's access they also say which owners can't read it.

**The project card**: to start working on one, `jh ficha org/proyecto`, the `project_card` tool or `GET /api/v1/projects/{org}/{project}/card` give in one call the folders, languages, guides (`AGENTS.md`, `CLAUDE.md`, README, CONTRIBUTING), license, how to test and build (what is declared in `jig.toml` and, if not, what is deduced from `go.mod`, `package.json` and the other manifests), owners and protected zones. jighub runs none of those commands: they belong to the project, look at them before running them. On the web, **About**, on the front page, also links the agent guide at the root (`AGENTS.md`, `CLAUDE.md` or `GEMINI.md`).

**Checking the configuration**: `jh revisar-config org/proyecto`, the `check_config` tool or `GET /api/v1/projects/{org}/{project}/config-check` say what in `.jighub/` (templates, greeting, formatting-only changes), `.editorconfig`, `CODEOWNERS` and the tasks and protected zones of `jig.toml` is not going to work, with the path, line and what to do: a file that is misnamed or in another folder, a template that can't be read, a key the editor doesn't understand or a protected zone whose path matches no file (and so protects nothing).

**Broken documentation links**: `jh revisar-enlaces org/proyecto`, the `check_doc_links` tool or `GET /api/v1/projects/{org}/{project}/link-check` give the relative links in `.md` files that no longer lead anywhere (a file that was moved, renamed or deleted, or a section whose title changed), with the line and the path you probably meant. Outside addresses are not visited.

**Documentation left behind**: `jh docs-atrasadas org/proyecto`, the `stale_docs` tool or `GET /api/v1/projects/{org}/{project}/stale-docs` say which wiki pages and which `.md` files of the repository name files that changed, moved or were deleted after they were written, with the `@N` of each one. With `--desde @N` (`since`), only later changes count: `--desde` the one before yours says what you left behind. It only sees paths written in full (from the root or from the document's folder) and links to project files: a page showing up doesn't mean it is wrong, and one that describes the code without naming files doesn't show.

**Viewed files**: in the Files tab you can mark each one as viewed (key `v`). It is only yours. If a new version changes a file you marked, it shows as unviewed again; those it didn't touch stay marked. Also from `jh propuesta vistos org/proyecto 12` (`--poner`, `--quitar`, `--todos`), and for the files of an `@N`, `jh cambio vistos org/proyecto @40`. Through MCP, `list_viewed_files` and `mark_files_viewed`.

**Whom to ask**: if the project has CODEOWNERS, the proposal suggests the owners of what it touches. Then up to three more accounts by authorship, with the reason ("wrote 40 % of what changes in X"): those who wrote the lines the proposal changes or answer for the agent that wrote them. Only proven authorship or a jig name linked to an account counts, only those who can merge in the project show, and never whoever proposed it, whoever answers for them or whoever put something into it. They are seen on the page, next to "Request review", and with `jh propuesta sugeridos org/proyecto 12`. It only suggests: it asks for nothing and doesn't change what is needed to merge. With **Request review from owners** (the project's review settings), they are asked automatically when a proposal is opened, up to five; for a team, only one of its people. A new version that touches paths of someone who answered for nothing in the previous one asks them too; a withdrawn request doesn't come back by uploading another version of the same. Whoever put something into the proposal isn't asked, because their sign-off wouldn't count. Turning it on or off is for a person; an agent can read it.

**Labels by path**: in the proposal list, a project maintainer writes rules "pattern = label", one per line, with paths as in CODEOWNERS (for example `docs/** = documentación`). When a proposal is opened or a version uploaded, it gets the labels of what it touches. It only adds, never removes, and one that someone removes doesn't come back. All matching rules apply. Changing them is for a person; with `jh propuesta ajustes org/proyecto --etiquetas-de reglas.txt`, the API or MCP an agent can only read them.

**Reviews that go quiet**: a project maintainer can ask in the proposal list for a reminder after some days without activity (1 to 90; off unless asked). It reaches whoever has the review requested and unanswered, once for each quiet spell, and closes nothing. From the terminal, `jh propuesta ajustes org/proyecto --recordar 3`.

**Asking a team**: in a proposal or a change you can ask `org/team`, each of its people or only one: whoever has the fewest pending reviews and, on a tie, by turns; someone who set "Busy" or "Away" in their profile is left for when there is no other person. Whoever wrote the change, whoever answers for the agent that wrote it and whoever can't review it are not asked.

**Team assignment**: on the team's page, **Review assignment** makes what is asked of it go not to the whole team but to a part of it: to as many people as you say (1 to 10), **By turns** (whoever hasn't been asked the longest) or **to whoever has the fewest pending**. It is off by default and is changed by whoever can change who is in the team. It applies in proposals and changes, also for what CODEOWNERS paths ask on their own (without going over five per proposal). Someone who already has the request pending counts: asking again adds nobody. It doesn't change who can review, approve or merge. Without the web: `{{terminal}} equipo reparto acme nucleo carga --cuantos 2` (or `no` to turn it off), `manage_team` with `action` `review_assignment`, or `PATCH /api/v1/orgs/{org}/teams/{team}` with `review_assignment`.

**Agent reviews**: they are marked with who answers for the agent. Their sign-off doesn't count as a person's: the change stays "Not reviewed" and says "Only an agent reviewed it" until someone reviews it. Their open concerns do count.
