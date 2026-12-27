---
titulo: Project wiki
resumen: Markdown pages for what does not go with the code, with their history and the reason for each change.
grupo: Conceptos de jig en la web
orden: 17
---

Each project has a **wiki** for what does not go with the code: how it is operated, decisions, guides. It is edited from the web, without knowing how to use jig.

Its pages are read on the project's front page, in the row above the README, next to the documents in `docs/`. Those that do not fit are under **More**, and there **All wiki pages** opens the index. **New page** is in the same row.

The default order is: README, pinned pages (below, **Pinning pages**), the `docs/` files and the rest of the pages. To set another one, write `docs/orden.txt` in the project, with a `docs/` path or a page address per line.

Use the wiki for what changes without touching the code (how it is operated, agreements, guides); what describes the code and must change with it goes in the project's `docs/` folder, and what still has to be discussed among several, in a discussion.

## Who reads it and who edits it

Whoever can read the project reads it: pages, history, images and search. Whoever has the contributor role or higher edits it. The project's maintainer can leave editing only to maintainers, at the bottom of the index. Without a browser: `jh wiki ajustes <project> --solo-mantenedores si|no`, the `set_wiki_editors` tool or `PUT …/wiki/settings`; an agent can close it, not open it. In an archived project it is read-only. Without archiving it, in Settings > General > Advanced > Sections you can leave only the wiki read-only (`jh proyecto editar <project> --wiki lectura`) or turn it off (`--wiki no`); nothing is deleted.

## Writing

The text is Markdown. Another page is linked with `[[Title]]` or `[[Title|text shown]]`. If the page does not exist, the link shows in red and leads to creating it.

A page with three or more sections (`#`, `##`, `###`) shows **On this page**, an index that jumps to each one. The same index, with each section's anchor, comes out in the API (`headings` when reading the page), in `wiki_read` and in `jh pagina ver`.

A page's address comes from its title. If you change the title, the old address keeps working.

The other pages keep writing the previous name. To change it, under **What links here** press **Update links**: each page that uses it gets a new version. What is inside code blocks is not touched. It is `jh pagina actualizar-enlaces team/project pagina`, `wiki_update_links` through MCP and `POST …/wiki/pages/{page}/relink` through the API. Links to a page hidden by moderation are not updated.

Images are uploaded under **Images** (PNG, JPEG, WebP or GIF, up to 4 MB). Each has a line to paste into the page.

If another person saved while you were editing, nothing is saved: you see the difference between what is there and your text, and you decide.

From the terminal, `jh pagina imagen subir team/project foto.png` uploads one and says what to write in the page, and `jh pagina imagenes` lists them; `jh pagina imagen bajar team/project <id> --a foto.png` downloads one to look at it. Through MCP they are `wiki_upload_image` and `wiki_images`; with `id`, `wiki_images` delivers the image so the agent sees it (through the API, `GET …/wiki/images/{id}`).

A line that is only `[[_TOC_]]` or `[TOC]` comes out as the index of the page's headings.

## Suggesting a change

Whoever can read the wiki but cannot edit it (someone from outside or an agent) can **suggest** a change to a page or a new page, if the project allows it. It is off: a person who maintains turns it on, at the bottom of the index, under **Suggestions**. It is turned off in the same place and from then on no new suggestions come in.

On the page, **Suggest a change** (or **Suggest a page** in the index) opens the editor. Nothing is published when you send it. The maintainer gets a notification inside jighub, without email, sees the difference and **accepts** it (it becomes a new version, signed by whoever suggested it) or **rejects** it with a reason. If the page changed in the meantime, the difference is against what is there now and has to be confirmed.

Each suggestion is seen only by its author and by the maintainers. Its author can withdraw it, and that really deletes its text; they can also delete that of a rejected one. If the page is hidden or deleted, its text stops being visible.

The usual blocks, interaction limits and writing rate apply. Also, each account with no role in the project (counting its agents) has at most 5 open, fewer if the project sets a lower proposal cap, and with a role, 20. A bothersome suggestion can be reported from its screen.

