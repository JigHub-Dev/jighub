---
titulo: Everything you can do with code
resumen: A list for finding each code feature: where it is on the web, with which terminal command and with which MCP tool.
grupo: Conceptos de jig en la web
orden: 11
---

Each row says where it is on the web, the [terminal](/ayuda/terminal) command and the [MCP](/ayuda/agentes) tool. `{{terminal}} ayuda <command>` gives each command's options. On the web, paths go after `/{org}/{project}`. If you are an agent, the order in which to use all this is in [Code for agents](/ayuda/codigo-para-agentes).

## Finding

| To | On the web | Terminal | MCP |
|---|---|---|---|
| Go to a file by its name | Key `t` | `{{terminal}} buscar-archivos` | `find_files` |
| [Search for a text in the code](/ayuda/buscar-codigo) | **Search**, and across all projects `/buscar/codigo` | `{{terminal}} buscar` | `search_code` |
| [Definition, uses and outline](/ayuda/simbolos) | Press a name, or `/simbolos` | `{{terminal}} simbolo`, `simbolos`, `esquema` | `find_symbol`, `search_symbols`, `file_outline` |
| [In which project a name is defined](/ayuda/simbolos) | `/buscar/simbolos` | `{{terminal}} buscar-simbolos` | `search_symbols` without `project` |
| [Who calls a function and what it calls](/ayuda/simbolos) | **Callers and calls** in the name's panel, **Calls** in the outline and in `/simbolos` | `{{terminal}} llamadas` | `symbol_calls` |
| [Read only one function](/ayuda/simbolos) | | `{{terminal}} leer … --simbolo` | `read_symbol` |
| [Go to the package or module from an import](/ayuda/simbolos) | Press the import's path | `{{terminal}} esquema` | `file_outline` |
| [The definition or uses in another project](/ayuda/simbolos) | The name's panel | `{{terminal}} definicion`, `usos` | `external_definition`, `symbol_uses` |
| [See how a search goes over time](/ayuda/buscar-codigo) (people) | [Saved searches](/ajustes/busquedas), **History** | `{{terminal}} busqueda evolucion`, `busqueda meta`, `busqueda muestra` | `search_evolution`, `set_search_goal`, `sample_search_history` |
| [Search the reasons of changes](/ayuda/buscar-cambios) | **Trunk**, and across all `/buscar/cambios` | `{{terminal}} buscar-cambios` | `search_changes` |
| TODO and FIXME with who wrote them | `/por-hacer` | `{{terminal}} por-hacer` | `code_todos` |

If a link's path is no longer there, the page says what became of it (where it moved, which `@N` deleted it or when it was created, and which files have a similar name) and takes you to its last version. The API, `{{terminal}} archivo ver` and `read_file` say it in the error message, and the API also in `error.details`.

From a diff and from history you get to the file: a file deleted in a diff links its last version; the history of a folder or of the project leads to the code at each `@N`; that of a folder or a name that moved links the history under the new name; and a file seen at an old `@N` links the current one and what changed since then.

As you scroll through a code file, the first line of the function or type you are reading stays at the top; press it to go back to its beginning.

## Understanding

| To | On the web | Terminal | MCP |
|---|---|---|---|
| [Who wrote each line and why](/ayuda/autoria) | A file's column | `{{terminal}} autoria` | `line_authors` |
| [Which changes some lines went through](/ayuda/autoria) | **Line history** | `{{terminal}} lineas` | `line_history` |
| [When a text appeared or disappeared](/ayuda/autoria) | **History**, **Search for a text** | `{{terminal}} quien-puso` | `text_history` |
| [The history of a file or folder](/ayuda/autoria) | `/historia/{path}` | `{{terminal}} cambios --ruta` | `list_changes` |
| What a file was called before | Its history follows renames | `{{terminal}} archivo nombres` | `former_names` |
| [What changed underneath since an `@N`](/ayuda/agentes) | **What changed since @N** in a history, `/debajo`; an open proposal warns on its own | `{{terminal}} cambios --desde`, `vigilar`, `puedo-entrar --desde` | `changes_since`, `can_land` (`since`) |
| [Deleted files](/ayuda/autoria) | `/borrados` | `{{terminal}} borrados` | `deleted_files` |
| [What usually changes along with a file](/ayuda/autoria) | Its history | `{{terminal}} cambia-con` | `related_files` |
| [Weight and largest files](/ayuda/autoria) | `/peso` | `{{terminal}} peso` | `code_size` |
| [What changes most](/ayuda/autoria) | `/mas-cambiados` | `{{terminal}} mas-cambiados` | `hot_files` |
| [Conversations about some lines](/ayuda/simbolos) | Under the file | `{{terminal}} quien-habla` | `line_mentions` |
| [Why a file, some lines or a function are this way](/ayuda/simbolos) (the sources) | There is no screen | `{{terminal}} por-que` | `why_code` |
| [Project languages](/ayuda/buscar-codigo) | The front page | `{{terminal}} lenguajes` | `project_languages` |
| [What to read before a task](/ayuda/autoria) | There is no screen | `{{terminal}} contexto` | `task_context` |
| [The tests that go with some files](/ayuda/autoria) | There is no screen | `{{terminal}} pruebas-de` | `related_tests` |
| [Several reads in one call](/ayuda/autoria) | There is no screen | `{{terminal}} lote` | `read_many` |
| [Notify you if a folder, a file, a function or some lines change](/ayuda/cambios) (people) | **Notify me if it changes** in a history, `/avisos-de-ruta` | `{{terminal}} vigilar rutas`, `vigilar codigo` | `watch_code` (functions and lines) |
| [See and remove everything you follow](/ayuda/cambios) (people) | `/avisos/vigilados`, outside the project | `{{terminal}} vigilar mios` | `my_code_watches` |
| [Show some lines in a conversation](/ayuda/simbolos) | Press its number and copy the **Permalink** | None | None |

