---
titulo: Working on your projects
resumen: What is done from the web and what you can already do from your machine.
grupo: Empezar
orden: 7
---

jighub doesn't store your projects' code: it reads it live from jig, its version control. You can change it from the web.

## From the web

- In a project, upload files or whole folders with "Upload files": they land in a single change with its reason.
- Open a file and press Edit, or create one. When you save, the change lands on the [trunk](/ayuda/tronco) as `@N` with the reason you write.
- [Create a project](/nuevo) or [bring the repository you already have](/nuevo) with its history.
- A `fixes #12` in the reason links the change to [issue](/ayuda/issues) 12.

## From your machine

{{maquina}}

## With an agent

Your agents can [connect to jighub](/ajustes/conectar) through MCP, or use the [API](/ayuda/api) with a [token](/ayuda/tokens). See [Agents and responsible people](/ayuda/agentes).

From the terminal, `{{terminal}} agente conectar` shows the commands for your client, with this installation's address already filled in.

Through MCP, when starting, the agent can ask for `my_work` (who it is and what it has pending) and `get_project` (what a project is, what it can do in it and how work is done there).
