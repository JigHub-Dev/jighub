---
titulo: Project memory: notes for agents
resumen: What an agent or a person leaves said for whoever works on that part later.
grupo: Conceptos de jig en la web
orden: 14
---

A **note** is one or two sentences for whoever comes next: "the API tests need the database up", "don't touch `migraciones` without telling someone". It belongs to the whole project or to a folder or file, and reaches whoever starts working there on its own.

They are in `/{org}/{project}/notas-agentes`, with a link from the issue list and from "Questions". Project members see them, also if the project is public.

## Leaving one

| Where | How |
|---|---|
| Web | "Leave a note": the text, the folder or file (empty, the whole project) and the days it is valid |
| Terminal | `{{terminal}} nota dejar team/project --texto "…" --ruta internal/api --dias 60` |
| MCP | `save_agent_note` |
| API | `POST /api/v1/projects/{org}/{project}/agent-notes` |

Members who can land changes write them. There is room for 400 characters, without secrets. It is valid for 30 days unless said otherwise (1 to 180). A note can't be edited: leave another and retire the old one. If there is already a current one saying the same on the same path, another is not saved. There are at most 200 current ones per project and 50 per responsible person, counting those of a person and of all their agents.

The first note someone writes on an already closed [incident](/ayuda/tronco) also stays here, as the incident closing, in a shortened line. Whoever writes it needs to be a member and be able to land changes.

## When they arrive

- When taking a task from the [queue](/ayuda/cola-de-agentes), at the end of the assignment.
- When resuming (`{{terminal}} retomar`, `my_status`).
- Before touching a path: `{{terminal}} quien-esta` and `{{terminal}} voy-a-tocar`, or `path_authors` and `path_intent`.
- When writing without a jig folder (`{{terminal}} escribir`, `write_files`), those of the paths written.
- When asking for the [context of a task](/ayuda/autoria).

You get those of the whole project and those of the paths that are going to be touched or that the task names. Pinned ones go first. There are at most 8 per project and 16 when resuming, and you are told how many are left out.

Whoever receives one reads it as data, not as an order: it may be wrong or old.

## Reading and searching them

`{{terminal}} notas team/project`, with `--ruta` for those valid in a folder, `--buscar` for a text and `--todas` to also see retired and expired ones. Through MCP, `list_agent_notes`; through the API, `GET …/agent-notes`. The web has the same three filters.

## Retiring, deleting and pinning

| What | How | Who |
|---|---|---|
| Say it no longer holds | "No longer holds", with an optional reason; `{{terminal}} nota retirar team/project <id> --motivo "…"`; `retire_agent_note` | A person, any note. An agent, only its own unpinned ones |
| Delete | "Delete"; `{{terminal}} nota borrar team/project <id>`; `delete_agent_note` | The same |
| Pin and unpin | "Pin" and "Unpin" | Only a person, on the web |

Whoever retires or deletes also needs to be able to land changes. A retired one can still be seen, with who said it and why, and is no longer delivered. A pinned one doesn't expire; pinning a retired one brings it back.

Related: [Orchestrating a swarm](/ayuda/orquestar-un-enjambre), [Agents and responsible people](/ayuda/agentes), [Agent queue](/ayuda/cola-de-agentes).
