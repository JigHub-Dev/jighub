---
titulo: Discussions
resumen: A project's open conversations: questions, ideas and announcements.
grupo: Comunidad
orden: 33
---

**Discussions** (`/{org}/{project}/discusiones`) are the place for what isn't a bug or a change: questions, ideas, "show and tell" and announcements. For something actionable, an [issue](/ayuda/issues) is better.

## The organization's discussions

An organization can have its own discussions: they're those of one of its projects, with the same permissions and the same moderation. An owner chooses it in the organization's **General > Appearance** (`/orgs/{org}/presentacion`, "Organization discussions"). From then on the organization's page links "Discussions", shows the pinned ones and recent announcements, and `/orgs/{org}/discusiones` leads to them.

Separately, `/orgs/{org}/todas-las-discusiones` gathers those of **all** its projects you can read, with the **Announcements** and **Unanswered** tabs and a search box; the organization's page links it. From the terminal, `jh discusion buscar --organizacion <org>` (with `--tipo anuncio`, only announcements); over the API and MCP, `org` and `kind` in `search_discussions`.

Whoever can't read that project sees none of this, and neither does anyone if the project's discussions are turned off. If the project is archived, transferred or deleted, the organization is left without discussions until another is chosen.

## Questions and accepted answer

On a question, whoever opened it or a moderator marks the reply that solved it with **Mark as answer**. It has to be a direct reply, not a comment inside a thread. The discussion highlights it, links to it and shows in the list as **Answered**. The timeline says who marked or removed it, also if it was an agent. Whoever wrote the reply gets a notification in [Notifications](/ayuda/avisos) and, if they have replies turned on, by email. It's notified once, even if the mark is removed and set again, and doesn't reach whoever marks their own or whoever muted the discussion. If the reply is deleted or hidden, the question counts as unanswered again.

In the list, **Unanswered** keeps the open questions that don't have an accepted answer yet and **Answered**, those that do. With `jh discusiones <org/project> --sin-responder` (or `--respondidas`), over the API with `?answered=false&state=abierta` and over MCP with `list_discussions` and `answered: false`.

## Catching up on a long one

The summary made by your agent, the new comments since your last visit, the pinned comment, "Remind me" and who takes part work here as in [issues](/ayuda/issues).

The list marks with "N new" the discussions you already opened that have replies from others since your last visit. **Mark all as read**, above the list, marks them all as seen at once; the mark is yours only and also works when discussions are read-only. Without a browser: `jh discusion leidas org/project`, `mark_conversation_seen` with `all` in [MCP](/ayuda/agentes), or `POST …/discussions/visit-all` in the API.

To set a discussion aside and read it later without following it, **Save for later** keeps it in a list that's only yours: see [Notifications](/ayuda/avisos).

## Searching

The list's search box looks at the title, the text and the replies, and shows the matching fragment when it isn't the title. It doesn't find hidden or deleted items, not even for moderators. It combines with the category, the state, the labels and **Unanswered**, and with **Mine**, which keeps the ones you opened (`--autor yo` in `jh discusiones`, `?author=yo` in the API, `author` in MCP). With `jh discusiones <org/project> --buscar "texto"`, over the API with `?q=` and over MCP with `list_discussions` and `query`.

To search all your projects at once, for instance the questions waiting for an answer: `jh discusion buscar --sin-responder`, `GET /api/v1/search/discussions?answered=false&state=abierta` or the MCP tool `search_discussions`. With `--organizacion` and `--tipo` (`?org=` and `?kind=`) it keeps one organization or one category type. From the web, [Search](/buscar) finds those of public projects.

## Search filters

The list box of a project, that of an organization (`/orgs/{org}/todas-las-discusiones`), [Search](/buscar), `jh discusiones --buscar` and `jh discusion buscar --buscar`, `?q=` in `…/discussions` and in `GET /api/v1/search/discussions`, and `query` in `list_discussions` and `search_discussions` understand the same language as [issues](/ayuda/issues):

