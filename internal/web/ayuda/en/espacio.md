---
titulo: Storage
resumen: What takes up space, how to see it by project and how to free it.
grupo: Conceptos de jig en la web
orden: 20
---

## Where you see it

- **Your account**: [Settings > Your work > Storage](/ajustes/espacio) lists what each project and each release takes up, largest first, and where to free it.
- **A project**: in Settings > Storage & delete > Storage (`/{org}/{project}/ajustes/espacio`), broken down by class. It is for whoever administers it. The same comes from `{{terminal}} espacio ver org/proyecto`, the `project_space` tool of `/mcp` and `GET /api/v1/projects/{org}/{project}/space`.

## What counts

| Class | What it is |
|---|---|
| Code and history | Includes what was deleted: the history keeps it. |
| Uploads that haven't landed yet | A rejected change can take up space until the next cleanup. |
| Releases | Attachments, downloadables and notes. |
| Packages | Files, README and metadata. |
| Run files and logs | What [tasks](/ayuda/tareas) left behind. |
| Proposal content | Content from outside is paid for by whoever proposed it. |
| Images and files in issues | Paid for by whoever uploads or imports them. |
| Cover and wiki | The cover image and the wiki's images. |
| CI checks and analysis | The statuses received, their history and the saved [analysis reports](/ayuda/analisis). |
| Conversation | Comments, issues, incident notes and [what agents left](/ayuda/lo-que-te-dejo) in requests. |

## The limit

If the installation sets a limit, it is per owner and not per project. On the base plans, your personal space and the organizations you created add up against the same one. A paid organization, or one with a limit set by hand, has its own. If there is no limit, the page says so.

At 80 % and 95 % the owner gets a notification.

## Freeing space

Deleting files from the code doesn't free space. These do:

- removing release attachments and withdrawing package versions;
- deleting the copy of your closed or merged proposals, in [Settings > Your work > Storage](/ajustes/espacio) (the conversation and history stay);
- deleting old task runs, in the project settings.

For runs you choose the age (30 days if you don't say otherwise, 0 to 365) and whether to delete them entirely or only their files. Finished ones are included, up to 500 at a time, oldest first. A person who administers the project does it and it can't be undone.

First you can see how much it would free: `{{terminal}} espacio proponer org/proyecto --dias 60` (with `--solo-archivos` if you want to keep the logs), `project_space_cleanup` or `GET …/space/cleanup`. They delete nothing.

## If you administer the installation

An account's own limit is raised in `/admin/cuentas`. Viewing it, and returning the account to the installation's limit, can also be done with
`jh instalacion cuentas topes <user>` (to remove their own: `jh instalacion cuentas topes quitar <user> espacio|agentes`) or the MCP tools `instance_account_limits` and
`reset_instance_account_limit`. Raising it can't be done that way: it would be loosening a limit.

Related: [Tasks](/ayuda/tareas), [Releases](/ayuda/versiones), [Packages](/ayuda/paquetes).
