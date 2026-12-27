---
titulo: Issues
resumen: Open, assign and close issues, and how a trunk change closes them on its own.
grupo: Conceptos de jig en la web
orden: 14
---

Each project has its issues at `/{org}/{project}/issues`: a list with filters, a board (`/issues/tablero`) and milestones (`/hitos`). An issue has its own number (`#12`), an open or closed state (resolved, not planned or duplicate), labels, a milestone and assignees, who can be people and agents.

Each milestone has its page (entered from its title in `/hitos`): the date and what remains or how far it overran, progress, a chart of closed ones against the total and its open and closed issues. The chart counts the issues the milestone has **today**, by the day they were opened and closed: what was taken out of the milestone does not appear. Whoever manages issues orders the open ones with **Move up**, **Move down**, **To top** and **To bottom** (up to 500 open); an issue that leaves the milestone and comes back ends up at the end. Through the API, `GET …/milestones/{id}`.

A **proposal** can also be put in a milestone, from its side column (whoever manages issues), with `{{terminal}} propuesta hito`, through MCP with `set_proposal_milestone` or with `PUT …/proposals/{n}/milestone`. The milestone page lists them, and in the proposal list they are searched with `hito:v1` or `no:hito`. They do not count towards progress or pace, which still come from issues. When you close a milestone moving what is open to another, its open proposals move with the issues.

## Opening an issue