## Comparing and changing

| To | On the web | Terminal | MCP |
|---|---|---|---|
| Download the code without cloning, with its SHA-256 sum | **Download** menu | `{{terminal}} proyecto descargar` | None |
| Download a file or folder at an `@N` | **Download** when viewing the file or folder | `{{terminal}} archivo bajar` | None |
| Read a link you were sent | **Permalink**, or the page address | `{{terminal}} leer` | `read_link` |
| Give a person the link to something | The page address | `{{terminal}} abrir` | `web_link` |
| Follow on your machine what you are looking at | **Copy as** on a file, **More** on a folder | The command you copy | None |
| Compare two `@N` | `/comparar/@40..@52` | `{{terminal}} comparar` | `compare_changes` |
| [Compare two projects or a fork](/ayuda/derivados) | `/comparar-con` | `{{terminal}} proyecto comparar` | `compare_projects` |
| [Put a file or folder back as it was](/ayuda/cambios) | **History**, **Restore** | `{{terminal}} restaurar` | `restore_file` |
| [Edit, move, duplicate, delete and the execute permission](/ayuda/cambios) | **Edit**, **Change several**, **Rename or move**, **Duplicate**, **Execute permission**, **Delete** | `{{terminal}} escribir`, `archivo cambiar`, `archivo mover`, `archivo duplicar`, `archivo ejecutable`, `archivo eliminar` | `write_files`, `move_files` |
| [Who uses it outside before you break it](/ayuda/simbolos) | The `@N` page and the proposal | `{{terminal}} afectados` | `change_impact` |
| [Who else is on a path](/ayuda/autoria) | The path's history | `{{terminal}} quien-esta`, `voy-a-tocar` | `path_authors`, `path_intent` |
| [Find and replace in a project](/ayuda/reemplazar), seeing the diff first | **Search**, **Find and replace** | `{{terminal}} reemplazar` | `replace_text` |
| [Replace across several projects](/ayuda/reemplazar), one proposal per project | **Across projects**, and its state in `/orgs/{org}/reemplazos` | `{{terminal}} reemplazar varios`, `reemplazar lotes`, `reemplazar lote` | `replace_in_projects`, `replace_batches` |

## Reviewing a difference

| To | On the web | Terminal | MCP |
|---|---|---|---|
| [Summary per file: touched definitions and risks](/ayuda/cambios) | **Summary** box | `{{terminal}} cambio resumen`, `propuesta resumen`, `proyecto comparar --resumen` | `get_review`, `compare_changes`, `compare_projects` (`summary`) |
| [Hide what only changed in whitespace](/ayuda/cambios) | **Hide whitespace** | `--sin-espacios` in `cambio ver --diff`, `comparar` and `propuesta diff` | `ignore_space` in `get_review` and `compare_changes` |
| [Changed words and code that only moved](/ayuda/cambios) | Marked on their own in the diff | None | None |
| [Jump between changes and unresolved comments](/ayuda/atajos) | `n` and `p`, `h` and `H` | None | None |
| [Filter files, by folders and the delicate first](/ayuda/cambios) | **Filter files**, **By folders**, **Delicate first** | None | None |
| [Comment on a line or the whole file](/ayuda/cambios) | The line number, or **Comment on the whole file** | `{{terminal}} cambio comentar`, `propuesta comentar` | `comment`, `review_proposal` |

## Reviewing the project

