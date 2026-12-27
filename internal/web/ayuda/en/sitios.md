---
titulo: Project website
resumen: Publish a trunk folder as a static site, with a preview of any change.
grupo: Conceptos de jig en la web
orden: 17
solo: sitios
---

A project can publish a folder of its trunk as a website: documentation, an already built demo, a landing page. jighub serves the files **as they are**. It builds nothing and runs nothing from your project, so whatever you want to see has to be on the trunk.

## Turning it on

Sites come turned off. Whoever installs jighub turns them on by giving them a separate domain with `JIGHUB_SITES_DOMAIN`; if you are seeing this page, they are already on.

In the project, **Settings > General > Site** (the website settings). It requires the settings permission (whoever maintains the project). An agent can do it too, through the API, MCP or `jh`, if its token has the publishing permission (`project.visibility`), it maintains the project and so does whoever answers for it.

- **Trunk folder**: for example `docs/sitio`. Empty, the root is published.
- **When it’s published**: only on green (the last change that passed the tests) or on every change that lands. With verification off there is no green, so use the second.

The address appears on the same screen. It is a domain different from jighub's, with one name per project.

## What is served

- `index.html` when a folder is requested, and the published root's `404.html` when something is not there.
- Each file's type comes from its extension.
- Files starting with a dot (except `.well-known`) and symbolic links are not served.
- Up to 25 MiB per file, with a cap on requests and traffic per site and per address.

## Previewing a change

Type the number of an `@N` on the same screen and open the folder as it was then, at its own address.

## Who sees it

Whoever can see the project. If the project is public, anyone. Otherwise you have to sign in to jighub: opening the site checks your session and, on each visit, that you can still see it. If you sign out or lose access, the site stops opening.

## Turning it off

**Turn off site**, on the same screen. The installation's administration can also turn a site off, for example if it deceives visitors; while it does not allow it, it cannot be turned on again. The administrator does this at `/admin/sitios`, with `jh instalacion sitios apagar org/project --motivo "…"` (and `permitir`) or through `/api/v1/instance/sites`; an agent can list and turn off (`instance_sites`, `disable_instance_site`), but allowing it again is not in MCP. A project hidden by moderation or suspended is not served either.

## Through the API

`GET`, `PUT` (turn on or change) and `DELETE` (turn off) on `/api/v1/projects/{org}/{project}/site`, with a token that has the publishing permission (`project.visibility`) to turn on, change or turn off; for reading, the settings one is also enough. With `jh`: `jh sitio ver`, `jh sitio encender` (`--carpeta`, `--publicar verde|tronco`) and `jh sitio apagar`. Through MCP: `get_site`, `set_site` and `disable_site`. In `jh entrar` with a code, the settings permission has to be checked when approving.

Related: [Trunk, @N, green and reverts](/ayuda/tronco), [Accounts, roles and permissions](/ayuda/permisos).