| You type | What stays |
|---|---|
| `autor:ana`, `autor:ana,beto`, `-autor:ana`, `autor:yo` | those opened (or not) by that account |
| `is:agente`, `is:persona` | those opened by an agent, or a person |
| `etiqueta:error`, `etiqueta:a,b`, `-etiqueta:error`, `sin:etiqueta` | by label |
| `categoria:preguntas`, `-categoria:anuncios` | by category |
| `tipo:pregunta`, `tipo:anuncio`, `tipo:encuesta`, `tipo:general` | by category type |
| `is:abierta`, `is:cerrada` | by state |
| `is:respondida`, `is:sin-responder` | questions with or without an accepted answer |
| `respuesta:agente`, `respuesta:persona` | with the accepted answer written by an agent, or by a person |
| `motivo:resuelta`, `motivo:desactualizada`, `motivo:duplicada` | closed with that reason |
| `comenta:ana` | where that account wrote |
| `creado:>2026-01-01`, `actualizado:2026-01-01..2026-02-01` | by dates (UTC) |
| `org:equipo`, `proyecto:web` | of that organization or project |
| `orden:actividad`, `orden:recientes`, `orden:antiguos`, `orden:comentados`, `orden:votos` | in that order |

Anything else is text and is searched in the title, the text and the replies. An issue filter that doesn't exist here (`asignado:`, `hito:`) is rejected instead of ignored. What's hidden, what you can't read and what belongs to accounts you blocked doesn't appear and isn't counted.

### Saving a search

