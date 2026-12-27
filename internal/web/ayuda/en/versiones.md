---
titulo: Trunks, markers and releases
resumen: Names for points on the trunk, publishing releases and a project's trunks.
grupo: Conceptos de jig en la web
orden: 15
---

## Markers

A **marker** is a name that points to an `@N`. jig sets two: `@verde` and `@verde-completo`. A project can create its own, for example `@produccion`. There are two kinds: **fixed**, which do not move (like a git tag), and **moving**, which are moved by hand. On the web they show on the trunk, on each change and in ranges (`@produccion..@verde`). They are created and moved from each project's Trunks tab, with land permission. To see the code at a marker, type its name in **Go to another change** or put it where the number goes in the address (`/arbol/@produccion`); `/descargar/produccion.zip` downloads that code. In **Compare** you can type two markers (`@v1.0` and `@v2.0`). It also works where a number goes when reading and comparing from outside: `ref=produccion` in the API's `tree`, `file`, `blame`, `line-history` and `text-history` (`from` and `to` in `compare`), and `jh archivo ver … --cambio produccion` or `jh comparar o/p @produccion @verde`.

From the terminal: `jh marcadores org/project`, and `jh marcador crear|mover|borrar org/project nombre --motivo "…"` (creating and moving require `--cambio @N`; `--movil` creates a moving one and `--tronco` works on a release trunk). An agent also has `list_markers` and `manage_marker` through MCP, with the same `project.land` permission and the same protections. With `action` set to `protect`, `manage_marker` adds a pattern (like `v*`) to the protected markers; it requires `project.settings` and none is removed that way. Changing the list through the API, an agent can only add patterns or widen them; removing or narrowing is done by a person. **Deleting a marker is done by a person:** it does not come back and the name is used up, so an agent gets a 403.

A marker's **history** says when it was created and each time it moved: from which `@N`, who and why. On the Trunks tab, in the row of a moving one that already moved; with `jh marcador historia org/project produccion`; through MCP, `list_markers` with `history`; and in the API, `GET …/markers/{name}/history`. Whoever sees the markers sees it.

Is a release green before publishing it? Each trunk has its verifier: `jh verificacion org/proyecto --tronco v1`, `trunk_status` with `trunk` in MCP and `GET …/verification?trunk=v1`.

## Protected markers

On the Trunks tab, the project's maintainer types name patterns, one per line (up to 20). The asterisk stands for any stretch: `v*` protects `v1.0` and `v2.0-rc1`. A name that matches can only be created, moved or deleted by the maintainer, also when publishing a release or deleting its draft, on the web, in the API and with `jh`. In a release already published with a matching name, only the maintainer changes the title, the notes and whether it is a pre-release, and uploads, deletes or replaces its attachments; an upload already on its way when it was published or the name was protected is not saved. With a token, it also has to carry the `project.settings` permission. Others can save drafts with that name, with their notes and attachments, but not publish them. Every change to the list and every denied attempt are recorded in the audit log. Through the API: `…/protected-markers`.

The rule is applied by jighub. The tokens jighub gives `jig` do not allow touching markers, but whoever administers the jig server can do it directly there, and the `[markers]` rules in `jig.toml` move moving markers without going through jighub. Do not put in those rules a name you want to reserve for maintainers.

## Releases

A **release** (`/{org}/{project}/versiones`) rests on a fixed marker with the release's tag (`v1.4`). On publishing it, its change summary is frozen: by task and by label, with the agents and people who took part. The written notes can be edited (with a [protected name](#protected-markers), only maintainers); the `@N` and the tag cannot. Each release offers reproducible `tar.gz` and `zip` files with their SHA-256 sum. Drafts are only seen by those who can land.

When the main trunk has already moved past a published release, its page says how many changes have landed since and takes you to see them and, if you can land, to publish the next one. The list says it on the latest release.

### Before publishing

