---
titulo: Moving around the code
resumen: Press a name to go to its definition, see where it is used and why it changed, and search symbols.
grupo: Conceptos de jig en la web
orden: 18
---

jighub reads the functions, methods, types and constants of a project's code and links them. It understands **Go, TypeScript, JavaScript, Python and Rust**, and in less detail Ruby, C, C#, C++, Java, Kotlin, Swift, PHP, shell and templ. Usages and definitions **in other projects** are looked at for all except shell; `.templ` files count as Go.

## Pressing a name

On a file's page and in the **Files** tab of a change, names that have a definition in the project can be pressed. A panel opens with:

- **The definition**, or the **candidates** if there are several with that name. jighub compares names and doesn't choose for you: it shows them all. First go those in the same file, then what that file imports by name, those in its folder and the modules it imports.
- **The method of that value**: when you press `Buscar` in `repo.Buscar()`, if the file says what type `repo` is, the definitions of that type go first. They show as "by the type of repo" when the type is written (in Go, or `self` and `this` inside their class) and as "possible" when it is only inferred. With several chained calls (`a.b.Buscar()`, `f().Buscar()`) nothing is inferred.
- **Why it changed last**: the most recent `@N` that wrote one of its lines, who and with what reason. If it only deleted lines, it doesn't count. When it can't be known, the file's last change is shown and it says so.
- **Where it is used**: the lines where the whole word appears, outside comments and strings, with each file's last change.

With the keyboard: select a line (focus on its number, or the arrows inside a diff) and press `.` to see its names. `Esc` closes the panel.

## Outline and search

- A file's **Symbols** button lists its functions and types; type to filter.
- `/{org}/{project}/simbolos` searches by name in the whole project, at any `@N`. On a release trunk, `?tronco=v1`: the first time it reads its code and may take a few seconds; if something is still to be read, the page says so. In the palette (`Ctrl+K` or `⌘K`), `#nombre`.
- Don't know which project it is in? [`/buscar/simbolos`](/buscar/simbolos) searches the name in **all the projects you can read**, also public ones you aren't in (also `symbol:Name` in Search code). Public ones you only read because they are public don't go in: they are counted and searched within each one. In the terminal, `{{terminal}} buscar-simbolos Nombre`; an agent, `search_symbols` without `project`; in the API, `GET /api/v1/search/symbols?q=`.

## Who calls it and what it calls

For a function or a method, jighub gives **one level** of its call hierarchy within the project: the definitions that call it, or the ones it calls, with the lines. To keep going up or down you ask again about one of them. On the web, **Callers and calls** in the name's panel, or **Calls** in the outline and in `/simbolos`; each entry unfolds to continue. In the terminal, `{{terminal}} llamadas team/project Abrir` (who calls it) and `--a-que`; an agent, with `symbol_calls`. If there are several definitions with that name, you choose with `--ruta` and `--linea`; `--cambio @N` and `--tronco v1` look at another point of the code.

Each entry is **certain** or **possible**, and the possible one says why. There is no compiler: it looks at imports, the package in Go and the value's type when it is visible in the file. A method called on a value of unknown type, an interface, something inherited, two definitions with the same name or a half-built index leave it "possible". What is certainly something else doesn't show. In JavaScript and TypeScript, what is imported through an alias from your `tsconfig.json` or `jsconfig.json` counts like a relative path: in calls and, with several definitions of a name, to put first the one the file imports.

It doesn't show who passes the function as a value without calling it (usages work for that), what is called by reflection or by its name in a text, nor, in Python, JavaScript and others, decorators without parentheses. Usages from other projects go separately.

Up to 40 files that name the function are looked at and up to 60 entries come out, with 5 lines of each; if something is left unlooked at or there wasn't time, it says the list isn't complete.

## Reading just one function

`{{terminal}} leer team/project src/a.go --simbolo Abrir` (or `Server.Abrir`, with `--numeros`), `read_symbol` for an agent or `…/symbols/source?path=&name=` in the API return only that definition with the comment preceding it and its lines: it spends much less than reading the file. With several of the same name up to 5 come out (narrow with `Tipo.` or with the line), and what goes over 64 KiB is cut and it says so; a file over 1 MiB isn't read by name.

Unlike reading the file, the keys jighub recognizes come out covered (`••••••`), without changing the number of lines: if you are going to edit those lines, don't copy the mark.

