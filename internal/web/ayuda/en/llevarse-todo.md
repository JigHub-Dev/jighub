---
titulo: Taking everything and leaving
resumen: The last day, step by step: what to download, what each file doesn't include, how to leave and what is lost.
grupo: Cuentas y permisos
orden: 40
---

Do the steps in this order. All downloads ask for your session, so they go before leaving or deleting your account. Deleting can't be undone.

## 1. Your things as a person

In [Your data](/ajustes/datos), **Download my data**: a JSON with your account, your agents, what you wrote (also in other people's projects), the list of your changes that landed with their reason, your published releases, the security reports you sent, your saved searches and collections, and the list of your projects.

It doesn't bring the content of the projects or the files you uploaded (only their name and size), or what other people wrote.

## 2. Each project

An owner of the project downloads it. Under **Settings > Storage & delete > Archive, transfer or delete**, "Export the project". Check "Include the code history" if you want to take the history in git. A zip is prepared and kept for 24 hours.

All of those in your space or in an organization of yours, at once:

```sh
jh org exportar-proyectos my-org --en moving-out
```

When approving the terminal, check the permission to export projects. If it's cut off, repeat the command and it continues where it left off. This command doesn't bring the code history.

The zip carries the current code, the issues, proposals, what was said about each change (reason, reviews and comments), discussions, releases with their attachments, the wiki with its history and suggestions, what was left in requests and their proofs (`dejado/` folder), the settings and the deployments. Its `LEEME.md` says what was trimmed.

Email addresses that someone typed by hand inside a comment, a review, a reason or a note come out as they are, because they're
the text of whoever wrote them. In the change log only the one in "Name <email>" signatures is removed.

A quarantined project isn't exported, and your things in it don't come out in "Download my data" either.

### The code history, to git

It comes in `historia.bundle` if you checked the box: `git clone -b main historia.bundle carpeta`. You can also get it from your computer, with jig and git installed:

```sh
jig login ADDRESS
jig --server ADDRESS --project PROJECT git export FOLDER
```

The zip's `LEEME.md` brings these commands with the address and name already filled in. If your installation doesn't open jig over the network, or jig refuses (private paths), whoever administers the server does it. It brings the main trunk: without the other trunks or tags.

### What the zip doesn't carry

| What | How to take it |
|---|---|
| Packages | `jh paquete bajar org/proyecto` |
| The code of another trunk (a cut version) | `jh proyecto descargar org/proyecto --tronco NOMBRE` |
| Secrets and variables | They never come out: note which ones you need and create them again where you go |
| Webhooks, members and access | With the organization's data (step 3), without full addresses or secrets |
| CI results, run files and analyses | Download them from each run if you want them |
| Security reports and advisories, and what analysis detected | They don't come out in the zip: copy them from **Security** if you need them |
| The published site | It comes from your code: build it again where you go |

## 3. Each organization you administer

[Taking an organization's data with you](/ayuda/exportar-organizacion): members, teams, access, rules and labels. It also tells how to set it up in another jighub installation with `jh org importar`.

These go separately, and it's best to download them before leaving: the audit log (from **Sign-in & security > Audit log**, as CSV or JSONL) and the invoices, if any (from **Plan & deletion > Plan and billing**, one by one).

## 4. Check before deleting

- Open each zip and look at its `LEEME.md`.
- Open the code history and check that the last change is there.
- If someone keeps working on the project, repeat the download at the end.

## 5. Leaving

- **For a project to go on without you:** [transfer it](/ayuda/traspasar), or give its organization another owner.
- **Leaving an organization or a project:** `jh organizacion salir my-org` and `jh proyecto dejar org/proyecto`, or on the web. It deletes nothing of what you did.
- **Deleting a project:** [Deleting a project](/ayuda/borrar-un-proyecto).
- **Deleting an organization:** [Deleting an organization](/ayuda/borrar-una-organizacion).
- **Deleting your account:** in [Your data](/ajustes/datos), "See what would happen" shows your things before doing anything. If your installation doesn't allow it yet, that screen tells you whom to write to.

## What happens when you delete the account

Your profile, name and email addresses, ways of signing in, sessions and tokens, agents, lists and preferences, and the projects only you administer, with everything inside them, are deleted.

What you wrote in other people's projects is kept, signed as "deleted account"; jig's history, with the name you signed with; the audit log and the backups.
