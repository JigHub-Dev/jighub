---
titulo: Searching the reasons of changes
resumen: Find a change by what its reason says, who made it or when it landed, in one project or in all those you can see.
grupo: Conceptos de jig en la web
orden: 19
---

Each `@N` lands with its **reason**: the sentence that says why. Searching there helps you know whether something was already done, in which change it was removed or what an agent did last week.

- In a project: the box on the **Trunk** tab.
- In all those you can see: **Search, Changes** (`/buscar/cambios`). You need to be signed in.

## What you can type

| You type | It finds the changes |
|---|---|
| `blame cache` | that say both words |
| `"cache of blame"` | that say that phrase |
| `-wip` | that don't say it |
| `agente:ana`, `-agente:ana` | by that agent, or by the others |
| `persona:ana`, `-persona:ana` | with that person behind them (the one jig puts on the change, also when their agent made it), or without them |
| `task:index` | whose task contains that |
| `type:revert` | reverts (also `type:land` and `type:import`) |
| `desde:2026-12-01` `hasta:2026-12-07` | that landed on those days, inclusive (UTC time) |
| `antes:@120` | before `@120` |

Words are searched in the reason, the task and the long notes, ignoring case and accents; if one is only in the notes, the result says so. Filters alone also search: `agente:ana desde:2026-12-01`. To search for something that starts with a hyphen, put it in quotes: `"--notes"`.

Across projects you can also use `org:acme` and `proyecto:acme/web`, and `antes:@N` requires `proyecto:`, because each project has its own `@N`. `ruta:carpeta` (or a file, without wildcards) keeps the changes that touched something there. In Trunk you can also use `etiqueta:`, and the path is typed in its own field.

## What is searched and how far

- Only the main trunk. Of the long notes the first 16 KiB are searched, with recognized keys covered, and those of a change that just landed take a couple of minutes. The content of changes is not searched: for that there is [code search](/ayuda/buscar-codigo) and each file's history.
- In Trunk, each page looks at up to 20,000 changes; "Older changes" continues.
- Across projects, the last 20,000 changes of each one, up to 10 results per project (50 if you ask for one with `proyecto:`), 50 projects at a time and 5 seconds. When it doesn't reach everything, the page says so. It counts against your search quota.
- A project whose history jighub hasn't read yet appears under "Not searched"; opening its Trunk reads it.

A project you can't see is neither searched nor counted.

## Over the API and for agents

`GET /api/v1/search/changes?q=…` with a token, and the `search_changes` [MCP](/ayuda/agentes) tool. They only reach the projects the token can read. See [API](/ayuda/api).

What was said while reviewing a change (its comments and description) isn't in the reason: search it with `GET /api/v1/search/change-comments?q=…`. `search_changes` and `jh buscar-cambios` add it at the end when the query is words, with `org:` or `proyecto:`.