## Going to the package or module

In a file's view, the path written in an import that brings something **from the same project** can be pressed and leads to its folder or file. The **Symbols** panel gathers them under "Imports from this project". It understands Go and templ (through the nearest `go.mod`), in JavaScript and TypeScript relative paths and the aliases of your `tsconfig.json` or `jsconfig.json` (`paths` and `baseUrl`, like `@/componentes/Boton`), Python modules, `import` in Java and Kotlin, `#include` in C and C++, `mod` and `use crate::` in Rust, `require` in Ruby and PHP and the modules of `Sources/` in Swift. What isn't in the project (libraries, other projects) stays as text; in the Files tab of a change and in proposals it isn't linked either. In the terminal, `{{terminal}} esquema`; an agent, with `file_outline`.

## Going to the definition in another project

Signed in, the names a file **imports from elsewhere** can also be pressed (Go, TypeScript, JavaScript, Python, Rust, Java, Kotlin, C#, Ruby, PHP, C, C++ and Swift), even if they aren't defined in the project. The panel looks for their definition in the projects you can see and shows it with its signature, its last change and what you have to import. From there, **Uses in other projects** returns who uses it, including the file you came from.

- **Certain**: the file imports the module that publishes that name, its project declares the dependency and only one project within your reach publishes it.
- **Likely**: something is missing, and it says what. If two projects publish the same module, both show as possible.

It looks at the tip of each project, not the version that is actually compiled. Projects you can't see don't appear or count. The language's own libraries and dependencies that aren't in jighub have nowhere to lead. It costs the same as a text search, and only when you press an imported name.

## Who uses it from other projects

Signed in, each definition in the panel and on the symbols page has **Uses in other projects** (Go, TypeScript, JavaScript, Python, Rust, Java, Kotlin, C#, Ruby, PHP, C, C++ and Swift). Before changing or removing something public, look there for who depends on it. Only projects you can see are looked at: the others don't appear or count.

jighub compiles nothing: it reads the manifests (`go.mod`, `package.json`, `Cargo.toml`, `pyproject.toml`, `requirements.txt`, `pom.xml`, `build.gradle`, `.csproj`, `Gemfile`, `.gemspec`, `composer.json`, `vcpkg.json`, `conanfile`, `CMakeLists.txt`, `Package.swift`) and the imports. Each file comes out as:

- **Certain**: the project declares the dependency and the file imports the module that publishes that name.
- **Likely**: something is missing, and it says what. For example, it is a method (without types it isn't known on which value it is called), there is no declared dependency, another subpath or `*` is imported.

The same name with no import of the package doesn't show. If something can't be imported from outside (not exported, `package main`, no `pub`), the page says so. For what isn't analyzed, or to just find the text, there is [code search across all projects](/ayuda/buscar-codigo).

In several languages an import brings a whole package or header, so certainty asks for something more: in **C#** and **Swift**, that it is the only foreign namespace or module the file imports, or that it writes it qualified; in **Ruby**, a `require` of the gem or a module with its name; in **C and C++**, including the header by a path with a folder (if it arrives through another header, the project's or one of yours, it is "possible"). In **Java** and **Kotlin**, the import with the full name.

Some usage may be missing: the default export of a JavaScript module imported under another name, a method on a value received without importing its package, what a package re-exports under another name and files not yet indexed. At most 40 files with that name per project and 50 projects per batch are looked at, and it costs the same as a text search.

## Notifications to those affected

When a proposal is opened by someone who can merge changes in their project, jighub looks for who uses in other projects what it removes or changes. Whoever maintains each one gets a notification in **Notifications** (and in the digests), one per proposal and project. You have to be able to read both projects. It is turned off in notification settings, or with "Muted" on the project. It is informative: it doesn't block the merge, and it only looks at what whoever proposes can read.

## Who is affected outside

On a change's (`@N`) page and on an open proposal, **Who uses it outside** answers "who do I break?". It compares each code file before and after and takes the public definitions **removed**, **moved**, with **another signature** or **changed inside**, and shows which of the projects you can see import them, with their lines. The rules for **certain** and **possible** are those of usages.

What is only added doesn't show: nobody uses it yet. Moving a function within its file, or to another of the same Go package, doesn't count. Nothing is compiled: a change "inside" may break nothing. At most 30 files and 8 definitions per change are looked at; if something is left out, the page says so.

Also, when a proposal is left open, whoever maintains a project that uses something that changes gets a summary notification (if whoever proposes can land changes in their project, and only whoever can read both sees it). It is turned off in [your notification settings](/ajustes/avisos) or with `{{terminal}} avisos ajustar --afectados no`.

## Quoting lines

**Copy content**, on a UTF-8 text file of up to 1 MiB, copies all of it without selecting lines.

Tabs take what the project's `.editorconfig` says, and 4 columns if it says nothing. With `?ts=8` (from 1 to 8) at the end of the address, you decide.

In a file's view, press a line number (`Shift` for a range). **Permalink**, **Copy lines**, **Open issue** and, with discussions on, **Open discussion** appear; the last two carry the link already written.

## Who talks about this code

Below a text file appear the **open** issues, proposals and discussions that link any of its lines, and the **unresolved** comments made on the diff of a change that already landed, with where they are today (even if the file changed since the link was written). With lines selected, those that touch them are marked. Links to `…/archivo/…#L…` are looked for: what talks about the code without linking it doesn't show.

In the terminal, `jh quien-habla org/proyecto ruta --lineas 12-30`; an agent, with `line_mentions`; through the API, `GET /api/v1/projects/{org}/{project}/line-mentions?path=…&lines=12-30`.

A permanent link to lines pasted on its own in an issue, a comment, a proposal or the wiki shows those lines below, up to 30. Each person sees what their permissions allow: whoever can't read the project sees only the link. The code isn't copied into the text nor appears in emails, notifications or the API, and recognized keys come out covered. A link without `@N` isn't quoted, because its content changes. If you paste it on its own in an issue, a comment, a proposal, a discussion or the wiki, saving puts the `@N` of that moment on it.

If the file was renamed, those that cite it by its previous name also show, while those lines are still in it.

## For agents and programs

In the API: `…/symbols/calls?name=` (with `direction=callees`), `…/symbols/source?path=&name=`, `…/symbols?q=`, `…/symbols/definition?name=` (with `path` and `line` for a value's method) and `…/symbols/outline?path=`; with `trunk=v1` they look at a release trunk (MCP `trunk`, `{{terminal}} simbolos|simbolo|esquema --tronco v1`). In the [MCP server](/ayuda/api), the `find_symbol` and `file_outline` tools say where each thing is and why it changed without reading whole files; `symbol_calls` gives who calls a function or what it calls (`{{terminal}} llamadas`), and `read_symbol`, only its text (`{{terminal}} leer … --simbolo`). Usages from other projects are `GET /api/v1/search/uses?project=&name=&path=`, the `symbol_uses` tool and `{{terminal}} usos ORG/PROYECTO NOMBRE`; they only reach what the token reaches. The definition in another project of an imported name is `GET /api/v1/search/definition?project=&path=&name=&line=`, the `external_definition` tool and, in the [terminal program](/ayuda/terminal), `{{terminal}} definicion ORG/PROYECTO ARCHIVO NOMBRE`. Those affected by a change are `GET /api/v1/search/impact?project=&change=` (or `&proposal=`), the `change_impact` tool and `{{terminal}} afectados ORG/PROYECTO --cambio @N`. On an open proposal, the "Affected outside" panel of "Summary" looks when you press the button, without leaving the page; viewing it from the terminal it is added with `{{terminal}} propuesta ver ORG/PROYECTO N --afectados`, and in MCP with `impact` in `get_review`.

## What isn't there

- The index catches up in the background, and only with what changes in each `@N`. If it is still missing files, the page says so.
- Files over 1 MiB, minified, binary, dependency and compiled files aren't indexed. A file with very many symbols is indexed in part, and a very large project has a limit: in both cases it says how many are left out.
- Within the project, imports and the value's type only order the candidates. The type is inferred from the file you are looking at: inheritance and types declared in other files aren't followed, and in the Files tab of a change it isn't looked at. It doesn't follow libraries that aren't in jighub and it doesn't rename.
- In proposals, names can't be pressed yet. On a release trunk there is a symbols page (`/simbolos?tronco=v1`) and, signed in, they can be pressed in the file view; in its diffs, no.
- Without an account, in a public project, these queries wait in the same queue as text search.

Related: [Code, history and line-by-line authorship](/ayuda/autoria), [API](/ayuda/api), [Keyboard shortcuts](/ayuda/atajos).
