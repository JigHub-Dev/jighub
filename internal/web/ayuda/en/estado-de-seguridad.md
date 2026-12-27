---
titulo: Security status
resumen: On one screen, what's unattended in a project or in an organization's projects, and who sees each thing.
grupo: Conceptos de jig en la web
orden: 18
---

Security status gathers what other pages already show. You get there from [dependency alerts](/ayuda/dependencias): the **Security status** button on a project's and on an organization's.

## What it counts

- **Dependency alerts**: open ones, by severity. Dismissed ones and those already fixed aren't included. If the project's dependencies haven't been read yet, it says so instead of zero.
- **Security findings**: results marked as security in the latest [analysis](/ayuda/analisis) of each tool and category, not dismissed. If nobody sent any analysis it says so: zero would mean nothing.
- **Leaked keys**: unmarked [keys](/ayuda/claves-filtradas), and separately those from changes the project held. [Key scanning](/ayuda/claves-filtradas) is off by default: if it is, it says so.
- **Security policy**: whether there is a `SECURITY.md`, its own or inherited from the `perfil` project.

## Who sees what

The policy is seen by whoever can read the project. Alerts, findings and keys are seen by whoever can also land changes, as on their pages. For everyone else those rows don't appear, neither empty nor as zero.

The organization's one (`/orgs/ORG/seguridad-de-proyectos`) only brings unarchived projects where you can land changes. Nothing about the others appears or is counted. It isn't the [compliance summary](/ayuda/seguridad-de-organizacion), which is about accounts and access and belongs to owners.

## Downloading it

Both pages have **CSV** and **JSON**: one row per project, with the same rules about who sees what. In the CSV, what you can't see is left blank, not zero. The organization's one includes them all.

## From outside the web

From the [terminal](/ayuda/terminal), `{{terminal}} seguridad estado org/proyecto`, or with just the organization. Over the API, `GET /api/v1/projects/{org}/{project}/security-overview` and `GET /api/v1/orgs/{org}/security-overview`. In MCP, `security_overview`. A token or an agent needs `project.land` to see more than the policy; without it, `detail` comes out as `false`. For CSV: `?format=csv` in the API, `--csv` in the terminal and `csv` in MCP.
