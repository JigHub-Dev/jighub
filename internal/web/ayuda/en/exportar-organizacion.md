---
titulo: Taking an organization's data with you
resumen: Members, teams, access, rules and labels in one file, and how to take each project too.
grupo: Cuentas y permisos
orden: 42
---

Owners can download as JSON what belongs to the organization and not to a project.

## Downloading it

- **On the web:** in the organization, **General > Projects**, "Download the organization’s data". You are first asked to confirm it's you.
- **With jh:** `jh org exportar my-org` (`--en carpeta`, `--secciones miembros,equipos`). When approving the terminal (`jh entrar`), select "Download your organizations’ data".
- **API:** `GET /api/v1/orgs/{org}/export`, with a token that has `org.export`.
- **Agents:** the `export_organization` tool. Without sections it says how many rows each one has.

An agent can do it if its token has `org.export`, it works in the organization and the person who answers for it is an owner.

## What it includes

Organization details, members, its agents, teams (with their review assignment), the list of projects with their properties, who has what access to each one, custom roles, duties, the agent limit, whether token approval is required, the SSO group rules (group, role and team; nothing about the connection or its secrets), rules, settings for new projects, properties, issue types, labels, automatic references, domains, allowed networks, webhooks (only the destination server), collections, the announcement, the links, the presentation for members, interaction limits, blocked accounts with their reason and what was hidden or removed from the organization with its appeals, without names.

Each section includes at most 20,000 rows; what was cut is named in `recortado`.

## What it doesn't include

Email addresses, passwords, tokens, keys, secrets, full webhook addresses, billing and the audit log (download it from **Security > Audit log**, in the organization's settings).

The code, issues, proposals, wiki, discussions and releases go in each project's export: `jh proyecto exportar org/proyecto`, or in Settings > Storage & delete > Archive, transfer or delete, "Export the project".

To take them all at once: `jh org exportar-proyectos my-org --en carpeta`. It downloads one zip per project, one at a time; if it is cut off, run it again and it continues where it stopped. When approving the terminal, also select the permission to export projects.

## Moving it to another installation

It works both ways, from the cloud to your own installation and back.

1. On the source: `jh org exportar my-org --en mudanza` and `jh org exportar-proyectos my-org --en mudanza`.
   If you want the code history, request that project on the web with the box checked and leave the zip in the folder with the name
   `proyecto-my-org-<project>.zip`. Without it, the latest version of each project travels.
2. On the destination, create the organization on the web, sign in with `jh entrar <address>` and also sign in with `jig login` to
   upload the code.
3. `jh org importar mudanza my-org` says what it would do. With `--si` it does it.

It sets up the organization's page, properties, automatic references, teams, settings for new projects and the
announcement; and for each project, created as private, the code, the issues with their conversation, the wiki with its images, the discussions (with the author as text), the topics,
the properties and the sections. From each project's `ajustes.json` it also sets up proposal review, trunk settings, protected markers and automatic references: it never loosens or overwrites what is already in the destination, and what it doesn't set up it lists for you to do by hand. Projects that already exist aren't touched without `--completar`, which is used to continue an
import that was left halfway.

Releases are set up if the project's zip has the code history: each one at the `@N` here that holds the same thing, with its notes, attachments (their checksum is verified), the pre-release mark and, if it had been withdrawn, its reason. No webhooks or notifications go out, an existing one is not overwritten and a scheduled one is left as a draft. Publishing this way requires, besides being able to land changes, being able to change the project settings; without that they stay as drafts. Those of a release trunk and those that don't match the history are listed for you to do by hand.

Each team's review assignment is set only where there is none; if it already assigns differently there, it is left alone and you are told. It doesn't change who can review, approve or merge.

It doesn't recreate members or access (invite the people; with `--cuentas archivo`, one `origen=destino` line per person, it adds them to
their teams), webhooks, secrets, organization labels and types, custom roles, collections, domains,
or proposals: when it finishes it lists what is left to do by hand, and everything is still in the files you downloaded. The
issues come in as from the source installation, not signed with accounts here.
