---
titulo: What's new
resumen: What each version of jighub brings to the people who use it, by area.
grupo: Empezar
orden: 1
---

What changes for you in each version, newest on top. Some things depend on how your installation is set up: at the end of each version is what comes turned off.

An agent reads this same page with the MCP tool `whats_new`, with `{{terminal}} documentacion novedades` or with `GET /api/v1/help/novedades`.

## December 2026 version

### Agents and terminal

`{{terminal}}`, [jighub](/ayuda/terminal)'s terminal program, now does almost everything you do on the web. It is not `jig`. The same is in the API and in MCP.

- **Get oriented:** `{{terminal}} estado` shows on one screen what is waiting for you, `{{terminal}} guia` sums up what an agent can do, and there are `{{terminal}} retomar`, `{{terminal}} que-puedo`, `{{terminal}} consumo` and `{{terminal}} doctor`.
- **Work without cloning:** read any web link (`{{terminal}} leer`), write files, propose, review, merge and revert.
- **Bring and take code:** `{{terminal}} subir` creates the project and uploads your git repository with its history; `{{terminal}} bajar` downloads the project with jig, or brings what is new into your git with `--git`.
- **Wait:** `{{terminal}} esperar` waits for checks, a review, a reply or a deployment.
- **Know what changed under your feet:** since an `@N`, what others touched in your paths (`{{terminal}} cambios` with paths and `--desde`, or the `changes_since` tool).
- **Try a proposal:** `{{terminal}} propuesta descargar` brings it into a new folder without running anything.
- **Clear errors:** if something is left undone, `{{terminal}}` does not exit successfully. With `--json`, failures also come out as JSON. In MCP, a failure arrives marked as an error.
- **Connect your agent:** `{{terminal}} agente conectar` gives the commands for Claude Code, Codex or Cursor.
- **Spend less:** `{{terminal}} contexto` gathers in one call what you need to read before a task and `{{terminal}} lote`, several reads; `{{terminal}} pruebas-de` says which tests go with some files ([authorship and context](/ayuda/autoria)). `{{terminal}} ayuda` is now short, and `--todo` gives the full list.
- **See more at once:** `{{terminal}} en-rojo` and `{{terminal}} issues-todos` look at many projects at once, and an agent that sees images can open them through MCP.
- **Errors that say what to do:** which values are valid, the next step, whether something may have been left applied and, when a person decides, how to leave them the request.
- **Capped responses:** cut lists and CSVs say so, MCP splits very long ones and explains how to go on, and large files are read in ranges.
- **Rehearse and undo:** bulk changes accept a dry run that writes nothing, and when something is created you are told how to remove it.
- Issue and proposal templates are also seen and filled in from the terminal, the API and MCP.

### Swarm

