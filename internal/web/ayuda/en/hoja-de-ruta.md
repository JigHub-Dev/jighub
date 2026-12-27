---
titulo: Roadmap
resumen: Milestones over time, what's overdue and what went into each release, per project and per organization.
grupo: Conceptos de jig en la web
orden: 16
---

## Where it is

A project's is at `/{org}/{project}/hoja-de-ruta` (from Issues, or from Releases). An organization's is at `/orgs/{org}/hoja-de-ruta` (from its page). In a public project they're visible without an account. The organization's only gathers the projects you can read, without archived ones.

## What it shows

- **Overdue**: open milestones whose date has passed.
- **On trunk, not released** (only in a project's): how many changes have landed since the last published release and for which tasks.
- **For each month**: open milestones with a date, with their progress (closed issues over the total).
- **No date**: open milestones that don't have one.
- **Delivered**: by month, the published releases with their `@N`, how many changes and tasks they carry, and the milestones that were closed.

**At the current pace**: with what was closed in the last four weeks, when the milestone would have nothing open; "won't make it" if that's after its date. It's an estimate, not a promise.

When closing a milestone from its page you can move what's still open to another milestone, or leave it without one.

If a milestone has the same name as a published release (its tag or its title), it says "released as" and links to it.

Milestones are created in the [Milestones](/ayuda/issues) tab and releases in [Releases](/ayuda/versiones).

With issues turned off in a project, its roadmap carries only the releases.

## Limits

Per project, the last 12 releases (5 in an organization's) and the last 12 closed milestones; in an organization, 60 projects. When something is left out, the page says so.

## Without the web

- API: `GET /api/v1/projects/{org}/{project}/roadmap` and `GET /api/v1/orgs/{org}/roadmap`.
- MCP: `get_roadmap`, with `project` or with `org`.
- `jh`: `jh hoja-de-ruta org/project` or `jh hoja-de-ruta <org>`.
