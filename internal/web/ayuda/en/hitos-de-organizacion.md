---
titulo: An organization's milestones
resumen: The same milestone across several projects, seen and handled as one.
grupo: Conceptos de jig en la web
orden: 17
---

## Where it is

At `/orgs/{org}/hitos`, also from the organization's roadmap. Each person sees the milestones of the projects they can read; in public ones, without an account.

## What it shows

Milestones of the projects with the same name (ignoring case) show as one: the combined progress and, below, each one's. It's open while it is open in any of them. If they don't all have the same date, it says so.

## Creating and closing in several at once

If you can touch a project's milestones (being able to land changes in it), you can:

- create the same milestone in the projects you check;
- close it, reopen it or set its date in all the ones that have it.

What fails in a project (you don't have permission, there was already one with that title) is said and doesn't stop the others. Closing leaves the issues on their milestone; to move them to another, do it from each project's milestone.

Each milestone still belongs to its project: there's nothing to delete here.

## Without the web

- API: `GET` and `POST /api/v1/orgs/{org}/milestones`.
- MCP: `list_org_milestones` and `save_org_milestone`.
- `jh`: `jh hito-org lista <org>`, `jh hito-org crear <org> "v1" --proyectos web,api`, and `editar`, `cerrar`, `reabrir`.
