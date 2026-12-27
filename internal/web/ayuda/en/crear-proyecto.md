---
titulo: Creating or bringing a project
resumen: Start an empty project, from a template or with the repository you already have.
grupo: Empezar
orden: 2
---

A project lives in an organization, and to create it you have to be a maintainer of it. Whoever creates it becomes its owner.

## A new one

1. Open [New project](/nuevo).
2. If **I'll upload a repository I already have** is checked, uncheck it: it's for bringing code. Choose the organization and type a name.
3. Leave **Private** if you don't want anyone else to read it.
4. Press **Create project**.

Without opening the web: `jh proyecto crear organizacion/nombre` creates it empty; with `--lenguaje go` (or `rust`, `node`, `python`) it starts with minimal code that builds and can be tested, and `--readme` or `--licencia mit` add only that. `create_project` in MCP and the API (`language`, `readme`, `license`) do the same. A project that starts with files doesn't accept uploading another repository's history into it.

To work in it, its jig commands appear in the project's "Getting started", and in the terminal with `jh proyecto primeros-pasos organizacion/nombre`.

## What your organization's projects start with

Whoever administers the organization chooses, in its **Settings > General > Advanced > New projects**, three things for projects created from then on:

- **The default visibility.** It's the one checked and the one that applies if no other is said. It never opens more than its source: from a template, at most the source's.
- **The issue labels.** One per line (name, color, description). They replace the built-in ones in new projects. If a template or a migration brings one with the same name, theirs wins.
- **The sections turned off** (issues, wiki, discussions). Projects are born without them and whoever administers each one can turn them on in **Settings > General > Advanced > Sections**. A template can turn more off, never on.

Existing projects don't change.

## If you delete the project in jig

Each jighub project is tied to a specific jig project, not to its name. Its issues, reviews and `@N` talk about that one's code.

For example: you have "tienda", you delete it in jig and create another "tienda". It has the same name, but it's another project, with another history. So as not to mix them up, jighub:

- leaves the project private, visible only to its owners;
- stops writing to jig and pauses pushing to git;
- warns the installation's administrators.

It deletes nothing. What follows depends on what you want:

- **Work with the new "tienda":** create a new project in jighub.
- **Go back to the original,** if you recover it in jig, for instance from a backup: jighub recognizes it by itself. You resume the push to git.
- **Keep only the original's conversations:** unlink the project from jig. It keeps its issues and access, and it can only be linked again with the original.

## If you already have the code

The server doesn't download repositories from elsewhere: you upload the code from your computer, with its history. Open [New project](/nuevo), leave **I'll upload a repository I already have** checked and on creating it the commands appear.

To also bring issues, labels, releases and pull requests, use [Migrate from GitHub](/migrar/github) after uploading the code: it goes into a project that already exists. There are also [GitLab](/migrar/gitlab), [Gitea or Forgejo](/migrar/gitea) (the installation's address is always typed, `https` only; if it's under a subpath, include it: `https://empresa.com/gitea`) and [Bitbucket Cloud](/migrar/bitbucket), from which only pull requests come. With the releases of GitHub, GitLab, Gitea and Forgejo the attached files come too (from GitLab, those uploaded to the project itself; the other links stay in the release notes), which count against your storage (up to 256 MiB per file and 1 GiB per release); what doesn't fit is stated in the migration notes, and repeating it brings what's missing. Images and files uploaded there that are linked from issues, closed pull requests and release notes are also copied. Before deleting the old repository, look at "What still points to the source" on the migration page: it says which addresses would stop opening, where they are and why. More in [From GitHub to jighub](/ayuda/de-github-a-jighub).

The same can be requested without opening the web, for a public repository: `jh migrar org/proyecto github owner/repo`, the MCP tool `migrate_project` or `POST /api/v1/projects/{org}/{project}/migrations`, and follow it with `jh migracion ver org/proyecto ultima`. It's requested by a person who can change the project's settings. Discussions and private repositories, which ask for a token from the source, are migrated from the web.

## Copying settings to other projects

With several projects, you can set them all like one. In the organization's project list, **Copy one project's settings to others**:

1. Choose the source project.
2. Check what to copy: issue labels, sections on and off, automatic references, property values, caps on open items and claiming tasks, discussion categories, open milestones, proposal review rules, automations and swarm settings (agent queue, questions and stall alerts). The caps, claiming tasks and the swarm ones are only copied by a person.
3. Check the target projects (up to 30 at a time) and press **Preview changes**.
4. Review the list and press **Apply**. If a section that a target had off is going to be turned on, you're warned separately and the button says so.

Nothing is removed from the target: what's missing is added and what has the same name is set as in the source (a label's color, a reference's address, a property's value). The sections end up as in the source; turning one off doesn't delete what was written.

Everything else only adds:

- Discussion categories and open milestones: the ones missing by name. Milestones arrive without their issues and without the date if it has passed.
- Review rules: they only tighten (require approval, more approvals, resolved conversations) and set what the target doesn't have configured. What only a person changes isn't copied to an agent.
- Automations: the enabled ones that don't assign people, in the name of whoever copies and with their permissions.

Issue types belong to the organization: they already apply to all its projects. Secrets, tokens, webhooks, members, permissions, visibility and protected zones aren't copied.

You need to administer each target project and be able to read the source one (administer it, to copy its references, review rules and automations; be a member, for the swarm ones). For milestones you also need to be able to merge changes in the target. An archived project isn't changed. If one fails, the others continue.

## Uploading files from your computer

In an already created project, open **Code** and press **Upload files**. Choose the files, review the list and save them: they land together as a single change.

`jig.toml` (the file that says which commands test the project), folders that are regenerated (`node_modules`, `target`, `dist`, `.venv`), git's and jig's, and system junk are not uploaded. The page says how many files fit and how big each one can be.

If it won't let you upload, nothing goes in and the page names each file:

- **Keys and passwords**, only if the project's `jig.toml` has `[scan]` rules that stop them (`.env` and its variants, `*.pem`, `*.key`, `*.p12`, `*.pfx`, `*.keystore`, `id_rsa`, `id_ed25519`, `id_ecdsa`, `.npmrc`, `.netrc`, `.pgpass`, `.aws/credentials`): they don't go in. Remove them; to say which variables are needed, upload an `.env.example` without values.
- **Looks like a secret**, also with `[scan]` rules (by its name, or because it carries a key with a known shape: the page says on which line, never the value): remove it, or check that you want to upload it if it really isn't one. What goes into the history isn't erased.
- **Too big** or **too many**: upload them in several goes. A large binary is better as a [release attachment](/ayuda/versiones).
- **Already exists**: check that you want to replace it.
- **Someone changed it** while you were preparing the upload: the list is reviewed again; see what changed and upload again.