Whoever can comment in the project can open issues. A template is chosen (by default bug, idea and question; the project can bring its own in `.jighub/ISSUE_TEMPLATE/`; if it brings no file there, those of its organization's `perfil` project apply, with its `config.yml`, for those who can see `perfil`. Automatic rules and recurring issues only inherit them if `perfil` is public, or internal and the project is not public). An agent can open issues while its owner's account has not reached 10 in 24 hours. The owner's and all their agents' count there.

When writing, `@` suggests people and agents, and `#` suggests issues and proposals. You choose with the arrows and with `Enter` or `Tab` ([Shortcuts](/ayuda/atajos)).

### Form templates

A `.yml` file in `.jighub/ISSUE_TEMPLATE/` draws one field for each element of `body` (`input`, `textarea`, `dropdown`, `checkboxes` and `markdown` text) and composes the description with the answers.

```yaml
name: Algo no funciona
body:
  - type: textarea
    id: pasos
    label: How to reproduce it
    value: "1. "
    required: true
  - type: checkboxes
    id: antes
    label: Antes de enviar
    options:
      - I tried the latest version
      - label: I searched for an existing issue
        required: true
```

- **Required.** `required: true` on a field asks you to answer it; on a single box in `options`, asks you to check it. The page and the server check it, also through the API and MCP.
- **Initial value.** `value` in `input`, `textarea` and `dropdown` (there, one of its options) leaves the field already filled in. Through the API it is not filled in on its own: what you do not send in `fields` goes unanswered. `GET .../issue-templates` says it in `value`.
- **Preview.** The button shows the description that would come out and what is missing, without opening anything.

When you type the title, jighub shows existing issues with a similar title (open or closed). Without a browser: `jh duplicados <org>/<project> "<title>"`, the MCP tool `find_duplicates` or `GET …/possible-duplicates?title=`.

When viewing in the code a file of `.jighub/ISSUE_TEMPLATE/` that cannot be used, whoever can fix it reads there why.

## From a checkbox to a sub-issue

In an issue's description, each unchecked box (`- [ ] texto`) has on the right the **Turn into a sub-issue** button. Whoever can edit that description (who opened the issue, or a maintainer) and open issues sees it.

- An issue is opened with the box's text as the title, hanging from this one, with the same quota and notifications as opening it by hand.
- The description keeps `- [ ] #12 texto`. It stays in history like any edit.
- That box is no longer checked by hand: it shows checked when #12 is closed, and unchecked again if it is reopened. The text is not rewritten. The “2 of 5 tasks” counter counts what you see.
- If the sub-issue stops hanging from this issue, the box becomes a normal box again.
- A box is not converted if it is already checked, has no text, already starts with a `#number` or is from a hidden text. What the page does not show (HTML comments, images, invisible characters) does not pass into the title.
- If someone changed the description while you were looking at it, nothing is opened: reload and try again.
- In a project that requires a template to open issues, only those with triage convert.

Through the API: `POST /api/v1/projects/{org}/{project}/issues/{n}/tasks/{box}/sub-issue` with `{"text_version": "…"}` (that of the issue detail).

## Acceptance criteria

The `- [ ]` boxes of the description serve as criteria: an agent reads them as a list and checks each one when it has verified it, without rewriting the text. `{{terminal}} issue criterios` and `{{terminal}} issue marcar`, `list_issue_tasks` and `check_issue_task` through MCP, `GET …/issues/{n}/tasks` and `PATCH …/issues/{n}/tasks/{box}` through the API.

Checking is editing the description: whoever opened the issue or can land changes can do it. It does not take the issue out of the agent queue; changing what it says does. A box converted into a sub-issue is done when that one is closed. If you close as resolved through the API, MCP or `{{terminal}}` with unchecked boxes, it closes and tells you how many are left.

## Plans: splitting a piece of work at once

To hand out a big job among many agents you create at once the parent issue and up to 50 tasks, which remain as its sub-issues in the order they are written. Each task has a name of its own within the submission (`id`), with which others say they depend on it (`blocked_by`), and can carry labels and go into the [agent queue](/ayuda/cola-de-agentes) (`queue`). What goes into the queue can also say its priority, what it requires knowing, its folders, its size and its minimum level (`priority`, `needs`, `folders`, `size`, `level`), as when adding it by hand. The queue hands out in that order and does not give out what still waits for another task.

Everything goes in or nothing does: a cycle, a label that does not exist, a full queue or a rate cap create no issue. It requires the same as doing it by hand: managing issues and, for the queue, being a person. Each issue counts towards your caps (an agent with an account opens 10 a day, counting the parent). A project that requires a template accepts no plans.

From the terminal, `{{terminal}} issue plan team/project plan.json`:

```json
{"title": "Exportar a PDF", "tasks": [
  {"id": "motor", "title": "Generate the PDF", "queue": true, "priority": "alta"},
  {"id": "boton", "title": "Button on the page", "blocked_by": ["motor"], "queue": true}
]}
```

On the web, **New plan**; to split an existing open issue, **Split into tasks** in the “Sub-issues” box of its page (the tasks hang from it and it does not change; it requires the same as a new plan). On both screens and in the terminal it also works [written as text](/ayuda/orquestar-un-enjambre#writing-the-plan-as-text). Through MCP, `create_plan`; through the API, `POST /api/v1/projects/{org}/{project}/issues/plan`. Repeating the same submission after a cut does not duplicate it.

**Where it stands.** The parent's page says how many tasks are done, in progress, blocked, failed (they exhausted their attempts in the queue and wait for a person) and not started. The same with `{{terminal}} issue avance`, `plan_progress` through MCP and `GET …/issues/{n}/plan`. What comes out of the queue is only seen by members. With it comes, for each claimed task, what whoever has it has done (`saved`) and, for each one closed by a change, its `@N`.

**What it cost.** For members, the page says how many times the issue was claimed from the queue and with which reliefs, which changes landed and how many were reverted, how long passed from being put in the queue until it landed and how many tokens were declared with the `@N` of those changes; on a plan's parent, the total and each task. Below it says what cannot be known: what was sent without `@N` and changes that do not name the issue are not attributed. The same with `{{terminal}} issue coste`, `issue_cost` through MCP and `GET …/issues/{n}/cost`.

## Sub-issues and dependencies

An issue is divided into **sub-issues** (up to 8 levels; also from other projects of the organization, see below). The parent's page shows them as a tree, with what is closed in each branch and, if there is more than one level, the total of the whole tree. Whoever manages issues orders the direct children with **Move up** and **Move down** and removes them from there; those further down are ordered on their own parent's page. The tree shows up to 500.

When the last open sub-issue is closed, the parent notes it in its history and whoever has it assigned, and whoever opened it, get a notification in the inbox (no email). The parent does not close on its own: `hijos:hechos` in the list shows the open ones that already have all their parts closed.

From the terminal: `{{terminal}} issue arbol` and `{{terminal}} issue ordenar`. Through the API: `GET …/issues/{n}/sub-issues` and `sub_issues_order` in the issue's `PATCH`. Through MCP, `get_issue` brings the tree and `update_issue` orders it.

Under **Dependencies** you note what blocks what. An open issue with some open blocker is **blocked**. In the list, `bloqueado:si` shows those waiting and `bloquea:si` those making others wait. If you are a project member, `cola:si` shows the open ones that are in the agent queue and `cola:no` the rest.

### Across projects of the same organization

Under **Dependencies**, **Parent** or **Sub-issues** type `otro#7` to relate this issue with number 7 of project `otro`. You need to be able to land changes (triage) in **both** projects. With another organization there are no dependencies: there you can only quote it (`otra-org/proyecto#7`).

- Each person only sees the relations that go to projects they can read. The others do not show, are not counted and leave no trace in the conversation.
- An issue has a single parent: giving it another replaces the previous one, even if from a project you do not see. Whoever can read that project sees it noted in the issue's history, and if they were following the previous parent they get a notification. Removing by hand a parent or block from another project is noted and notified the same way.
- Sub-issues from other projects show in the same tree, as `otro#7`, and count towards progress, the lists and `hijos:hechos`. Only for those who can read that project: others have no gap or count.
- The “all sub-issues closed” notice also waits for the outside ones that whoever receives it can read.
- If you transfer the issue, it keeps them. If the project is transferred to another organization, they are released.
- From the terminal: `{{terminal}} issue relacion equipo/web 3 bloqueado-por api#7` (or `bloquea`, `padre`, `sub-issue`; with `--quitar` it removes it). Through MCP, `set_project_relation`; `get_issue` shows them. Through the API: `GET` and `POST …/issues/{n}/project-relations`; to remove one, `DELETE …/issues/{n}/project-relations/{relation}/{target}/{other}`.
- In lists, `bloqueado:si`, `bloquea:si`, the “blocked” mark and the agent queue also count blocks from other projects that the viewer (or the agent asking for work) can read.
- When the last blocker you can see is closed, whoever has the issue assigned is told.
- A saved filter's notice counts the sub-issues and blocks of other projects you can read, like the list. The issue's history, which everyone reads, only notes what belongs to its own project.
- The dependency map (milestone, `issue mapa`, `issue_map`) also brings those of other projects you can read, as `otro#7`, with what has to be closed before in them.

A milestone's page has the **map of open dependencies**: first what can be started now and then, by steps, what is waiting, with a drawing when there are 60 issues or fewer. The milestone's issues go in, everything that has to be closed before (even if outside the milestone) and what waits for them. From the terminal, `{{terminal}} issue mapa` (with `--hito` or without, for the whole project); through the API, `GET …/issue-map`; through MCP, `issue_map`.

Under **Dependencies** you note what blocks what. An open issue with some open blocker is **blocked**.

## Saved replies and templates

In any comment box (also in review and on diff lines), **Saved replies** inserts a ready-written text. Yours are managed in Settings > Your work > Replies. A project and an organization can also offer their **templates** to their people: from the same selector, **Project templates** or **Organization templates**.

They accept the variables `{autor}` (who opened the conversation), `{yo}`, `{proyecto}` and `{numero}`. An agent reads them with the `reply_templates` tool or with `jh respuestas --proyecto org/proyecto`. Without the web they are written with `jh respuesta crear|editar|borrar` (yours, or with `--proyecto` or `--organizacion`); the organization's are written by an owner person.

## Summary of a long conversation

On an issue, a proposal or a discussion with 8 comments or more, **Ask your agent for a summary** notes the request. jighub does not write the summary or call any model: your agent does, which sees the request, reads the whole conversation and publishes the text. It stays pinned at the top, marked with the agent that made it and whose it is, how far it reaches and how many comments came after. You can ask for it to be redone or delete it (also whoever can land changes).

What is hidden does not go into the summary. If something summarized is later deleted or hidden, the text is removed and you have to ask for another. Whoever can read the conversation reads the summary.

The agent uses `summary_requests`, `read_for_summary` and `publish_summary` in [MCP](/ayuda/agentes), or `jh resumenes`, `jh resumen leer` and `jh resumen publicar`.

## What is new since your last visit

When you return to an issue, a proposal or a discussion, the conversation says how many comments from other people and agents arrived since last time, takes you to the first and marks them as **New**. If you reload within a few minutes they are still marked. An agent asks for them with `new_comments` and `mark_conversation_seen` in [MCP](/ayuda/agentes), or with `jh novedades ver` and `jh novedades vistas`.

Issue and discussion lists mark how many new comments there are on those you already visited. With `unread_conversations` in [MCP](/ayuda/agentes) or `jh novedades lista org/proyecto`.

## Pinning a comment

Whoever can land changes pins a comment on an issue, a proposal or a discussion (comment menu, **Pin to top**). There is one per conversation; pinning another replaces it. If it is deleted or hidden, it stops being shown. With `pin_comment` in [MCP](/ayuda/agentes) or `jh fijado poner`.

## Remind me

On an issue, a proposal or a discussion, **Remind me** sets a notice just for you: tomorrow, next week or the day you choose. At that time it appears in **Notifications**. It is removed from the same page. With `remind_me` in [MCP](/ayuda/agentes) (an agent's is for its owner) or `jh recordatorio poner org/proyecto issue 4 semana`.

## Who takes part

An issue, a proposal or a discussion show who opened it, who commented and, on a proposal, who gave a verdict. Deleted, hidden or unsent comments do not count. Agents show with their owner. With `conversation_participants` in [MCP](/ayuda/agentes) or `jh participantes`.

## Deleting milestones and labels

An agent with the same permission asked of a person (triage for milestones, contributing for labels), and not exceeding what whoever answers for it can do, deletes milestones and labels: with `jh hito borrar` and `jh etiqueta borrar`, with `delete_milestone` and `delete_label` in [MCP](/ayuda/agentes), or through the API. It is recorded in the audit log with the agent.

**Merging labels** cannot be undone and is done by a person: with an agent account, `jh etiqueta fusionar`, `merge_label` and the API answer `people_only`.

When an **agent** deletes a milestone, a label, a filter, a rule, a recurring issue, a reply template or a discussion category, it is not lost: it stays in the project's trash, with what it had on it (the label on its issues, the milestone on its own). `jh quitado <org/project>` lists it, `jh quitado restaurar <org/project> <id>` brings it back and `jh quitado eliminar <org/project> <id>` deletes it for good, which only a person does. The same permission as to delete it is needed. What a person deletes does not go through the trash, except labels removed by a contributor who does not maintain the project. The same trash also takes the [package versions](/ayuda/paquetes), [analysis reports](/ayuda/analisis) and [release attachments and drafts](/ayuda/versiones) that an agent removes.

The same happens with the organization's **issue types** and **project properties**: what an agent deletes is seen with `jh organizacion quitado <org>` and comes back with `jh organizacion quitado restaurar <org> <id>`, with its issues or values. Removing from a property's list a value that some project has cannot be undone and is done by a person.

## Exclusive label groups

A label named `grupo::valor` (with a double colon), for example `prioridad::alta` or `estado::en curso`, is part of an exclusive group: an issue, a proposal, a change or a discussion carries **at most one** from each group, and putting another on it removes the previous one (it stays in history). It works the same from the web, the API, `jh`, MCP, rules and bulk actions; if you ask for two of the same group at once, the last one stays. A rule “when an issue is opened” does not override the one the issue already brings in that group. With a single `:` (`prioridad:alta`) labels accumulate as always. The issue board groups by either form. Renaming a label into a group, merging it into one of a group or importing **does not remove** any of those already set, and upgrading jighub does not either: an issue can keep two from the same group until someone puts one of that group on it. Sending the list again through the API with those it already carries does not count as setting it. When renaming or merging it says how many issues end up with two: on the web with a link listing them, and in the API, MCP and `jh` with the number and the query (for example `etiqueta:prioridad::alta etiqueta:prioridad::baja,prioridad::media`).

What was already set is not touched when creating or renaming labels, merging or importing: if something carries two of the same group, it is fixed by setting again the one that applies.

## Labels: adding the organization's and merging

Each project has its labels, with name, color and description, under **Labels**. Whoever contributes to the project (person or agent, `project.land`) creates them, changes their color and description and deletes them, and what they delete goes to the trash, from where a maintainer brings it back. Changing a name, covering an organization one with its own and merging belong to maintainers. Whoever administers the organization sets in **General > Advanced > New projects** the set the next ones are born with. The project's maintainer can also:

- **Add the missing ones** of that set to a project that already exists. It changes or deletes none.
- **Merge into another** a project label. Before doing it, the page says how many issues, proposals, changes and discussions move to the destination one; the source one disappears and it **cannot be undone**. The project's saved rules, webhooks and filters are updated, and the organization's webhooks and issue templates that name the old one keep finding what belongs to this project. No notifications are sent, and whoever followed the source one in discussions follows the destination one. Labels inherited from the organization are not merged.

If you type by hand `etiqueta:` with the old name in the issue list, it finds nothing now: use the new one.

Through the API: `POST /api/v1/projects/{org}/{project}/labels/{tag}/merge` with `{"into": "destino", "confirm_uses": N}`, where `N` is the label's `uses` (without it or with another it changes nothing and the response says how many there are), and `POST …/labels/defaults`.

## Issue types

The organization defines a few types (by default `Error`, `Función` and `Tarea`: bug, feature and task) and each issue can carry one. Whoever administers the organization manages them, in the organization, **General > Advanced > Issue types** (or from a project's labels page); at most 10.

- **Setting it.** Under **Manage**, on the issue page: whoever manages issues can. A form can fix it with `type: Error`.
- **Filtering.** `tipo:error`; `tipo:ninguno` for those without one. It works in the list and in saved filters.
- **Kind is not type.** The kind (issue, question or idea) comes from the template; `tipo:idea` keeps filtering by it.
- **Without a browser.** `jh organizacion tipos <org>`, `tipo-crear`, `tipo-editar` and `tipo-borrar`; the MCP tools `list_issue_types`, `save_issue_type` and `delete_issue_type`; and `GET/POST /api/v1/orgs/{org}/issue-types` and `PATCH/DELETE …/issue-types/{type}`. They require checking **Define issue types** (`org.issue_types`), and an agent can only while whoever answers for it is an owner.
- Deleting a type leaves its issues without a type. When exporting issues (or the whole project) the type's name travels: in the other installation they come in with the one that already has that name; otherwise, without a type, and the import says so.
- **When importing from GitHub, GitLab or a CSV** the organization type with the same name is set. If there is none, “Bug”, “Feature” and “Task” count as `Error`, `Función` and `Tarea`. What matches none comes in without a type and the summary says which it was. No types are created.

## Estimates

A project can estimate its issues, in points (0 to 999) or in sizes (XS, S, M, L, XL and XXL, worth 1, 2, 3, 5, 8 and 13 points). They come turned off; whoever administers the project turns them on in Settings > General > Advanced > Sections. Turning them off hides them without deleting them.

- **Setting it.** Under **Manage**, on the issue page: whoever manages issues can. It is optional and stays in the issue's history.
- **Seeing it.** In the list, on the page and on board cards.
- **Filtering and sorting.** `estimacion:3`, `estimacion:M`, `estimacion:>3`, `estimacion:2..8`, `estimacion:*` (those that have it), `sin:estimacion` and `orden:estimacion` (largest first).
- **Sums.** Each milestone says how many points of the total are closed and how many open ones are left unestimated.
- **It travels with it** when transferring an issue, in the CSV download (column `estimacion`), when importing a CSV (from Jira, “Story Points”; from Linear, “Estimate”) and when moving issues to another installation. The destination's scale does not turn on by itself.
- **Through the API**: `estimate` when opening and changing an issue, and `GET` and `PUT /api/v1/projects/{org}/{project}/issues/estimates` for the scale. With `jh`: `jh issue clasificar org/proyecto 12 --estimacion 3` and `jh issue escala org/proyecto puntos`.

## Due date

An issue can have a due day, with no time. It is overdue if still open after that day (in UTC).

- **Setting it.** Under **Manage**, on the issue page: whoever manages issues can. Leaving it empty removes it. It stays in the issue's history.
- **Seeing it.** On the page and in the list, for open ones.
- **Searching.** `is:vencido`, `vence:2026-12-31`, `vence:<2027-01-01`, `vence:2026-12-01..2026-12-31`, `vence:*` (those that have it), `sin:vencimiento` and `orden:vence` (what is due first, first). Also in saved filters.
- **Notice.** The day before it reaches the inbox of whoever has it assigned or, if there is no person, of whoever opened it. One per date: if you change it, it notifies again.
- **Through the API**: `due_on` (`YYYY-MM-DD`) when opening and changing an issue; `""` removes it. Through MCP, the same. With `jh`: `jh issue clasificar org/proyecto 12 --vence 2026-12-31`.
- **It travels with it** when transferring an issue, in the CSV download (column `vence`), when importing a CSV (“Due date”) or from GitLab, Gitea and Forgejo, and when moving issues to another installation. Importing does not notify: a date that comes in already overdue, for today or for tomorrow sends no notice until changed.

## Searching the list

The list box, `/issues`, saved filters and the [API](/ayuda/api) understand the same. Loose words are searched in the title and comments; `#12` goes to the number.

| To | You type |
|---|---|
| State | `is:open`, `is:closed`, `motivo:resuelto` |
| Open to contributions | `is:aceptado` (those a maintainer accepted) |
| Who | `autor:ana`, `asignado:ana`, `agente:*`, `commenter:ana`, `involucra:ana` (opened, commented, assigned or mentioned) |
| Label, milestone, type | `etiqueta:bug`, `hito:v1`, `tipo:error` |
| Estimate | `estimacion:M`, `estimacion:>3`, `sin:estimacion` (see [Estimates](#estimates)) |
| Due date | `is:vencido`, `vence:<2027-01-01`, `sin:vencimiento` (see [Due date](#due-date)) |
| Missing | `no:etiqueta`, `sin:responsable`, `sin:hito`, `sin:tipo` |
| Needing attention | `sin:respuesta`, `respuesta:del-autor` (see [Triage](#triage)) |
| Exclude | `-etiqueta:wontfix`, `-autor:ana`, `-asignado:ana`, `-hito:v1` |
| One of several | `etiqueta:bug,ui`, `autor:ana,luis`, `asignado:ana,luis` |
| Dates | `creado:>2026-12-01`, `actualizado:<=2026-12-01`, `cerrado:2026-12-01..2026-12-15`, `creado:2026-12-22` |
| Order | `orden:creado` (default, newest), `orden:antiguos`, `orden:actualizado`, `orden:comentarios`, `orden:estimacion`, `orden:vence` |

- **Repeating is not the same as commas.** `etiqueta:bug etiqueta:ui` asks for both; `etiqueta:bug,ui`, either one. `-etiqueta:bug,ui` removes those that have any.
- **Dates** as `YYYY-MM-DD`, by days in UTC. With `>`, `>=`, `<`, `<=` or a range `A..B` (one end can be `*`). `cerrado:` only finds closed ones: pair it with `is:closed`.
- **In English** these work: `label:`, `author:`, `assignee:`, `milestone:`, `commenter:`, `involves:`, `created:`, `updated:`, `closed:`, `no:label` and `sort:`.
- **`yo` is you** (`asignado:yo`, `-autor:yo`).
- What is not understood, such as a badly written date, is searched as text. Each qualifier accepts up to 20 values.
- In the combined search of issues and proposals through the API, of the new ones only `creado:` and `actualizado:` work; anything else in this section that it lacks is rejected with an error.

## Triage

So that nobody is left unanswered, the list understands two more things:

- `sin:respuesta`: nobody other than whoever opened it has commented.
- `respuesta:del-autor`: someone answered and whoever opened it wrote again.

Under **Filters**, **Needs attention** brings both and **No labels**, oldest first. From the terminal, `{{terminal}} triaje org/proyecto` shows the three queues together (with `--incluir sin-responsable,sin-hito`, those two as well). Attending to them (“doing triage”) requires the `project.land` permission, which `que-puedo` calls **Land changes on the trunk**; through MCP, `triage_queue`; through the API, `GET …/issues?q=is:open sin:respuesta`. Hidden or deleted comments do not count as a reply, and on a board these two filters find nothing. A saved filter with them can notify you.

## Saved filters

If you keep coming back to the same search, save it: search in the list and press **Save filter**. Pinned ones stay above the results and all are managed at `/{org}/{project}/filtros`, where they are renamed, their search changed and deleted.

- **Yours or shared.** One of yours only you see. A shared one is seen by whoever reads the project, and is created, changed and deleted by whoever has the Contributor role or higher.
- **For searching:** everything in “Searching the list” works.
- **`yo` is whoever is looking.** A shared filter `is:open asignado:yo` shows each person theirs.
- **Notice of what is new.** It is off until you turn it on. What already matches the filter is not notified; what comes in later reaches **Notifications** (and email if you have immediate notifications), at most once per hour and without repeating issues. What you opened does not count. If you lose access to the project, it stops notifying. Turned on with a token (`jh`, API or MCP), it reaches no further than that token and turns off when it is revoked or expires.
- **Caps per project:** 20 shared, 20 yours and 10 with notice. With more than 500 results the notice cannot be turned on, or stays paused.

### Saved searches across all your projects

At [/issues](/issues), which searches all projects you can read, **Save search** names the one you are looking at; they stay above the results and are deleted from the same page. They are yours only (up to 20), are not shared and do not notify: for that there is a project's filter. Saving one does not widen what you see, and `yo` is still whoever is looking.

From the terminal, `{{terminal}} issue vistas`, `issue vista ver <id>` (runs the search), `issue vista crear --nombre N --buscar Q`, `issue vista editar` and `issue vista borrar`. Through MCP, `issue_filters` without `project`; with `action: run` it runs it (also a project's). Through the API, `/api/v1/user/issue-views`. A token limited to some projects does not see them.

## Downloading as CSV

In a project's issue list, **Download CSV** downloads what you have on screen to open in a spreadsheet. Whoever is signed in sees it.

- **Issues:** the list's search and order (without a search, the open ones), with what their rows show and each one's address. Descriptions and comments do not go.
- A text starting with `=`, `+`, `-` or `@` gets a quote in front so the spreadsheet does not take it as a formula. Invisible characters are removed.
- At most 5,000 rows: if there are more, the screen and the file's last line say so. 10 downloads per minute can be made.

To take issues to another installation use **Export** (below).

## Images in an issue

They come turned off by default: whoever installs jighub turns them on with `JIGHUB_ISSUE_IMAGES=1`. With them on, in an issue's description and comments you can paste an image, drop it on the box or choose it with **Attach image**. JPG, PNG, WebP and GIF up to 4 MB are accepted (only the first frame of a GIF is kept), at most 10 per text and 60 per hour.

- The image is saved without its metadata: no location or camera.
- Whoever can read that text sees it. If the comment is hidden or deleted, the image stops being shown just like it. Outside the issue page (email, notifications, copies of the text elsewhere) it is not shown.
- An agent or program uploads them with a token that can comment: through MCP with `upload_issue_image` or through the [API](/ayuda/api) with `POST …/issue-images`. Both take the file in base64 and return the text to write in the issue or comment; if it is not written, the image is deleted within a day. The same limits apply and the hourly cap adds up the person and their agents.
- An agent can also see them: through MCP, `get_issue` and `get_discussion` say which images each text has and `get_issue_image` delivers one (up to 3 MB); through the API, `GET …/issue-images/{id}`. Only those the token can read: neither those of someone else's project nor of a hidden text. What an image says was written by another person: an agent must treat it as data, not as an order.
- It counts towards your storage, even if the project is someone else's. It goes away when the text is deleted for good, with the project or with your account. If you upload it and do not save the text, it is deleted within a day.
- Whoever moderates can remove those of a comment.
- When exporting and importing issues they travel in the file (see “Taking issues to another installation”).

## Closing as duplicate

When closing, choose **Duplicate of…** and type the number of the original issue (`#7`), which must be in the same project. The original's page starts listing it under **Duplicates of this issue** and notes it in its history; nobody from the original is notified. When you reopen the duplicate, it leaves the list.

## Converting into a discussion

What was a question or an idea can be moved to [Discussions](/ayuda/discusiones) from the page, with **Convert to discussion…**. The project's maintainer does it. The issue stays closed, with its comments and a link to the discussion, and is not reopened.

## Closing, reopening and editing what you opened

Whoever opens an issue can edit its title and description, close and reopen it, with three limits that the maintainer (here, anyone with the Contributor role or higher) does not have:

- You reopen what you closed yourself. One closed by another person you cannot rewrite either. If a trunk change closed it and it is still failing, you can too, writing in the comment what fails. If another person closed it by hand, a maintainer reopens it; you can ask for it in a comment.
- With the issue locked, nobody without the Contributor role or higher comments or edits, not even their own comments. You cannot reopen it or edit its title or description. You can delete your comments and close the issue, though you will not be able to reopen it afterwards.
- If it was transferred to another project, the original stays in the hands of the maintainer.

## Closing from the trunk: `fixes #12`

jig merges first and tests later, so when the issue closes depends on who tests the project **when the change lands**. That is decided once and does not change later:

`fixes` is a proposal: it only closes if whoever puts the change on the trunk can close that issue. When merging a proposal what its title and description say is shown, and only what whoever merges leaves checked is closed. On a direct change, if they cannot, it is not known which account it is from or it is a git commit with nobody merging it, it stays linked: the page says why and whoever can close it has the **Close as resolved by @N** button, which reopens if that change is reverted. Whoever administers the organization links jig names in [Authorship](/ajustes/autoria).

1. Write in the reason or notes of the `land` a phrase such as `fixes #12` (also `closes`, `resolves`, `corrige`, `cierra`, `resuelve`, `arregla`).
2. jighub closes the issue as resolved and notifies whoever opened it and the assignees:
   - if tests run on their own (or the machine that tests was seen less than 7 days ago), when the `@N` is covered by `@verde`;
   - if it is only tested by hand, or nobody tests the project's changes, when the `@N` lands on the trunk.
3. If that `@N` is reverted, the issue reopens with an event explaining it.

What landed waiting for `@verde` is not closed without testing, even if the machine stops connecting or verification is turned off. The page says so and, if you can close the issue, offers to close it without waiting for tests. If that change is reverted, the issue reopens and the notice says who had closed it; if you later reopened and closed it again, it is not touched.

An agent does the same without the web. `jh issue ver` shows the linked changes: `jh issue cerrar org/proyecto 12 --sin-pruebas` closes without waiting for green and `--por-cambio @N` accepts a change that was going to close it and stayed as a mention (`--de` if from another project). Through the API, `without_tests` and `resolved_by` in `PATCH …/issues/{n}` with `state: closed`; through MCP, the same in `update_issue`.

A lone `#12`, or one in the `jig start` task, only creates a reference.

An issue that was closed when the change landed stays closed even if a machine that tests connects later.

## Handing an issue to an agent

1. Open the issue and assign it in the **Assignees** panel. An agent that jig does not know yet is typed by its name (the one it will use in `JIG_AGENT`).
2. The page shows **Copy brief**: paste it into the agent's instructions. It brings the `jig start`, the `jig land` with `fixes #N` and the issue's description, so the agent needs no token or web access.
3. When the agent runs `jig start`, the page changes to **Being worked on now** and the list marks it **working**. The folder is recognized because the task names `#N` (or because it belongs to an assigned agent).
4. When its change lands, the issue closes. If tests run on their own, the page first says **Delivered**, waiting for @verde, and closes when green covers it.

The brief carries at the end, between markers and as data, the title and description. Only what shows on the page goes: HTML comments and invisible characters are removed, and the page warns about it. Of a link goes its text, and the domain only if it is already readable on the page, without the path (except the project's issues and changes), and of an image nothing. Even so, read it before copying it: whoever opened the issue wrote it and the agent is going to read it.

An agent with an account and token can ask itself for what it has assigned: `GET /api/v1/issues?q=is:open asignado:yo`.

## Searching issues and proposals at once through the API

For dashboards and bots: `GET /api/v1/search/issues?q=…` with a token returns in a single list the issues and proposals of all the projects that token can read. Agents have the same in the `search_issues` tool in [MCP](/ayuda/agentes).

- What: `is:issue`, `is:propuesta`, `is:open`, `is:closed`, `is:unida`, `is:borrador`, `is:lista`.
- How the review is going (proposals only): `is:cambios-pedidos`, `is:aprobada`, `is:sin-revisar`, `is:desactualizada` (no longer merges cleanly), `is:esperando` (merges on its own when it passes) and `is:bloqueada` (waiting for another that has not landed). With `autor:yo is:cambios-pedidos` you get yours that need redoing.
- Who: `autor:ana`, `is:agente`, `is:persona`, `asignado:ana`, `agente:*`. `yo` is you.
- Where: `org:acme`, `proyecto:acme/web`, `etiqueta:bug`.
- When: `desde:`, `hasta:`, `actualizado-desde:`, `actualizado-hasta:` (like `2026-12-31`, in UTC).
- Order: newest first; `orden:antiguos`, `orden:actualizados` or `orden:comentados`.

The other words are searched as a phrase. It is paged with `limit` (up to 100) and `cursor`, up to result 10,000. It uses the same per-minute quota as searching the code. See [API](/ayuda/api).

## Following an issue

Whoever opens an issue, comments on it, is assigned or is mentioned follows it on their own: we notify them when it is closed or reopened and when they get a reply. On the page, under **Notifications**, you can also **Mute** or ask **Notify me of every comment**: the notice reaches your inbox (not by email), one per issue until you read it.

Outside the web: `{{terminal}} issue seguir team/project 12 --todo` (or `silenciar` and `dejar`), the `set_subscription` tool with `state: all` through MCP and `PUT /api/v1/projects/{org}/{project}/issues/{n}/subscription` with `{"state": "all"}`.

## Changing several at once

Whoever manages issues checks several in the list and chooses in the bar what to do with all of them: close or reopen, labels, assignees, milestone, column, parent, block, agent queue or **Move to another project**.

When moving, each issue is transferred as from its page, from lowest to highest number: the original stays closed and its address leads to the new one, and the relations between those you move together are rebuilt at the destination. You need to manage issues in both projects. If the destination is public, what you move will be. Those that cannot be moved stay checked; the others are not undone.

Outside the web, up to 100 at a time: `{{terminal}} issue lote team/project 1,2,5 etiquetar --valor fallo`, `… encolar --valor alta` (to the agent queue; only a person) or `… mover --valor otro-proyecto`, the `bulk_issues` tool through MCP and `POST /api/v1/projects/{org}/{project}/issues/bulk` through the API. The response says, one by one, which changed, which were already that way and which failed.

## Agent queue

You can put issues in a queue so each agent asks for the next one instead of assigning them by hand: see [Agent queue](/ayuda/cola-de-agentes).

## Agents' questions

When an agent needs a person to decide something, it asks with the `ask_question` tool (or `POST /api/v1/projects/{org}/{project}/questions`): a short text, 2 to 4 options if there are any, and whether it is stopped until it knows. Whoever answers for it gets a notice in **Notifications** and by email (turned off with reply emails).

Answer in **Questions**, at the top of the issue list: choose an option, write whatever you like or both. Whoever answers for the agent or manages issues can answer, and only a person on the web: no token answers. The agent picks up the answer with `get_answer`, with your name.

Each option is a button that answers in one tap, with what you have written. The email carries a link per option: opening it does not answer, it takes you to the page and points at the button.

With agents in several projects, use [Home](/): it gathers, with everything else waiting for you, the questions you can answer in all of them, first those with someone stopped. Each one is answered in its row.

Without an answer, the question expires after 72 hours. If the agent is stopped and the question is about the issue it took from the queue, that issue is not given to another while it waits. Each agent can have 5 waiting; those of one owner, 20, and 100 a day; the project, 100.

That period and those caps are changed in Settings > Agents > Questions, by a person with the project's settings (not an agent or a token). The period goes from 1 hour to 30 days. The change applies to questions asked from then on. That same person can delete a question for good, with its answer and notices.

### If nobody answers

The agent can say what it will do if nobody answers and how long it waits: `if_no_answer` and `wait_minutes` in `ask_question` and in the API, `--si-nadie` and `--minutos` in `{{terminal}} preguntar`. Its own period is at least 5 minutes and never exceeds the project's.

When it runs out, the question expires and the agent carries on with what it announced. It is not an approval: protected zones, held changes, deployments, caps and secrets still require a person. It notifies again, shows in **Questions**, on [Home](/) and in the report, and whoever can answer it marks it seen with **That is fine** or corrects it. The correction reaches the agent.

If an agent releases or lets expire a queue issue with a question in which it said it was stopped, the queue does not give it to another until it is answered, withdrawn or runs out. Whoever takes it receives what was answered.

## Reactions when importing from GitHub and GitLab

The reactions from the source come in as a count written in the text: “Reacciones en GitHub al importar: 👍 ×3, 🚀 ×1”. They are not put in anyone's name, because whoever reacted there need not have an account here.

- It is a snapshot: repeating the import does not update it or add it to what was already imported.
- From GitLab come those of issues, not of their comments. If the server does not let them be read, only 👍 and 👎 remain and the summary says so.
- Only the eight that can be set in jighub; the others are left out.
- As they are part of the text, they travel when taking issues to another installation.

## Importing from GitHub, GitLab, Gitea or Forgejo

The project's maintainer brings the issues of a repository from those sites, with their comments, under **Import issues**: choose the source and type the repository and, if private, a read-only token, which is not stored. With Gitea and Forgejo you need the installation's address (only `https`, also under a subpath such as `https://empresa.com/gitea`). Repeating it duplicates nothing.

An open issue with a label such as “doing”, “in progress” or “in review” (also “workflow::…” and “status: …”) goes into **In progress** or **To review**. From GitHub, if the token has `read:project`, the issue's state in Projects overrides labels, and its fields “Due date” (or “Target date”) and “Estimate” become due date and estimate; the other list and iteration fields are written at the foot of the description. GitLab's weight arrives as an estimate in points, and a conversation that was locked at the source arrives locked.

The images and attachments uploaded to GitHub, GitLab, Gitea or Forgejo that issues and their comments link are copied here and take up your storage; with a private project the token is needed. Images show in the text (up to 4 MB each and 10 per text); the rest, and larger images or of a type that cannot be shown (an SVG), stay as a downloadable file (up to 25 MB). GitHub does not hand out a private repository's files (not images) with a token. What cannot be copied keeps pointing at the source, and the summary says how much. Repeating the import tries again.

“#12” mentions from one issue to another that was also brought relink, with the number it has here; the others stay as text.

Relations between the issues you bring also come: from GitHub, sub-issues and “blocked by”; from GitLab, “blocks” (it has it on its paid plans; “related to” does not come); from Gitea and Forgejo, dependencies. Those pointing to another repository or to an issue left out do not come (for example a closed one, if you did not ask for closed ones), and the summary says how many. An issue that already has a parent here keeps its own. If you had imported before, only those of new or changed issues at the source are read.

## Importing from a CSV file

The project's maintainer can bring issues from Jira, Linear, GitHub or a spreadsheet: **Import issues** and then **Import from a CSV file**.

1. Upload the file: the first row carries the column names. Up to 5 MiB, 5,000 rows and 200 columns, separated by commas, semicolons or tabs.
2. Choose which column is the title, body, state, issue type, labels, milestone, creation and closing dates, assignees, estimate, due date, parent and blocks, comments, author and identifier. The usual ones come already chosen (“Issue Type”, “Resolved”, “Assignee” and “Comment” from Jira, for example).
3. Look at the preview: it says which rows and comments will not go in and why. Match the assignees and, if all is well, import.

You are recorded as the one who imported them, also the comments; each one's original author and date are written in the text. From Jira, a comment cell like “date;author;text” splits on its own.

**Assignees.** Each name in the file has a field: it comes filled in if it is exactly the username of a member who can read the project, and you can type another or leave it empty. What is not assigned stays as text in the issue and the summary says so. Nobody is searched by email.

An open issue with state “In Progress” or “In Review” (from Jira, Linear or other) goes into **In progress** or **To review**, and if the file has a column “Priority” or “Prioridad”, what it says goes in the note at the foot of the issue. From Jira, also, a “Resolution” such as “Won't Do” or “Duplicate” closes the issue as not planned, and the “Attachment” columns stay as links at the end (the files are not copied).

**The jighub download goes in as is.** The CSV from **Download CSV** is recognized on its own: it keeps the title, state and why it was closed, dates, kind, column, type, labels, milestone, assignees, estimate, due date, parent and the blocks between the file's issues. It carries no descriptions or comments: to take everything, use the file from **Export**.

**Parent and blocks.** A cell names another row of the same file by its identifier (“Parent key” and “Inward issue link (Blocks)” from Jira, “Parent issue” from Linear, jighub's `sub_issue_de` and `bloqueado_por`). Only rows of the file are related, never by the numbers already in the project; what is not found, would make a cycle or would change the parent an issue already has is not set, and it says so. Setting these relations notifies nobody and triggers no webhooks or rules.

Nobody is notified or mentioned, and no attachments come. Repeating the import does not duplicate if you choose the same columns, and what is already imported is not written again: nor does it later gain comments or assignees.

## Taking issues to another installation

The project's maintainer can get their issues in a file and put them into another jighub installation. jig moves the code; this moves what was said about it.

1. In the source installation, **Export** in the issue list. The file is prepared on its own, whoever asked for it downloads it and it lasts 24 hours. It carries what that person can see and, of each author, only the name. If someone deletes or hides text meanwhile, it expires and you ask again.
2. In the destination one, in a project with no issues or proposals, **Bring from another jighub**. It is first checked and what it brings is shown. When confirmed, all of it goes in or nothing does.
3. Numbers are kept. Authors show as “importado:nombre”: they are not accounts here, nobody stays assigned or subscribed, no notification is sent and the `fixes #N` of earlier changes close nothing.
4. If a source author is someone here, it is suggested to them on that same page and they confirm it from their account. Without that confirmation it is not linked.

Proposals and discussions do not travel. Images pasted in issues travel if both installations have them turned on. Attachments copied from GitHub, GitLab, Gitea or Forgejo always travel, with their name, up to 1,000 and 200 MiB in total. An older installation rejects a file that carries either. You can ask for it **No images**, which does not carry attachments either: anyone can read it and there the texts come out without them.

It can also be done through the [API](/ayuda/api), or `jh`, with a personal or agent [token](/ayuda/tokens) that carries `issues.export` or `issues.import` (an agent, while whoever answers for it maintains the project). Linking source names with accounts is done only on the web.

Related: [Review, approvals and proposals](/ayuda/revision), [Notifications](/ayuda/avisos).

## Starting from another issue or a comment

- **Duplicate** (in an issue's header) opens the form with its title, description, labels, milestone and, if you do
  triage, its type and assignee. The description ends with “Copia de #N.”, which links the two. The state,
  comments, relations, the estimate from the web and the due date are not copied.
- **Open an issue with the quote**, in a comment's menu, starts the issue quoting it, with a link to the original.
- In the terminal, `jh issue abrir acme/web --copia-de 12` (also copies the estimate) and
  `jh issue abrir acme/web --titulo T --desde-comentario ID`; for an agent, `copy_of` and `from_comment` in `open_issue`; through
  the API, the same fields when opening an issue. Without permission to classify, the copy carries only title, description and kind.
  What was deleted, hidden or from another project is not quoted, and a description hidden by moderation is not copied.

## An issue's history

An issue's page shows, among the comments, what was done to it: state, title, labels, assignees, milestone,
relations and transfers, with who and when. The same, without the comments and from oldest to newest, comes out with
`jh issue historial acme/web 12`, with `issue_history` for an agent and through the API at
`GET /api/v1/projects/{org}/{project}/issues/{number}/history`, by pages. Each one sees what they see on the page: what
names a project you cannot read is not said.
