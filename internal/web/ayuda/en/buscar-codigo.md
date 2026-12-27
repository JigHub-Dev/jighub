---
titulo: Search code across all your projects
resumen: A text or a regular expression in the code of every project you can see, also to find out who uses a function from another project.
grupo: Conceptos de jig en la web
orden: 19
---

In **Search, Code** (`/buscar/codigo`) you search for exact text or a regular expression in the code of every project you can see. You need to be signed in. Regular expressions only work where the installation has them turned on.

It helps, for example, to find out who uses a function from another project: type its name and select "Whole word". It compares text, not types: two functions with the same name show up together.

## What you can type

The same as in a project's search (text, "exact phrase", RE2 regular expression, `ruta:`, `-ruta:`, `archivo:`, `-archivo:`, `lenguaje:`, `-lenguaje:`, `agente:` and `-agente:`) and also:

- `org:acme` searches only the projects of that organization.
- `proyecto:acme/web` (or `org:acme proyecto:web`) searches in that project.

Next to each file you see the last change that touched it: who, which `@N` and its reason. If a project's history hasn't been fully read yet, `agente:` can't check everything and the page says so ("not fully checked").

## What is searched and how far

It costs the same as a normal search, spread across the projects, so it doesn't always reach everything. When it doesn't, the page says so.

- In each project the latest `@N` that has a search index is searched, which may be a little behind the tip. The `@N` shows next to the project name. A project without an index appears under "Not checked".
- Up to 50 projects are searched at a time, ordered by organization and name. "Continue with the next projects" goes on.
- Each project shows up to 5 files; "See everything in this project" opens the full search there. Searching a single one (`proyecto:`) shows 30, and through the API, MCP and `jh` you ask for the next ones (`skip`, `--saltar`). If you only care where, `files_only` (MCP) or `--solo-archivos` (`jh`) leave out the lines.
- In total, up to 1,000 lines, 10 seconds of searching (and 12 counting reading the file lists), within your quota of 30 seconds per minute.
- As in each project, binaries, minified content, files over 1 MiB and, without `ruta:`, generated code and dependencies are left out.
- Main trunk only. Another trunk is searched one project at a time: `proyecto:acme/web tronco:v1` searches the tip of `v1` (on the web it opens the project search).

A project you can't see is neither searched nor counted.

## Being told about what's new

After searching, **Notify me if something new appears** saves the search; in a project search it stays limited to that project (`proyecto:`). When a matching line that wasn't there appears in a project you can read, it reaches you in "Notifications", and your email according to your settings. What is already there doesn't notify. Searches are checked every few minutes, on the `@N` that has an index. If more than 1,000 lines match in a project, it doesn't notify for that one: narrow the search. Up to 20; remove them in [Saved searches](/ajustes/busquedas). Through the API: `GET` and `POST /api/v1/user/saved-searches`, `DELETE …/{id}`; with `jh`: `busquedas`, `busqueda guardar` and `busqueda quitar`.

## How it changes over time

In [Saved searches](/ajustes/busquedas), **History** says how many lines and files match in each project along its `@N`, with a drawing, a table and **Download CSV**. It helps you follow a migration or the TODOs that are left.

- The first count of each project and every change are recorded, from the time the search is saved. The whole history is not recalculated.
- In a search limited to one project (`proyecto:`), **Count earlier changes** counts up to 8 spread from the `@N` you give (without it, the last 200). It takes a few minutes.
- With a **goal** (0 to get rid of something), the page says whether it was met, and you get a notification when a project's matches go up, also if a line that was there before comes back.
- A "≥" means "at least that many": there were 1,000 or more, or files without an index.
- Only you see it, and only for the projects you can read at that moment. It is kept for a year, up to 200 points per project.

Through the API: `GET /api/v1/user/saved-searches/{id}/evolution` (`?format=csv`), `PUT …/goal` and `POST …/sample`. With `jh`: `{{terminal}} busqueda evolucion`, `{{terminal}} busqueda meta` and `{{terminal}} busqueda muestra`. Through MCP: `search_evolution`, `set_search_goal` and `sample_search_history`. They belong to a person's account: they aren't available with an agent token.

## Through the API

`GET /api/v1/search/code?q=…` with a token. It returns only projects the token can read. See [API](/ayuda/api).

To search a specific change of a project, with `proyecto:` in the query add `ref=@35` or a marker (`ref=verde`); with `jh`, `jh buscar "texto proyecto:acme/web" --cambio @35`; through MCP, `ref` in `search_code`. An old `@N` is indexed when you ask for it: if there wasn't time, it says so and you repeat in a few seconds.

