---
titulo: Deleting a project
resumen: Delete it right away or schedule it for 7 days from now, and how to cancel.
grupo: Cuentas y permisos
orden: 43
---

Deleting a project is decided by an owner of the organization, and it has to be a person. It's under **Settings > Storage & delete > Archive, transfer or delete**, **Delete**.

## First: take it with you

Under **Settings > Storage & delete > Archive, transfer or delete**, **Export the project** builds a zip with the whole project. Download it before deleting: saved exports go away with the project. An archived project, also one waiting to be deleted, can be exported. Package files are downloaded separately with `jh paquete bajar org/proyecto`.

## Requiring the grace period in an organization

An owner can turn it on in the organization, **Plan & deletion > Advanced > Deletion grace period**, "Required grace period when deleting projects". From then on its projects aren't deleted right away, only scheduled.

## Right away

You lose the code with its history and everything jighub keeps about the project. It can't be undone from jighub.

## Scheduled, with 7 days to change your mind

Under **Scheduled deletion**, type the project name. The project is archived (read-only), the header says when it will be deleted and the organization's owners get an email. It's deleted after 7 days.

It's canceled like this, and the project stays as it was:

- **On the web:** "Cancel the deletion" on the same page. Reopening or transferring it also cancels it.
- **With jh:** `jh proyecto borrado org/proyecto` says whether there's one; `jh proyecto cancelar-borrado org/proyecto` cancels it.
- **API:** `GET` and `DELETE /api/v1/projects/{org}/{project}/deletion`.
- **Agents:** the `scheduled_deletion` tool.

Canceling asks for the same as archiving (`project.archive`). Scheduling can only be done on the web.

In the **Projects** list it's marked "Will be deleted on…". Owners get another email when it's deleted (with the date until which there's a backup) or if in the end it isn't. When the period ends, jighub checks again that whoever asked for it can still delete; if not, it isn't deleted. If the server was down or a backup was restored, the period starts over.