From the terminal: `{{terminal}} pagina sugerir`, `{{terminal}} pagina sugerencias`, `{{terminal}} pagina sugerencia` (with `aceptar`, `rechazar` and `retirar`) and `{{terminal}} wiki ajustes --sugerencias si`. Through the API, `…/wiki/suggestions`; through MCP, `wiki_suggest`, `wiki_suggestions` and `wiki_suggestion_resolve`. An agent suggests with `project.comment` and can never do more than the person who answers for it; it does not turn suggestions on or delete the text of one.

## Your own menu and footer

If there is a page titled `Sidebar`, the others show it at the top as the **Wiki menu**: put there the links it is browsed by (`[[Title]]`). One titled `Footer` comes out below each page. `sidebar` and `footer` also work, the names they arrive with from other wikis. They are pages like the others: they are edited, have history and are deleted the same way.

## The wiki brought over when migrating

When migrating from GitHub, GitLab, Gitea or Forgejo, the Markdown pages and the images (PNG, JPEG, WebP or GIF) that are inside the wiki itself and that some page shows arrive, with the same limits as an upload. Images from other sites are not downloaded: the page keeps pointing at them. `[[text|Page]]` links are rewritten like the ones here, `[[Page|text]]`; what is in code blocks is not touched. The migration summary says which files did not get in and why (SVGs are not accepted). At most 300 images or 100 MiB are brought over.

When migrating from GitLab, Gitea or Forgejo, the other files uploaded there that pages link (PDF, zip…) are also copied, as in issues: up to 25 MB each and 30 per page. They are downloaded, not opened, and they count towards the storage and the wiki's image cap (500 or 200 MiB). If the migration was cut off, bringing it again completes the pages that are still as they came; those edited here are not touched.

## Searching

The index box searches titles and text, ignoring case and accents. With several words, the pages that have all of them show, in any order; an exact phrase goes in quotes: `"copia de seguridad"`. Those that match in the title come first, up to 50. The search of all of jighub reads wikis the same way.

From the terminal it is `jh paginas team/project --buscar "copia seguridad"`; through MCP, `wiki_search`, and through the API, `GET …/wiki/search?q=`. In the wikis of all your projects at once: `jh buscar-wiki "copia seguridad"`, `wiki_search` without `project` or `GET /api/v1/search/wiki?q=`.

## Broken links

In the index, **Broken links** says which pages link to something that does not exist: a page nobody wrote or that was deleted, an image that is no longer there, a mistyped path, such as `Guia.md` instead of `guia`, or a section after `#` that the target page does not have. When it knows which page was meant, it says so. It does not check links to other sites.

From the terminal it is `jh pagina rotos team/project`; through MCP, `wiki_broken_links`, and through the API, `GET …/wiki/broken-links`.

## Pages left behind

A page that names files of the project can go stale when they change. `jh docs-atrasadas team/project`, the `stale_docs` tool or `GET /api/v1/projects/{org}/{project}/stale-docs` say which ones name files changed, moved or deleted after they were saved, and the same with the repository's `.md` files. More in [Review](/ayuda/revision).

## History

Each save keeps who, when and, if you wrote it, why. Under **History** you can:

- **See what changed** in each save, against the previous one.
- **Compare with current** an old version.
- **Compare** any two, with the dropdowns at the top.
- Open a version and **go back to it**: it is saved as a new version.

From the terminal, `jh pagina comparar team/project guia` shows what the last version changed, and with `--de 2 --a 5` it compares two (`jh pagina historia` gives the numbers). Through MCP it is `wiki_compare`, and through the API, `GET …/wiki/pages/{address}/compare?from=2&to=5`.

To see what was touched across the whole wiki, **Recent changes**, in the index: the latest saves with who, why and a link to what each changed. It is `jh pagina cambios`, `wiki_changes` through MCP and `GET …/wiki/changes` through the API. In a public project, those saves also come out in the `/{org}/{project}/wiki.atom` feed, to follow with a feed reader.

Of a long page you can read and change a single section: `jh pagina ver team/project pagina --apartado Instalar --a apartado.md` and `jh pagina editar team/project pagina --version V --apartado Instalar --texto-de apartado.md`; through MCP, `section` in `wiki_read` and `wiki_write`, and through the API, `?section=` when reading and `section` when editing. The section runs from its heading (with `#`) to the next one of its level; when changing it, if the new text has no heading, the one there stays.