## On another trunk

In the "You are viewing trunk…" notice, **Search text on this trunk** searches its tip; a number (`@3`) goes in "At". Through the API and MCP, `ref=v1@3` or `ref=v1@tip`; with `jh`, `--cambio v1@tip`. `agente:` and `-agente:` work (with a limit of 10,000 changes back). Definitions and the last change of each file only show on the main trunk. **Notify me if something new appears here** works too: it saves the search with `tronco:v1`, which goes with `proyecto:` and without `agente:`.

## For agents (MCP)

The [MCP](/ayuda/agentes) tool `search_code` does the same search. It only looks at the projects the agent's token reaches, even if the person who answers for it sees more, and says what it didn't check.

A project that doesn't have a search index yet appears among those not checked, and its index is requested: repeat the search in a moment.

## What it is written in

The project's front page breaks down the bytes by language. For a folder, or from outside the web: `jh lenguajes org/project --ruta internal`, the MCP tool `project_languages` or `GET /api/v1/projects/{org}/{project}/languages?path=`.

If the breakdown doesn't reflect the project, correct it in the root `.gitattributes`, with the same attributes as GitHub and GitLab:

```
externo/**    linguist-vendored
*.gen.go      linguist-generated
docs/**       linguist-documentation
*.h           linguist-language=C++
*.md          linguist-detectable
```

What is already left out by default (`vendor`, `node_modules`, `dist`, binaries and lockfiles) is not counted again. A line that won't work shows up in `jh revisar-config`.

## Narrowing down

A `@N` or the name of a marker goes in "At": `verde` searches the last thing that passed the tests.

`contiene:texto` keeps only matches in files that also contain that text, and `-contiene:texto` those in files that don't: `func Manejar -contiene:rls.WithOrg`. They aren't case sensitive; with spaces, use quotes.

`symbol:Name`, on its own, in a project search takes you to the [symbols](/ayuda/simbolos) page: where it is defined and who uses it. From a folder, "More" and "Search in this folder" opens the search with its `ruta:` filter set. Below the results header are the languages and folders that have matches, with how many files each: pressing one adds its filter to the search. If not all the lines of a file are shown, "Search only this file" brings them.

## Linking and downloading

In a project search, "Permanent link to this search" pins it to the change that was searched: whoever opens it sees the same even if the trunk has moved on. "Download CSV" (signed in) downloads the matches, one per row, with recognized keys masked; up to 5000 rows and 10 downloads per minute.

## Definitions

If what you searched for is a program name (a function, a type), "Defined in" appears above the matches, with the file and line. It comes from the symbol index: in a newly arrived project it may take a while to appear.

## Files by name

When searching for text inside a project, the files named like what you typed appear above the matches. To go straight to one, the `t` key.

Across all projects: in `/buscar/codigo`, select **File names only** (`jh buscar "Dockerfile" --nombres`, `find_files` without `project` or `GET /api/v1/search/files?q=…`). Each project shows 10; with `proyecto:`, up to 100.

Without opening the web: `jh buscar-archivos org/project "server lenguaje:go"`, the MCP tool `find_files` or `GET /api/v1/projects/{org}/{project}/files?q=…`. The words have to be in the path; with `*` or `?` they are a pattern (`*_test.go`) and `ruta:`, `-ruta:`, `archivo:` and `lenguaje:` work.

With filters only, it is the listing of a tree: `jh buscar-archivos org/project "ruta:internal/**"` gives everything underneath, in path order, and `--despues` continues (in the API and MCP, `after`).

`archivo:server.go` is that file, by name or by the end of its path (`archivo:web/server.go`); with `*` it is a pattern (`-archivo:*_test.go`). `-lenguaje:` leaves out a language and `-agente:` what an agent touched last.

## TODO and FIXME

`…/por-hacer` (linked from a project's search) lists the lines of `principal` (or of the trunk you are looking at, with `?tronco=v1`) that contain `TODO` or `FIXME`, with the `@N`, the agent and the person who wrote each one, and "Open issue" with the link to the line already filled in. You can narrow by folder and by marker, and look at an earlier `@N`. It is computed when you ask: up to 500 lines, 40 per page, and it costs as much as a search. From the terminal, `jh por-hacer org/proyecto`; an agent, with `code_todos`; through the API, `GET /api/v1/projects/{org}/{project}/todos`. Those of another trunk also come with `--tronco v1` in `jh`, or `trunk` in MCP and the API.