A draft's page tells whoever can publish it whether its `@N` is green, whether there is an open incident on its trunk, whether it carries any change that was reverted afterwards, what remains open in its milestone and whether it has no notes. **A release's milestone is the one named like its tag**, with or without the “v” (`v1.4` or `1.4`). These are warnings: none prevents publishing.

If the release comes out of a release trunk (not `principal`), the page also says, even once published, what is needed to **maintain** it: whether it carries changes that are not on the trunk it came from (a fix made only there is lost in the next one; bring it over with `jh cambio llevar`), whether that trunk has later changes that have not come out in any release, and whether jig will close it for inactivity (or it is already closed). A closed trunk is not reopened: to go on fixing the release, first create a kept trunk born from its `@N` (for example `v1@7`). When another release comes out of the same trunk, the previous one stops saying it.

When publishing you can check **Close milestone** (it comes checked if nothing is left open in it); its open issues stay in it, and to move them to another there is the milestone's page. If the release is published without closing it, its page reminds you it is still open.

With `jh`: `jh version publicar org/project v1.4 --ensayo` shows the list without publishing, and `--cerrar-hito` publishes and closes it. Through MCP, `get_release` with `readiness` and `publish_release` with `close_milestone`; through the API, `GET …/releases/{tag}/readiness` and `POST …/publish?close_milestone=true`.

### Withdrawing a release