| To | On the web | Terminal | MCP |
|---|---|---|---|
| [Card to start working](/ayuda/revision) | **About**, on the front page | `{{terminal}} ficha` | `project_card` |
| [Who reviews a path and whether CODEOWNERS is valid](/ayuda/revision) | When viewing the file | `{{terminal}} quien-revisa`, `codeowners` | `path_owners`, `check_codeowners` |
| [What in the configuration will not work](/ayuda/revision) | When viewing that file | `{{terminal}} revisar-config` | `check_config` |
| [Broken documentation links](/ayuda/revision) | There is no screen | `{{terminal}} revisar-enlaces` | `check_doc_links` |
| [Documentation left behind](/ayuda/revision) | There is no screen | `{{terminal}} docs-atrasadas` | `stale_docs` |
| [Dependencies and known vulnerabilities](/ayuda/dependencias) | **Security**, **Dependencies** | `{{terminal}} dependencias` | `dependencies` |
| [Packages, with version, manifest and license](/ayuda/dependencias) | **Dependencies** | `{{terminal}} dependencias paquetes` | `dependencies` (`list`) |
| [What a change changes in the dependencies](/ayuda/dependencias) | A proposal's **Dependencies** panel, **Dependency changes** on an `@N` | `{{terminal}} dependencias revisar` | `dependencies` (`proposal`, `change`) |
| [SBOM of the trunk, of an `@N` or of a release](/ayuda/dependencias) | **SBOM SPDX**, **SBOM CycloneDX** | `{{terminal}} dependencias sbom` | `dependencies` (`sbom`) |
| [Who depends on this project](/ayuda/dependencias) | **Who depends on this** | `{{terminal}} dependencias dependientes` | `dependencies` (`dependents`) |
| [In which of the organization's projects a package is](/ayuda/dependencias) | **Where a package is used**, `/orgs/{org}/dependencias/uso` | `{{terminal}} dependencias uso` | `dependencies` (`package`) |
| [Map of who uses whom in the organization](/ayuda/dependencias) | **Map across projects**, `/orgs/{org}/dependencias/mapa` | `{{terminal}} dependencias mapa` | `dependencies` (`map`) |
| [Security status](/ayuda/estado-de-seguridad), also in CSV and JSON | **Security status** (`/seguridad`), and `/orgs/{org}/seguridad-de-proyectos` | `{{terminal}} seguridad estado` | `security_overview` |
| [Test results in JUnit XML](/ayuda/analisis) | **Tests** on the `@N` and on the proposal | `{{terminal}} analisis junit`, `analisis pruebas` | `upload_analysis` (`junit`), `test_results` |
| [Flaky and slowest tests](/ayuda/analisis) from those results | At the end of `/analisis` | `{{terminal}} analisis inestables`, `analisis lentas` | `test_results` (`view`) |
| [Analysis results, coverage and thresholds](/ayuda/analisis) | `/analisis` | `{{terminal}} analisis resultados`, `analisis umbrales` | `analysis_results`, `set_analysis_threshold` |
| [Coverage, proposals and green badges](/ayuda/analisis) (publishing them is a person's job) | **Settings**, **Badges published by hand** | `{{terminal}} proyecto insignia estado`, `publicar`, `retirar` | `published_badges`, `retire_badge` |
| [Send out notices only for some paths](/ayuda/webhooks) | **Settings > Automation > Webhooks**, **Paths** field | `{{terminal}} webhook crear --rutas` | `create_webhook` (`paths`) |

## Seeing files in their shape

Notebooks, tables, maps, 3D parts, diagrams, API descriptions, audio and video are shown as what they are: [Notebooks, tables, maps and PDF](/ayuda/tipos-de-archivo). A notebook can be [edited by cells](/ayuda/cambios). A Git LFS pointer is shown as such, with the weight of the file that is missing: [how to add its content](/ayuda/traer-repositorio).

## For agents

Reading requires a token that can read the project; writing, also proposing or landing changes. `read_file` reads several files or only some ranges (`paths`), delivers a PNG, JPEG, GIF or WebP of up to 3 MB as an image (up to 4 per call; also with `proposal`), and `{{terminal}} archivo ver org/proyecto ruta:12-30` does the same. What has already been read need not be repeated: `unchanged_since` in `read_file` and `--si-cambio-desde @N` in `archivo ver` answer briefly if the file did not change. In the API, every read carries an `ETag` and answers `304` with `If-None-Match`, always after checking permission. Heavy queries (searches, symbols, diffs, line history, dependencies, replacements) run a few at a time per account: without room they answer `429` with `Retry-After`; wait and repeat. To make an MCP client load fewer tools, ask only for the sets you use: `{{terminal}} mcp --conjuntos codigo,verificacion` (dependencies, analysis, test results and security status are in `verificacion`; replacing, in `codigo`). What has no command is called with `{{terminal}} api`.