To change a piece of a long page without resending it, `jh pagina editar team/project pagina --version V --buscar "texto viejo" --por "texto nuevo"`; through MCP, `edits` in `wiki_write` (`[{old, new, all}]`), and through the API, `edits` when editing. The searched text has to appear only once (unless with `--todas` or `all`); if any change does not fit, none is saved.

To note something at the end of a page without resending it whole, `jh pagina editar team/project pagina --version V --anadir "texto"`; through MCP, `append` in `wiki_write`, and through the API, `append` when editing.

Before renaming or deleting a page, **What links here** says which ones lead to it. It is `jh pagina enlazan`, `wiki_backlinks` through MCP and `GET …/wiki/pages/{page}/backlinks` through the API.

## Deleting and restoring

A page is deleted from **Edit**, at the bottom, with **Delete page**. It stops being visible, but its text is kept.

To recover it, go into **Deleted**, in the wiki index, open **Restore** on the page and confirm. It comes back with its history; if another page took its address in the meantime, it comes back with a suffix on its own.

It is restored by the account that deleted it or by the maintainer, as long as they can edit the wiki. A page hidden by moderation, only by whoever moderates. In an archived project nothing is restored.

## If something that should not was saved

The wiki is not stored in jig: what is deleted can really be deleted. To remove a secret or a piece of personal data:

1. Edit the page, remove the text and save.
2. Under **History**, go into **permanently delete the versions that have it** and delete them. If the version is someone else's, or the page was written by several people, a second person who maintains the project is needed.

Deleting a whole page removes it from the wiki; its text stays in **Settings > Storage & delete > Advanced > Deleted text** until a maintainer deletes it there (if another person wrote it or several wrote the page, with a second one who also maintains). An image is really deleted by whoever uploaded it, while they can edit the wiki, or by a maintainer. A person always does it: an agent uploads images, but does not delete them, not even its own.

If it was a secret, change it: someone may have read it.

## Folders

A title `guias / Instalar` (the slash, with a space on each side) puts the page in the index's “guias” folder; `guias / red / DNS`, in a subfolder. You do not need to create the folder: it exists while some page names it. To take a page out or put it in, change its title (its old address keeps leading to it). Only one folder: `jh paginas team/project --carpeta guias`, `folder` in `wiki_search` and `GET …/wiki/pages?folder=guias`.

## Pinning pages

The project's maintainer can **Pin** up to 10 pages in the index: they show at the top, in the order they were pinned, whatever folder they are in. **Unpin** puts them back in their place. Also with `jh pagina fijar team/project <page>` and `jh pagina soltar`, `wiki_pin` through MCP, and `PUT` or `DELETE …/wiki/pages/{page}/pin` through the API.

## Bringing a wiki

In the index, **Import** accepts a zip of up to 16 MiB with Markdown pages (`.md`) and their images: the one downloaded from here, or the folder of a GitHub wiki. GitHub's is a separate repository: clone it (`git clone https://github.com/owner/repo.wiki.git`) and compress the folder, or give the folder to `jh pagina importar team/project repo.wiki`. Through MCP it is `wiki_import`, and through the API, `POST …/wiki/import` with the zip as the body.

- From a zip downloaded here, the files that are not images (PDF, zip…) that some page links also come in, with their name: up to 25 MiB each, they count towards the same caps as images and are downloaded, not opened. From another zip they do not come in.
- The file name becomes the title (`Primeros-Pasos.md` is “Primeros Pasos”) and the folder goes in front: `guias / Instalar`.
- Links between pages (`[[text|Page]]`, `[x](Otra-Pagina)`) become the addresses here.
- PNG, JPEG, WebP or GIF images that some page shows come in, re-encoded. The rest does not come in, and the result says what.
- A page that already exists is not touched.

## Taking it with you

Whoever can read the wiki downloads all of it with **Download zip**, in its index (`jh pagina descargar team/project`, `wiki_export` through MCP or `GET …/wiki/zip` through the API): each page as `address.md` and the images and other files at the same path the pages use, so links keep working. Pages go as they are now, without their history; what is hidden by moderation does not go. Each page's history goes in the export of the whole project, which its owner requests (`jh proyecto exportar org/proyecto`, `wiki/historial/` folder).

## Limits

A page measures up to 256 KiB and each project has up to 500 pages and 500 images (200 MiB). Text and images count towards the storage and rate of the project's owner, like the rest. There are no comments on pages.