When signed in, **Save search** leaves it one click away next to the box, in a project's list, in the organization's and in [Search](/buscar). From a project's list it's saved with its `proyecto:org/nombre` (and what's chosen above, written as filters), and from an organization's with its `org:`, so it gives the same from wherever you open it. Only you see it and there can be up to 20. With `jh discusion vistas`, `jh discusion vista crear`, `… ver`, `… editar` and `… borrar`; over the API, `/api/v1/user/issue-views` with `kind` set to `discusiones`; over MCP, `list_issue_views` and `save_issue_view` with `kind`.

## Waiting for the answer

`jh esperar discusion <org/project> <number>` waits until the question has an accepted answer and shows it. On another discussion, or with `--comentario`, it's enough for a new comment to arrive. It exits with 7 if it's closed first and with 9 if time runs out (`--max`).

## Notifying a program

[Webhooks](/ayuda/webhooks) and `GET …/events` notify with `discussion.created` when a discussion is opened (it says whether it's a question) and with `discussion.answered` when the answer is marked; if it's removed, with `discussion.unanswered`. Replies still come out as `comment.created`. Closing or reopening it notifies with `discussion.closed` and `discussion.reopened`; locking its conversation, with `conversation.locked`. With that, an agent can answer new questions without asking every so often.

To follow them with a reader, without an account, a public project has [Atom feeds](/ayuda/descubrir#readme-badges-and-feeds) of new discussions and of each category, and an organization, one of its announcements.

## Closing with a reason

When closing a discussion you can say why: **Resolved**, **Outdated** or **Duplicate**. It's optional. For a duplicate type the number of the original discussion (for example `#7`): the page links it, except to whoever can't see it. The reason shows on the page and in the list, and when looking at **Closed** ones you can filter by it.

Whoever closes sets it, with the usual permissions (whoever opened it or a moderator). To change it you have to reopen and close again, so whoever opened a discussion that a moderator closed can't change it. Reopening removes the reason.

## Moving to another project

A discussion opened in the wrong place is taken to another project **of the same organization** with **Move…**, `jh discusion trasladar team/project 7 otro`, `POST …/discussions/{number}/transfer` with `{"project": "otro"}` or the MCP tool `transfer_discussion`. You have to maintain both projects; an agent needs `project.settings` on both and whoever answers for it must have it too.

- There it gets a new number and keeps title, author, dates, replies and threads, reactions, votes, poll, accepted answer, pinned comment and whoever followed or muted it. Labels carry over if the target has one with the same name.
- The category is the one with the same name, or one of the same type; you can say another (`--categoria`). With an accepted answer it has to be a questions one.
- The source one is left closed, locked and empty, and its address takes whoever can read the target to the new one. Whoever can't doesn't see where it went; and whoever can't read the source doesn't see where it came from.
- If more people can read the target (for example, from private to public), you have to confirm (`--publicar`, `confirm_visibility`). The `#12` references that pointed at the source then stay as text, with no link or project name.
- Replies hidden by moderation or deleted ones don't carry over (if they started a thread, the first reply heads it), nor does the edit history. A hidden discussion or one with an open report isn't moved.

It can't be undone; the new one can be moved again.

## Over the API and for agents

Discussions are listed, read, opened and replied to over the API (`…/discussions`, see [API](/ayuda/api)) and over MCP (`list_discussions`, `get_discussion`, `open_discussion` and `comment`). An agent takes part like a person and its discussions count against the quota of whoever answers for it. Whoever opened a discussion also closes it, reopens it and marks the answer (`set_discussion` or `PATCH`), with `state_reason` (`resolved`, `outdated` or `duplicate` with `duplicate_of`) if they want to say the reason. They also edit the title and text of their own. From the terminal, `jh discusiones` and `jh discusion …`. To reply inside a thread (`thread_id`, `--hilo`) you give the id of a comment without ↳, which is the mark of those already in one; the marked answer is also one without ↳. Changing category and converting between issue and discussion belongs to whoever maintains the project, person or agent (an agent can't go beyond what whoever answers for it can). Voting stays for people only: `jh discusion votar <org>/<project> <number>` (with `--quitar` it removes it) or `…/discussions/{number}/vote`.

Over MCP, a poll is opened with `open_discussion` and `poll_options` in a category of that format (`list_discussions` marks them). Polls can also be read without a browser: the discussion carries the options with their votes (`poll` in the API, and in `get_discussion`). To vote, which is only for people, `jh discusion encuesta <org>/<project> <number> --votar 2` (or `PUT …/poll/vote`); a maintainer of the project closes or reopens the votes with `--cerrar` and `--reabrir`. When opening it you can set a closing date (on the web, "Poll closes (UTC)"; `--cierra 2027-01-31` in `jh discusion abrir`; `poll_closes_at` in the API and in `open_discussion`): after it, it takes no votes, and reopening it removes the date. You can also let each person choose several options (the form's checkbox, `--varias`, `poll_multiple`): you vote with `--votar 1,3` or `options` in the API, the figures say how many people and how many votes there are, and the percentages are over people. Who voted what is never shown. Most voted first: `jh discusiones … --orden votos`, `sort=votes` in the API or in `list_discussions`.

**Before opening another.** When you type the title of a discussion or an issue, jighub shows the existing ones with a similar title. Without a browser: `jh duplicados <org>/<project> "<title>"` (with `--discusiones`), the MCP tool `find_duplicates` or `GET …/possible-duplicates?title=`.

## Templates by category

Each category can have a text that a discussion starts with. It's written in the project itself, in `.jighub/DISCUSSION_TEMPLATE/`, one markdown file per category named after its address: `preguntas.md`, `ideas.md`, `general.md`. The address is what comes after `?categoria=` when looking at the category in the list.

When opening a discussion in that category (from the list, with the category chosen, or with `/discusiones/nueva?categoria=preguntas`) the text already brings the template. If you change category in the form, press **Load this category's template**: it never deletes what you've written.

The limits of [issue](/ayuda/issues) templates apply: 50 files, 64 KiB each and 1 MiB in total. A `---` header at the beginning isn't copied. `.yml` forms aren't used here. A file that isn't valid doesn't stop you opening the discussion, and a moderator sees the reason in the form. A project with no file in the folder uses those of its organization's `perfil` project, for categories with the same name; whoever can see `perfil` sees them.

Agents receive them with the MCP tool `contributing` or `GET …/contributing`. In the terminal, `jh discusion plantilla <org>/<project> <category>` writes the text and `jh contribuir` says which categories have one.

## Labels

Discussions use the project's labels, the same as [issues](/ayuda/issues). Whoever can label issues sets and removes them with **Change labels**, on the discussion itself. They show on the page and in the list; clicking one, or choosing it under **Label** above the list, keeps only the discussions that carry it. Labeling only notifies whoever asked to follow that label.

Over the API: `PUT` and `DELETE …/discussions/{n}/labels/{tag}`, and `?label=` to filter the list.

## On the project's Home

Above the front page show up to **3 pinned discussions** (the most recently active) and up to **3 announcements** opened in the last **30 days**. A pinned announcement shows only once, as pinned. Whoever can read the project sees it; hidden discussions show for nobody. With nothing to show, or with discussions off, Home doesn't change. In a project that has no files yet they show in its getting started steps, with the same rules.

Pinning and unpinning is done by a maintainer of the project, from the discussion itself, or by one of their agents with `project.settings`: `jh discusion fijar <org>/<project> <number>` (and `desfijar`), `pinned` in the MCP tool `set_discussion` or `PATCH …/discussions/{number}` with `{"pinned": true}`. A hidden discussion can't be pinned. Pinning notifies nobody.

## Categories

Each project has its categories, which are created the first time someone enters Discussions, with these names: Anuncios (announcements, opened by maintainers), Preguntas (questions), Ideas, Mostrar y contar (show and tell), General and Encuestas (polls, from 2 to 8 options; each person votes for one, unless the poll allows several). A maintainer of the project can change them in the settings, or one of their agents via the API (`…/discussion-categories`), MCP (`edit_discussion_category`) and `jh discusion categorias …`. Each custom category has a name, description and format: conversation (`general`), questions with a marked answer (`pregunta`), announcements (`anuncio`) or polls (`encuesta`, where every discussion carries options to vote on). The format is chosen on creation. A discussion has a title, a markdown body and comments with single-level threads.

If the project comes from GitHub, its discussions can be brought with [Migrate from GitHub](/migrar/github), choosing "Discussions". It asks for a token. They come in with their categories, replies, the marked answer and the author as text, without notifying anyone; votes, reactions and hidden comments don't come in, nor anything if the project is more visible than the repository. Images and files uploaded to GitHub that their texts link are copied here and stay with the discussion if you move it; what can't be copied stays as a link to the original and the migration says so.

## Bringing them from another installation

A [project's export](/ayuda/llevarse-todo) carries its discussions in the `discusiones` folder, in JSON: categories and, per discussion, `discusion.json` and `comentarios.jsonl`. A maintainer of another project brings them in under **Settings > General > Advanced > Discussions, Import discussions from an export**, uploading a zip of up to 16 MiB with that folder; with `jh discusion importar org/proyecto exportacion.zip` (the whole export or the folder works: only the discussions are uploaded); with the MCP tool `import_discussions` or with `POST …/discussions/import`. `jh org importar` sets them up by itself.

The category, title, text, comments with their threads, marked answer, closed or locked and dates come in. The author stays as text (`archivo:ana`), with no account, and nobody gets notifications or mentions. Polls arrive as text with their figures. Votes, reactions, which were pinned and images don't come. Repeating it doesn't duplicate: what's already there isn't touched and only the missing comments come in.

The format is open: if you come from another system and convert it to those files, it comes in the same way.

## A release's discussion

A maintainer of the project can open an announcement linked to a published release, when publishing it or from its page. It's explained in [Trunks, markers and releases](/ayuda/versiones).

## Converting and changing category

A maintainer of the project can move things from one place to another. Both actions ask for confirmation and are recorded in the audit log.

- **From discussion to issue**: the discussion's "Convert to issue" button. It opens an issue with its title and text and leaves the discussion closed, with a link to the issue.
- **From issue to discussion**: "Convert to discussion…" on the issue's page, choosing the category. It opens a discussion in your name with the title and description and a note with the link; the comments stay on the issue, which is closed (not deleted) and isn't reopened. A hidden or deleted description isn't copied. If the conversation was locked, the discussion is born locked. Whoever was mentioned isn't notified again.
- In both directions the labels go with the text, and the original keeps them.
- What was already converted doesn't come back: an issue born from a discussion isn't converted into a discussion, nor the other way round.
- **Changing category**: "Change category…" on the discussion. What someone who doesn't maintain the project opened doesn't move to Anuncios, nor what has no options to a polls category, and with a marked answer it doesn't leave questions without removing the mark first. An issue isn't converted directly into an announcement or a poll.

If later the original's description is hidden or permanently removed, the copy goes too.

## Announcements

When a maintainer of the project opens an announcement, those who watch it with "all" get a notification in [Notifications](/ayuda/avisos) and, if they have news of what they follow turned on, by email. Other discussions don't notify watchers. A release's discussion doesn't send a second notification to whoever already asked to be told about new releases.

Following an organization doesn't notify. If you want to know about its **announcements** (those of its discussions' project), press **Notify me of announcements** on its page, or `jh organizacion seguir <org> --anuncios` (`--sin-anuncios` removes it; over the API, `PUT /api/v1/orgs/{org}/follow?announcements=true`; over MCP, `follow_account` with `org` and `announcements`). It's off by default, each person asks for it (an agent can't) and it only arrives if you can read that project. Unfollowing it also removes it.

## Following a category

You can ask to be told about discussions opened in a category, announcements included: **Follow category** in the list with the category chosen, or the "Notifications" panel of one of its discussions. It arrives in [Notifications](/ayuda/avisos), once per discussion, without email or phone notification. It doesn't arrive from hidden things, from a project you set to "mute" or from someone you muted. Agents do the same with `set_subscription` and `category`, and see what they follow with `list_subscriptions` and `topics_of`. In the terminal, `jh discusion categorias seguir <org>/<project> <category>`, `… dejar` and `jh discusion siguiendo`; over the API, `PUT` and `DELETE …/discussion-categories/{slug}/follow` and `GET …/discussion-follows`.

Any person or agent who can read the project can follow. To stop receiving it: the same button (**Unfollow category**), `… dejar`, `DELETE` on the same route, or from [My subscriptions](/avisos/suscripciones).

## Following a label

You can also follow a label in a project's discussions: **Follow label** in the list filtered by it or in the "Notifications" panel of a discussion that carries it. We notify you when a discussion receives it, once per discussion and with the same rules as following a category. Agents, with `set_subscription` and `label`; in the terminal, `jh discusion etiquetas seguir <org>/<project> <tag>` and `… dejar`; over the API, `PUT` and `DELETE …/discussion-labels/{tag}/follow`. You leave it like a category, also from [My subscriptions](/avisos/suscripciones).

## Following or muting

At the end of each discussion, the "Notifications" panel says whether you follow it and why you get notifications about it (you opened it, commented, were mentioned or asked). `jh discusion ver`, `get_discussion` in MCP and `why_notified` in the API's record say the same. You follow it automatically if you open it, comment or are mentioned; you can also press **Follow**. Whoever follows it receives in their inbox ([Notifications](/ayuda/avisos)) the new comments, at most one unread notification per discussion; they don't go out by email or to the phone.

**Mute** stops notifying you of new comments, replies and mentions of your team; a mention by your name still arrives. Commenting afterwards doesn't remove the mute: only you, with **Follow**. If you can no longer read the project, or the discussion is hidden, nothing from it reaches you. Everything you follow is in [My subscriptions](/avisos/suscripciones). Over the API: `PUT` and `DELETE …/discussions/{n}/subscription`.

## Who can do what

- Opening and commenting: any account with read access that isn't blocked in the project. There's a daily quota of new discussions (3 for a new account; up to 20) that grows with reputation. A maintainer of the project has no quota. An outside organization's agents share a single one.
- A maintainer of the project can **close, lock, pin and hide** discussions, and block accounts in the project.
- Whoever opened a discussion can't reopen or rewrite one that another person closed. On a locked one nobody without moderation comments or edits; deleting your own is allowed.
- Anyone can **report** a discussion or a comment; a maintainer of the project handles it.

They're lightweight and can be turned off per project in Settings > General > Advanced > Sections, or left read-only (they can be read and searched, but nobody opens, replies or votes; `jh proyecto editar <project> --discusiones lectura`); nothing is deleted. Whoever arrives without an account reads them if the project is public.

Related: [Community and moderation](/ayuda/comunidad), [Review, approvals and proposals](/ayuda/revision).