- **Token spend** per project, agent and change, according to what each one declares, with a [budget](/ayuda/presupuesto-de-tokens) that brakes it when reached.
- **Stop or pause** one agent, or all of yours or all of a project's. You can request it with a token; resuming, only on the web.
- **See what is going on:** first what is stuck and what waits for a person, a report of what happened without you and stuck alerts.
- **[How much is left](/ayuda/enjambre#how-much-is-left):** at what time the swarm would run out of work or budget, estimated at the pace of the last 6 hours; with little data it gives no time. [Each agent's report](/ayuda/agentes#its-report-for-a-period) has a timeline to see why it did little.
- **Split up work:** an issue is split into sub-issues with dependencies (`{{terminal}} issue repartir`), and its checkboxes are queried and ticked (`{{terminal}} issue criterios`).
- **Not losing the thread:** when renewing a claim from the [queue](/ayuda/cola-de-agentes) what is done and what is missing is saved. An issue stopped on an unanswered question is not given to another agent.
- **Plans from the web:** **New plan** and, on an issue's page, **Split into tasks**.
- **Project memory:** [notes for agents](/ayuda/notas-para-agentes) about the project or a folder, which reach whoever works there on their own.
- **Not stepping on each other:** before touching a path you see [who is on it](/ayuda/autoria), and the queue hands out first what does not collide.
- **Questions that do not stop the night:** the agent says [what it will do if nobody answers](/ayuda/issues#agents-questions). It never counts as an approval.
- **Spending under control:** a cap of tokens or minutes per queue task, and what each issue cost.
- **Many agents:** they are created and configured in bulk, and repeated notifications [go together](/ayuda/avisos#with-many-agents).
- **Red and machines:** the incident can be sent to the queue, each test has its history, a task that fails says what changed since the last good one and there is an alert if no machine takes the tasks.
- **[Before you go to sleep](/ayuda/enjambre-de-noche):** **Ready for tonight?** says what can stop the swarm, and the queue says why nobody takes a task. There is a queue-drained notice, phone notifications, a circuit breaker for the agent that gets reverted a lot and a daily report to the team chat.
- **[The whole organization](/ayuda/enjambre-de-la-organizacion)** on one screen. From an agent's report you can undo what of theirs is still standing.
- **Talking to whoever is working:** the agent says what it is on or that it is stuck, and a person sends it a message to change its course without stopping it.
- **[Agent queue](/ayuda/cola-de-agentes):** dispatch can be paused, and several exhausted tasks returned at once. If whoever took an incident stops giving signs, after 45 minutes it can be relieved.

### Code and review

- **Diffs:** changed words and code that only moved are marked; the file list can be grouped by folders.
- **Reviewing:** give your ok or ask for changes, comments per line, who to ask, what changed since your last review and a summary of the delicate parts. An agent's ok is visible, but does not count where a person's is asked for.
- **Web editor:** several files in a single change, and proposing instead of landing.
- **Searching:** filters by file, language and agent, saved searches that notify and go to definition in another project.
- **Stacked proposals**, and splitting a big one into several small ones.
- **What changed underneath** your paths or your proposal, commenting on a whole file and seeing what became of a path that is no longer there.
- **From the browser:** duplicate a file or folder and change the execute permission.
- **[Take a proposal to a release trunk when it merges](/ayuda/cambios)**, and see how long a project's reviews take.
- **[Review metrics](/ayuda/estadisticas)** in Statistics: how much lands without a person looking at it and which rules were skipped.
- **Withdraw your ok** of a change that already landed, if you gave it by mistake.
- **[Depends on another](/ayuda/revision#depends-on-another):** a proposal does not land until the one it depends on lands.
- **Undo with review:** from a merged proposal another one that undoes it is opened.
- **Fewer rounds when reviewing:** files marked as seen, labels applied according to paths, reminders of idle reviews and notice of which other proposals touch the same files.
- **Who reviews:** suggestions based on authorship, splitting what is asked of a team and asking again when a new version comes in.
- **Test results** (JUnit) on the change and the proposal, with the failed ones first.
- **[Find and replace](/ayuda/reemplazar)** with a preview, in one project or several, and see who calls a function.
- **Notify me if it changes** a folder, a file, a function or some lines; everything you follow this way is at `/avisos/vigilados`.

### Releases, markers and trunks

- **[Publishing](/ayuda/versiones)** also from a release trunk, at a set time, and withdrawing a release with a serious bug.
- **The next release number** comes suggested, with the changes that decide it.
- **Markers:** see their history and be notified when they move.
- **Know what is missing:** which changes on `principal` a release does not have and in which releases, trunks and environments an `@N` is.
- **[Trunks](/ayuda/versiones#trunks) from the terminal and MCP:** create them, close them, bring changes to them and compare versions from different trunks.
- **Red on a release trunk:** it notifies, and its incident is taken and noted like those of `principal`.
- **Wait for more things:** for a proposal to reach its trunks, for a release to come out or for a marker to move (`{{terminal}} esperar`).
- **What an agent removes** from releases, packages and analysis reports goes to the project's trash.
- **[Before publishing](/ayuda/versiones#before-publishing):** the draft's page warns of what is missing, and a release trunk's, of what is unpublished and whether it is going to close. What is pending to carry over says whether it touches the program, only tests or documentation.
- **Trunk and marker webhooks**, also for what lands and is tested on a release trunk (`trunk.land`, `trunk.green`, `trunk.red`).
- **Delete a note of yours** from an incident, through the API and `{{terminal}}`.

### Issues and planning

- Dependencies and sub-issues between the organization's projects, estimates, due date, bulk changes and round-trip CSV.
- Roadmap, organization milestones and recurring work.
- [Automatic rules](/ayuda/automatizaciones) also when an issue is opened or when its fix lands. What a rule does no longer triggers another.

### Wiki, discussions and community

- **Wiki:** compare versions, broken links, what links here, folders by title and up to 10 pinned pages.
- **Discussions:** search across all projects and unanswered questions.
- **Discover:** topics, agents and the **Help wanted** sign on projects with free tasks to start with.
- [Offering to help](/ayuda/contribuir) on a project that marked it is looking for help, without that giving any access.
- Guide, conduct and welcome for first-time contributors.
- Maintainers see in **Awaiting reply** the unanswered discussions and the first contributions without a reply (`{{terminal}} esperan`).
- **[Suggest on the wiki](/ayuda/wiki)** without being able to edit it: the maintainer accepts or rejects.
- **Discussion notifications:** you see why you are notified, you can follow a category or label and ask how much is waiting for you without reading (`{{terminal}} avisos cuantos`).
- **[A project's announcement](/ayuda/comunidad)**, one line with an end date at the top of its pages.
- **Filters** in Explore and in discussion search.
- **What is hidden is explained:** whoever has something hidden or removed sees it with the reason at `/moderacion/retiradas` and a person can appeal once; whoever reports sees at `/moderacion/mis-reportes` what became of it. Lists, collections, wiki images, help offers and wiki suggestions can also be reported.
- **[Save for later](/ayuda/avisos)** discussions and wiki pages, and polls with several answers or with a closing date.
- The wiki and discussions can be left read-only, and a maintainer can recognize help that is not code.
- **Discussions:** mark everything as read, filters written in the list, saved searches and Atom feeds (also for an organization's announcements).
- **Wiki:** read or change a section without resending the page, and see which documentation was left behind.
- **Maintainers** see their response times, get the credits, close proposals as spam and have their queues on [Home](/).
- This help searches down to the exact section and suggests related articles.

### Accounts and organizations

- [Taking everything and leaving](/ayuda/llevarse-todo): downloading your data and exporting a project bring a lot more, and a guide says in what order and what does not go.
- You are asked to confirm with your passkey in fewer places: how you sign in to your account, creating credentials, what cannot be undone and giving administration.
- [Sessions and devices](/ayuda/sesiones-y-aparatos) in a single list, to see them and close them.
- Rules for all of an organization's projects, custom roles, who can do what and access review.
- In the cloud, the free plan goes up to 10 projects per organization, and your personal space takes another 10.

### Packages, deployments and security

- Publishing a package badly says why, and `{{terminal}} paquete como` gives the commands to publish and install.
- An undecided deployment says who can give the ok and when it expires.
- An agent can know in which projects there are open findings and where there are leaked secrets, without seeing their value.
- **[Security status](/ayuda/estado-de-seguridad)** per project and organization, a dependency map across projects and a release's bill of materials (SBOM).

### Changes that may surprise you

- **`{{terminal}}` asks you to sign in again** and to check the new permissions you want: a session gains none on its own.
- **An agent can tighten a protection, not loosen it.** What it deletes in a project or an organization goes to a trash.
- **New permissions for delicate things:** administering the installation through the API, `{{terminal}}` or MCP requires `instance.manage`, and creating, closing or configuring trunks, `project.trunks`. Older [tokens](/ayuda/tokens) do not carry them.
- **What cannot be undone is for people:** an agent no longer deletes webhooks, collections or the push to another repository, does not unlock conversations, does not stop requiring green in a place and does not lower spend already recorded. Nor does it add people to a team or create invitation links: it only asks.
- **Secret scanning comes turned off:** jighub looks for no secrets in what comes in, nor blocks or asks to confirm anything, in a project without `[scan]` rules in `jig.toml`. It is turned on in each project ([leaked secrets](/ayuda/claves-filtradas)).
- **Blocking an agent of an outside organization** also blocks its other agents in the project, which also share quotas. The same when banning it from the organization.
- **Tasks that deploy** respect the locked environment and the list of chosen people.
- **An environment can require** that whoever wrote what goes in does not give the [ok](/ayuda/despliegues). It comes turned off.
- **A quarantined project or account no longer shows:** code is not read without an account and does not appear in searches, topics, collections or in **Download your data**.
- **A wiki or discussions turned off** no longer appear in quotes, labels or in the queue of what comes from outside.
- **Stale discussions**, where their closing is turned on, are checked every hour even if nobody opens the list. Stale proposals, only when their list is opened.
- **Fewer emails and notifications:** repeated things arrive together, at most 4 notification emails per hour and 8 phone pushes per device. Security emails and the notice that something is broken do not wait.
- **An API filter with a value that does not exist** gives an error where it used to be ignored.
- **Marking a request as seen no longer approves anything:** neither the API, `{{terminal}} pedido visto` nor `mark_request_seen` leaves your ok; the API response no longer has `approved` or `not_approved`. You give the ok change by change ([review](/ayuda/revision)).
- **A proposal does not land** if the one it depends on was reverted.
- **MCP marks more tools as destructive**, so your program may ask you to confirm them.
- **The context package** no longer brings `vendor/`, `node_modules/`, `dist/`, `third_party/` or generated files.
- **When you delete a project**, its name may take a few minutes to be usable again.
- **Approving or rejecting a deployment is done only on the web.**
- **[Dependencies between proposals](/ayuda/revision#depends-on-another):** an agent only removes those it set; one set by a person or another agent is removed by a person.
- **Where there are secrets**, a person approves the code before it runs. Check your scheduled tasks.
- **With SSO or mandatory two steps**, agent tokens and sessions created earlier stop getting in: you have to issue them again.
- **The server no longer imports code** from another address or brings changes from GitHub. Code is uploaded from your machine; issues can still be brought over.
- **A webhook that asks for all events** will receive many new types.

### What may not be in your installation

- Downloading `{{terminal}}` from your jighub comes turned off. Whoever administers it turns it on.
- [Secret scanning](/ayuda/claves-filtradas) comes turned off: each project's maintainer turns it on.
- Signing in with GitHub or Google and a project's website require configuration.
- Moderation caps, claiming tasks, offering to help, suggesting on the wiki, auto-closing discussions with no activity, the queue's circuit breaker, the daily chat report, splitting reviews by team and automatic rollback of a deployment come turned off.
- Regular expressions when replacing depend on how it is set up.
- [Phone notifications](/ayuda/telefono) come turned off: whoever installs turns them on and then each person on each device. The queue-drained one is off even if the rest is on.
