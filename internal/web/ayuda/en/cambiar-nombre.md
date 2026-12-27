---
titulo: Changing names
resumen: Change an organization's short name, your username or a project's address.
grupo: Cuentas y permisos
orden: 26
---

You can change three names. Only the address changes: permissions, history, issues and access stay as they were.

| What | Where | Who |
|---|---|---|
| An organization's short name | The organization, **Plan & deletion > Name** | An owner |
| Your username | **Settings > Account & data > Change username** | You |
| A project's address | **Project settings > Storage & delete > Archive, transfer or delete, Address** | An owner of the organization |

It requires your session on the web (not a token nor an agent) and typing the current name. Each thing can be changed **3 times every 30 days**.

## The old name

It stays reserved forever. Nobody can register it, or one that reads almost the same, and only its owner can go back to it. The old addresses lead to the new ones for whoever can see what is on the other side. To everyone else they respond as if they did not exist.

## What keeps working

- Links, bookmarks and badges already in place.
- Single sign-on and SCIM provisioning, with the address the provider already has.
- CI workflows that say `jighub_org` and `jighub_project` with the old names.
- `jig` folders and commands: a project keeps its name there.
- What was written with an old name: `@name` and `@organization/team` still notify, `CODEOWNERS` still suggests the same person and `organization/project#12` still links and closes. There is no need to rewrite anything.
- Saved searches and views with `autor:`, `asignado:` or `menciona:` and the old name: they find the same things.
- What landed in jig under your old name is still yours: you still cannot approve it or give it an ok.

## What to check

- The address of a published website changes and the old one stops working.
- Webhooks send the new name.
- An npm package's `package.json` must name the new project in `jighub.project`.
- Short-lived tokens issued with your old name stop being valid: the next renewal carries the new one.

## When you cannot

- **Organization or user:** there are packages published under that name, there is an unfinished migration, or the administration has something closed. The installation's organization does not change its name. A personal space changes with its account.
- **Project:** it is archived or in doubt with jig, it has generic packages published, there is an unfinished migration, or the administration has it closed.
- **Agents:** their name is what they sign with in jig and it does not change.

Every change is recorded in the audit log.
