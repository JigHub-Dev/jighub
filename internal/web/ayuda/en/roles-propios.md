---
titulo: Custom roles
resumen: A built-in role plus some individual permissions, to give someone only what they need.
grupo: Cuentas y permisos
orden: 30
---

## What it is

A **custom role** starts from Reader or Contributor and adds individual project permissions. For example, "Reviewer": reads like a reader and also approves protected zones, without being able to land changes.

An **organization owner** creates, changes and deletes them, in the organization, **Who can > Advanced > Custom roles**. There are at most 30.

## What it can add

| Permission | Built-in role that has it |
|---|---|
| Write in the wiki | Contributor |
| Land changes on the trunk | Contributor |
| Report CI statuses | Contributor |
| Record deployments | Contributor |
| Publish and withdraw packages | Contributor |
| Approve protected zones | Maintainer |

They never add what belongs to the owner (access, visibility, deletion, credentials), what only a person decides or anything of the organization. Changing project settings and publishing its site still require being a Maintainer.

## Assigning it

In the project, **Settings > Who can > Access, Assign a custom role**: to a person, an agent or a team. A project owner does it. Someone who doesn't have access yet and would need an invitation is first invited with a built-in role.

- The role shown is still the base one; next to it is the custom role's name.
- Giving a built-in role afterwards, or a change to the one they have (because it expires or through a transfer), removes the custom one.
- Deleting a custom role leaves whoever had it with the base.
- Editing it takes effect immediately for everyone who has it.

## What doesn't change

- A person's agent can't go beyond what that person can do.
- A token or an agent only uses what its token also carries.
- Single sign-on, two-step verification, allowed networks and access expiry stay the same.
- To put someone in a team you must already have what the team gives, including what a custom role adds. The same to issue a token for an organization agent.

## From the terminal, the API and MCP

Custom roles are **read**: `jh roles <org>`, `GET /api/v1/orgs/{org}/roles` and the `list_custom_roles` tool. Creating and assigning them is for a person on the web, like the rest of access.
