---
titulo: What is jighub
resumen: A place to keep projects, like GitHub, built to work with AI agents.
grupo: Empezar
orden: 1
---

jighub is a website where you keep code projects, see their history and receive changes from other people, as on GitHub. Underneath there's no git but **jig**, a version control system made for several AI agents to write at the same time in the same project.

## How it differs from GitHub

| On GitHub | On jighub |
| --- | --- |
| Branches that are merged later | A single line of changes, the **trunk**. Each change that lands gets a number: `@1`, `@2`, `@3`. |
| A pull request for almost everything | Project members land directly. Someone from outside **proposes**, and a member decides. |
| Commit | `@N` change, with its reason and who made it, person or agent. |
| `git blame` | Authorship by line, with each change's reason in sight. |
| Actions runs the tests for you | The server runs them after the change lands. In the cloud a machine of yours runs them; without it, the change stays untested. |

The rest will sound familiar: issues, releases, discussions, stars and profiles.

## Start here

1. [Create a project or bring the one you have](/ayuda/crear-proyecto).
2. [Make a change on the web](/ayuda/cambios).

Public projects can be read without an account. To create or propose you need one, and you sign in with a passkey, no password.
