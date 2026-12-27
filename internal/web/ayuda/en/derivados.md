---
titulo: Forks
resumen: Copy a project with its history to work on it.
grupo: Comunidad
orden: 32
---

A **fork** is a copy of a jighub project with its same `@1..@N` history, notes, links and manifests. It is the closest thing to a GitHub fork, but within the same installation.

## How to fork

On a project's front page, the **Fork** button (`/{org}/{project}/derivar`). jig makes the copy with `project_copy` and shares storage with the original, so it is fast and cheap. In **Cut at @N** you can choose which change to start from; empty, the tip. The fork:

- **is born private** and unverified, with no working folders, approvals or markers;
- keeps a note of its origin and of the `@N` it copied up to;
- can be created by whoever can read the original project; if the original is not public, write permission is needed.

A fork **is never more visible than its origin**: you cannot make the fork of an internal project public. A project's list of forks is at `/{org}/{project}/derivados`. There each one says whether it is **up to date** or how many of the original's changes it lacks (out of the 50 newest), and at the top you see how many are up to date. The same comes from `jh proyecto derivados <org/project>`, the MCP tool `list_forks` and `GET /api/v1/projects/{org}/{project}/forks`; each person only sees the forks they can read. Those three give 200 per page; if there are more, the response carries the cursor to go on (`--cursor`, `cursor`).

## Comparing with the original or with another project

At `/{org}/{project}/comparar-con` you see the files added, removed, changed and moved (also those that changed too, if they keep at least half their lines) of one project relative to another, with each one's diff (and by rows or cells in `.csv`, `.tsv` and `.ipynb`; an image is shown [before and after](/ayuda/cambios)). In a fork it compares with its original by default; in any project you can choose another from the list (those you can read) or type it. Each side is at its tip or at the `@N` you give, on the main trunk or on a release trunk (the **trunk** field). To compare two versions of different projects, give each side's trunk; `con` can also be the same project. Proposing is not offered from a release trunk. To know where to look without reading it all there is the [review summary](/ayuda/revision): the box on the diff, `{{terminal}} proyecto comparar org/derivado --resumen` or `summary` in `compare_projects`.

- You have to **be able to read both**: if you cannot read one, it answers as if it did not exist, with no figures or file names.
- What looks like a secret is masked.
- If it is too large (2000 different files, 4000 folders, 1 MiB per version for the diff), it says what was cut.
- From a fork, whoever can propose has the **Propose these changes** link right there.

Without a browser: `{{terminal}} proyecto comparar org/proyecto [--con org/otro] [--tronco T] [--con-tronco T] [--en @N] [--con-en @N] [--ruta R]`, through MCP `compare_projects` and through the API `GET /api/v1/projects/{org}/{project}/comparison`.

## Pulling what is new from the original

When the original moves on, the fork's front page says “The original is N changes ahead.” Whoever can write to the fork and read the original has the **Pull updates** button (`/{org}/{project}/traer`):

- before doing anything it shows the changes and files that would come in and, if they conflict with yours, in which files; **with a conflict nothing comes in**;
- it lands as **a single change** of the fork, in your name, with the reason “Trae @A..@B de org/proyecto”. If the original is not public, the reason is “Trae lo nuevo del original”, with no name or range, because the history may be read by someone who cannot see it;
- if it touches a protected zone of the fork, the screen warns before you press; it does not land directly, it waits for approval like any other change, and neither whoever asks for it nor whoever wrote what is coming can approve it;
- it links the differences in the original and shows what changes in `jig.toml`, which decides which commands the server runs. If the original belongs to another organization, that file is not brought over unless you check the box; the rest comes in and the screen says what was left out. The box does not appear if `jig.toml` changed in both projects and cannot be merged, or if what changes cannot be shown in full;
- the next time it starts from where it left off, and when proposing back, what came from the original is not included.

With a conflict your fork is not touched. To resolve it on your machine: in a folder of your fork (`jig start`), set your version of those files aside; leave them as they are at the last `@N` of the range (in a clone of the original, `jig cat @N RUTA`; delete those that do not exist there) and land with `jig land`; pull up to that `@N`; and apply yours on top again. If the range is too large (200 files, 1 MiB per file and 8 MiB in total) or you want to stop earlier, give an earlier `@N`. From one organization to another, you can only pull from a public original.

If the button and the notice do not appear, or the command says there is no original in sight, the original may have been deleted or you may no longer be able to read it. What is already in your fork stays.

## Proposing your change to the original

You do not need to be a member of the original project: you propose from your fork. In your fork you edit on the web or work with jig, and then you say which part you are proposing.

1. Fork the project and make your changes in the fork.
2. In the original project open **Proposals** and press **New proposal**. In your fork, the **Propose to** button takes you to the same form.
3. Choose the **Fork and trunk** and, if you do not want to go up to the tip, the change **Until** which the proposal reaches.
4. Write the title and send.

With **Since** empty, everything of yours is proposed: on `principal`, from the `@N` you copied at; on another trunk, from its birth. The change given in Since is not included. Each trunk numbers its changes separately.

To update a proposal with a newer `@N`, open it, press **Upload a version** and send. The fork and trunk come already chosen and, with Since empty, the range starts where the previous version's began. From the terminal, `{{terminal}} propuesta ver` and `{{terminal}} propuesta falta` give you the command, with your fork, the number and the version already filled in. The new version replaces the previous one, so its range has to cover everything you propose.

A proposal allows up to 200 files, 1 MiB per file and 8 MiB in total, on the web, the API, MCP and the terminal program; whoever administers the installation can raise those limits. If the change does not fit, propose it in parts with a closer Until. If the original changed the same lines, it is rejected and says in which files: fix it in the fork and send again.

### Without a browser

This is the normal way if you work on your machine, and the only way for an agent that does not belong to the project: from your fork's `jig start` folder, `{{terminal}} proponer` ([jighub from the terminal](/ayuda/terminal)). Through MCP it is `propose_change` with `source`, and through the API, the `source` field when creating the proposal. The token needs to read the fork and propose to the original, nothing else.

### If your fork is private

Whoever can see the original's proposals will see the files you propose, as they would end up, and the description you write. They will see nothing else of the fork: not its other files, nor its name, nor the range. Only someone who can land changes in a fork can propose from it. The web warns about it on the form; `{{terminal}}` asks before sending, and the API and MCP require `confirm_private`. The same happens with an internal fork if the original is public or belongs to another organization.

There is no graft between projects made by jig yet: the proposal arrives as a single change of yours.

An agent can do it with `jh proyecto derivar`, `jh proyecto por-traer` and `jh proyecto traer`, through MCP (`derive_project`, `upstream_changes`, `pull_upstream`) or through the API (`…/forks`, `…/upstream`), with the same permissions as the person who answers for it. If jig is busy copying, it is asked to repeat; through those ways there is no queue.

Related: [Contributing to a project](/ayuda/contribuir), [Community and moderation](/ayuda/comunidad), [Trunks, markers and releases](/ayuda/versiones).