If a published release has a serious bug, on its page open **Withdraw this release** and say why. It is not deleted: whoever asks for it by its tag still downloads it, with the warning and the reason on the page, the list, the Atom feed, the API, MCP and `jh`; it stops being [the latest](#order-between-releases) and does not count as the release a change came out in. An environment with automatic deployment by release does not go back on its own. **Offer it again** undoes it. With `jh`: `jh version retirar org/project v1.4 --motivo "…"` and `jh version restaurar`; through MCP, `update_release` with `withdraw` or `restore`; through the API, `PUT` and `DELETE …/releases/{tag}/withdrawn`. It requires the same as publishing, and with a protected name only the maintainer can. An agent can withdraw, but offering it again is done by a person: it also cannot publish another release on the same `@N`, nor request that `@N` in an environment that only accepts published releases.

### To whoever reported what it fixes

On publishing, whoever opened an issue fixed by the changes the release introduces (since the previous one) gets a notification with the number and the tag; if an agent opened it, whoever answers for it gets it. Being able to read the project is enough, so it also reaches whoever reported without being on the team. There is no notice for the first release, nor for those that come out of a release trunk, nor for what was reverted before the cut.

### Publishing at a set time

A draft can publish itself: on its page, set the date and time (UTC) and press **Schedule**; doing it again changes it and **Remove the time** cancels it. With `jh`: `jh version programar org/project v1.4 --hora 2027-01-02T15:00:00Z` or `--quitar`. Through MCP, `update_release` with `publish_at` or `unschedule`; through the API, `PUT` and `DELETE …/releases/{tag}/schedule`.

The close-milestone box also applies when scheduling (`--cerrar-hito` in `jh`, `close_milestone` in MCP and the API): the milestone named like the tag closes when the release comes out, not before. If it could not be closed, the release comes out anyway and whoever scheduled it gets a notification. Scheduling again without the box, or removing the time, forgets it.

At that time it is checked again that whoever scheduled it, with the same token if they asked with one, can still publish: the account is still active, keeps the permission, the project is not archived and the name has not become protected out of their reach. If not, it is not published, the page says why and they get a notification (an agent's, to whoever answers for it). It cannot be scheduled with a connected application or a CI credential.

### What upgrading brings

To know what you gain going from one release to another: **Compare two releases** on the web; `jh version ver org/project v1.2 --desde v1.0` (with `--cambios`, since the previous one); `get_release` with `since` or `changes` through MCP; or `…/releases/v1.2/changes?since=v1.0` through the API. It shows the changes, merged proposals and closed issues, and what to look at before upgrading: migrations, new variables in `.env.example` files, how it is started and what is marked incompatible ([what is looked at](/ayuda/despliegues)). In the API it is `upgrade`; on the web it shows when looking at [what goes out in an upload](/ayuda/despliegues).

### A fix for an earlier release

A release also comes out of a release trunk: `v1.0.1` from trunk `v1`, after [bringing it the fix](#trunks). In **New release** choose the trunk; the `@N` is that trunk's (written `v1@3`) and its fixed marker is created there. The tag can no longer be a `principal` marker. You can publish from a trunk already closed too: it shows in the list as “closed”. With `jh`: `jh version crear org/project v1.0.1 --tronco v1`; through the API and MCP, `trunk`.

The summary and notes count what landed since the previous release of that line: what was brought from `principal` appears with its number, its proposals and its issues from `principal`; what was only done on the trunk, as `v1@3`. Downloadable files come from that cut, and the page and the API say which trunk it is from.

Publishing it after a newer release does not make it [the latest](#order-between-releases). Whoever can land sets whichever they want as latest when editing it, with `jh version editar … --ultima` or with `latest` in the API and MCP; it is removed with `--no-ultima`, and on its own when one with a number higher than all is published.

### Notes written on their own

In **New release** the notes already come written with what landed since the previous published release: merged proposals with their title and number, closed issues, the other changes with their reason and the authors, with a separate line that thanks first-time contributors, also if theirs landed as a proposal. You can change or delete them, and nothing is saved or published until you ask. If you change the `@N` without having touched the draft, it is written again and you see it before saving.

To start from another release, or in **Edit the notes**, choose which and press **Generate notes**: the draft is added below what you already had written.

Through the API, a draft created without `notes` comes with them written. When publishing straight away, without a draft, nothing is written on its own. Also with `jh version notas` (with `--a notas.md` they go to a file, to fix them and create the release with `--notas-de notas.md`) and in the API (`…/releases/generate-notes`). `jh version crear … --generar-notas` writes them when creating the release, after the ones you give (`--desde ETIQUETA` chooses from which).

So that two people do not overwrite a draft's notes, `jh version editar` accepts `--visto` with the mark that `jh version ver` shows; in the API and MCP it is `text_version` in `update_release`. If the title or notes are already different, nothing is written.

## The next release number

When creating a release, the tag comes already written with the number that fits and below it says why and which changes decide it. It is a suggestion: change it if you like. Nothing is created until you ask.

It counts from the previous published release of the line, without what was reverted. The first number goes up with whatever has a label `incompatible` (or `breaking`), the second with what has `mejora` or `novedad`, and the third with the rest. The note sections whose title says “novedades”, “mejoras” or “rompe compatibilidad” also count. What a label leaves out of the notes does not decide. If the project numbers with one or two numbers, or by year and month, the number comes out that way.

Also with `jh version siguiente` (`--tronco`, `--cambio`, `--json`) and in the API (`…/next-release`).

### Grouping by label

Each change counts with the labels set on the change, on its proposal and on the issues it closed. The notes are split into sections, in order, and a change goes into the first one it fits; what fits none goes to **Other**. If there is nothing to split, they are grouped into proposals, closed issues and changes by task.

To start with there are three sections: New features (`mejora`), Bugs fixed (`bug`) and Documentation (`documentación`). The maintainer chooses others in **Settings > Publishing > Release notes**, one per line, like this:

```
What's new = mejora, idea
Fixed = bug
```

There you also name the labels that leave a change out of the notes. It accepts 20 sections, 20 labels per section and 20 exclusions. Without the web, `jh version ajustes-notas org/project`, the `release_note_settings` tool or `…/release-note-settings`; changing it requires `project.settings`. To avoid overwriting what someone else changed since you read them, repeat their mark when changing them (`--visto` in `jh`, `etag` in MCP, `If-Match` in the API): if they are already different, nothing is saved. The same applies to `jh proyecto marcadores-protegidos` and `jh analisis ajustes`.

Since anyone who sees the project reads the notes, they name nothing from other projects or what moderation hid, and their labels are not read either. Reverted changes do not show among the changes: what landed and was reverted or undone before the cut is named separately, under **Undone before this release**. At most the 300 newest changes and 60,000 characters go in; if not all fits, it warns.

Not to be confused with `jig release`: that command only frees an agent's folder and has nothing to do with releases.

A release's files and the addresses to download them show in `jh version ver`, in `get_release` (MCP) and in `assets[].downloads` in the API.

To follow them with a feed reader, `/org/project/versiones.atom` carries the published releases. In a private project the reader sends a token with read permission in `Authorization: Bearer`. `/org/project/versiones/ultima` leads to the latest published one that is not a pre-release.

**README badges** (only for a public project): besides the trunk status one, `/org/project/insignia/version.svg` says the latest release and `/org/project/insignia/tareas.svg` how many issues are open to start with (with `?para=agentes`, those ready for agents). The text to copy for all three is in the project's **Settings**, under **Badge for your README**. Without a browser, `jh proyecto insignias <org>/<project>`, the MCP tool `project_badges` or `GET /api/v1/projects/{org}/{project}/badges` give the addresses, the text to copy and the project's Atom feeds.

### Order between releases

“The latest” is the published non-pre-release one with the highest version number, not the one published last: a `v1.0.1` released when `v2.0` already exists does not take its place. Between tags without a number to compare, the date rules. One set by hand goes ahead.

For an installation script, `/org/project/versiones/ultima/descargar/codigo.tar.gz` (or `codigo.zip`) always downloads that release's code, and with the name of an attachment it downloads that attachment. Add `.sha256` for its sum, or ask for `SHA256SUMS`: a file with the sums of everything downloadable from the release (also at `…/versiones/v1.4/descargar/SHA256SUMS`), for `sha256sum --ignore-missing -c SHA256SUMS`. The release page links `SHA256SUMS` and says which `@N` each file is from, who uploaded it and when; the API (`tx`, `uploaded_by`, `built_at`, `sha256sums_url`), `get_release` and `jh version ver` give the same. `jh version bajar organizacion/proyecto v1.4` downloads the files and checks each sum: if one does not match, it says so and does not keep the file. Sums detect a download broken or changed along the way, not who made the file: they carry no signature. With `curl`, use `-L`; in a private project, also send the token in `Authorization: Bearer`. The trunk has [its own feed](/ayuda/cambios).

## Reactions and discussion of a release

A published release's page accepts **reactions**, the same as in a conversation: whoever can comment in the project reacts, with the same blocks and interaction limits, and it is removed by pressing again. A draft has none.

The project's maintainer can **open the release's discussion** in the announcements: with the box when publishing (**Open a discussion for this release when publishing it (in announcements)**) or afterwards, from the page. Discussions must be turned on and there must be an unarchived announcements category. Each release has a single discussion, and a draft none. The page links the discussion and the discussion links the release. If the discussion is hidden, the page shows it only to moderators. It sends no notices or emails beyond those of any discussion.

If the release is published but the discussion cannot be opened, it says why and it can be opened later.

Also through the API (`…/releases/{tag}/reactions` and `…/releases/{tag}/discussion`) and through MCP (`get_release`, `react_release`, `open_release_discussion`). The discussion is opened by a person who maintains, or by an agent if both it and whoever answers for it can publish releases; it is marked that an agent opened it. In `jh`: `version ver` shows them, `version reaccionar` reacts and `version discusion` opens the discussion.

## If an attachment is not saved

The warning names the file and says what to do. Those that went before it in the same upload are saved; check the list before repeating.

- **There is already one with that name**: delete it first, or upload it from the terminal with `--reemplazar`.
- **It exceeds the per-file or per-release cap** (both are stated above the button): delete some, put several together in a zip or link in the notes what does not fit.
- **It is empty**: check that it was generated properly.
- **The name is not valid**: no invisible characters, up to 200 characters and not ending in `.sha256`.

## Uploading attachments from a script

To publish the binaries you build without going through the browser: `jh version subir org/project v1.4 dist/app-linux`. Several can be given at once. The file is named as on your disk, or as `--nombre` says, and `--reemplazar` changes the one that already has that name (the old one keeps being downloadable until the new one is complete). To download only some, `jh version bajar org/project v1.4 --archivo '*.deb'`. `jh version quitar-archivo` deletes it. A draft is changed with `jh version editar` and deleted with `jh version borrar`; if the generated files failed or were lost, `jh version rehacer` prepares them again. Through MCP, `create_release`, `publish_release`, `rebuild_release` and `upload_release_file`, which attaches a file of up to about 9 MB. Through the API it is `POST …/releases/{tag}/assets/{name}` with the file as the body. The caps and permissions are the web's. Through MCP, `upload_release_file` with `replace` substitutes the one that already has that name.

**What an agent removes goes to the project's trash:** an attachment it deletes or replaces, and a draft it deletes, with its attachments. It is listed and restored with `jh quitado` (`project_trash` in MCP), with land permission and, if the name is protected, as the maintainer. It still counts towards storage while there; a restored draft comes back without a scheduled time. Deleting it for good is done by a person. What a person deletes does not go through the trash.

## Getting notified

In **Releases**, **Notify me**: check new releases or any moving marker (for example `@produccion`). In the marker list under **Trunks** there is the **Follow** button, and `jh marcador seguir <org/project> <name>` does the same. For a family use a pattern (`entorno-*`): it also notifies when one that matches is created or deleted. The notice reaches **Notifications**, and your email according to your settings, with the `@N` before and after, who moved it and the first 10 changes coming in or going out; what you move yourself does not notify you. When it is moved with `jig`, it shows in a minute or a bit more; several moves in an hour are a single notice. If a marker you follow by name is deleted, you get one last notice and it is no longer watched. You can watch 20 markers per project and 200 things in total. Also through the API (`…/release-watch`) and MCP (`release_watch`, `set_release_watch`). Choosing what you watch is a person's thing: an agent can read it, not change it, and waits with `jh esperar marcador org/project produccion` or `jh esperar version org/project v1.4` (`wait_for` with `for=marker` or `for=release`). What you watch across all your projects is at the bottom of [Projects you watch](/avisos/suscripciones/proyectos), in `jh vigilar lista`, in `GET /api/v1/user/release-watches` and in MCP `list_release_watches`.

## Trunks

A project has a `principal` trunk. You can also create others, with a name and purpose, for example to maintain an earlier release or isolate a large piece of work. They are created and closed on the Trunks screen (`/{org}/{project}/troncos`), with land permission; a closed one is not reopened. To work on one from your machine: `jig start "tarea" --trunk v1`. To copy a fix from `principal` to it without using your machine, open the change and press [Backport to a release](/ayuda/cambios).

If the verifier leaves a kept trunk red (`--conservar`, or the box when creating it), the incident notice comes up in **Notifications**, with a link to that trunk, and closes on its own when it is back in order. If the verifier reverts something there, whoever answers for the authoring agent is told, as on `principal`. How to take it and note it: [release trunk incidents](/ayuda/tronco).

To read what is on a release trunk without a folder: its history with `jh cambios org/project --tronco v1` (`changes?trunk=v1`, `list_changes` with `trunk`), and also `jh archivos`, `jh archivo ver`, `jh autoria` and `jh cambio ver` accept `--tronco v1`; through MCP, `trunk` in `list_files`, `read_file` and `trunk_status`; through the API, `?trunk=v1`. Comparing two `@N` of that trunk and getting its patch: `jh comparar … --tronco v1` and `jh cambio parche … --tronco v1` (`compare_changes` with `trunk`). Finding who put a text: `jh quien-puso … --tronco v1`. Its code is downloaded whole with `jh proyecto descargar org/project --tronco v1`.

To download its code, the **Download** menu while looking at it, or `jh proyecto descargar org/project --tronco v1` from the terminal.

From the terminal: `jh troncos org/project`, `jh tronco ver|crear|cerrar org/project v1` (creating requires `--proposito`) and `jh cambio llevar org/project @120 --a v1 --motivo "…"` (without `--a` it says which trunks it can go to; with `--ensayo` it writes nothing; with `@120,@123` it takes them one by one, in order, and stops at the first that does not go in; with `--otra-vez` it repeats one that landed on that trunk and was undone there). To revert on a release trunk, `jh revertir org/project @7 --tronco v1` (without `--confirmar` it writes nothing). Through MCP, `list_trunks`, `manage_trunk` and `graft_change`; through the API, `…/trunks`, `…/trunks/{name}` and `…/changes/{N}/graft`. The permissions are the web's; with a token, creating or closing a trunk also requires **Create, close and configure trunks** (`project.trunks`), which is checked separately and older tokens do not have.

### Telling your CI what happens on a release trunk

The `trunk.land` (a change lands), `trunk.green` and `trunk.red` (verifier run, on a kept trunk) webhooks serve to build and test a release's patch without watching. They are separate from `land.created` and `verify.*`, which are only for `principal`.

### Comparing releases from different trunks

**Compare releases** gives the summary and **View the full diff** also when each release was cut on its own trunk: they are the files as they stand at each point. Below are the changes that only each side has since they split, and the diff is downloaded as `.patch` or `.diff` (`jh cambio parche org/project v2@3 --desde v1@12`). Without opening the web: `jh comparar org/project v1@12 v2@3 --diff`, `compare_changes` with `from_trunk` and `to_trunk` through MCP, or `…/compare?from=12&from_trunk=v1&to=3&to_trunk=v2` in the API. The difference's [review summary](/ayuda/revision): the box on the diff, `jh cambio resumen org/project v2@3 --desde v1@12`, `summary` in `compare_changes` or `…/compare/review-summary` with the same parameters.

### What a release is missing

The trunk's page (and `jh tronco ver`, `list_trunks` with `trunk` and `GET …/trunks/{name}`, in `last_release`) says which is the **latest published release** cut on it and how many changes have landed since without being released.

The trunk's page (Trunks, and its name) lists the `principal` changes it does not have, with a link to each to take it over. `jh tronco ver` and `list_trunks` with `trunk` also give what has already been taken and, in `jh`, the command to see what of `principal` it is missing. `jh cambios org/project --sin-llevar v1` lists the `@N` of `principal` that trunk `v1` does not have: those that landed after it was born and have not been taken to it (neither directly nor through another trunk, as from `v0.9` to `v1`) nor arrived from it. What a trunk later reverted counts as not having it. With `--etiqueta bug`, only the fixes. Through the API it is `…/changes?missing_in=v1` and through MCP, `list_changes` with `missing_in`. It looks at most at the 5,000 most recent changes.

Each one also says **what it touches**: the program, only tests or only documentation, to know which to look at before releasing a fix. The page counts how many touch the program and has a button to see only those; with `jh`, `--area program` (or `tests`, `docs`), and in the API and MCP, `area` in `list_changes`. It is decided by the file names (test folders and suffixes, Markdown, `LICENSE`, what is not code inside `docs/`) and when in doubt it is program. One not yet in the path index counts as program.

Related: [Trunk, @N, green and revert](/ayuda/tronco), [Review, approvals and proposals](/ayuda/revision), [API](/ayuda/api).

## Which release a change came out in

The page of an `@N` change says **Since** which published release includes it: the first one cut at that `@N` or later, or on a trunk born from it. In a release cut on a release trunk, what counts is what was there at the cut: what was taken to it after its birth goes in and what was reverted there before cutting does not. If that one is a pre-release, it also says since which it is stable. A release that already had the change reverted does not count. If none includes it yet, it says so.

## Is the fix already out?

Without opening the web: `jh cambio donde org/project @120`, the MCP `where_is_change` tool or `…/changes/120/releases` in the API say from which published release it is included, which release trunks have it and, to project members, in which environments it is.

You do not need to open the change. An issue closed by an `@N` of this project, and a proposal merged to the main trunk, say on the same page from which published release it is included. To project members they also say in which [environments](/ayuda/despliegues) it is.
