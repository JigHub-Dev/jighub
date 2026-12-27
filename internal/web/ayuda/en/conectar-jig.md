---
titulo: Connect jig to this installation
resumen: How you work with the jig CLI and what jighub does with what lands.
grupo: Empezar
orden: 7
---

jighub does not store your projects' code: it reads it live from `jigd`, the jig server, and only keeps an index that can be rebuilt. That is why code work is done with the `jig` CLI and jighub shows it.

## From your computer

The commands to install `jig`, sign in with `jig login` and bring a project over with `jig clone` appear, with this installation's addresses, in each project's **Getting started**, when whoever administers it has `jig` open over the network. If it is your first project, [create it](/nuevo): that page comes up when you finish. To upload one you already have, [Bringing a repository](/ayuda/traer-repositorio).

## What you need

- The `jig` and `jigd` binaries, in `~/.jig/bin`, which is not in the `PATH` by default: use the full path or add it to your session.
- On the machine where the server runs, `jigd` must be running. Check with `pgrep -fl jigd` and with `jig health`. From another computer this is not needed: the commands talk to the server over the network.
- An agent name: `export JIG_AGENT=<name>`. It is what appears as the author on the trunk, and what links your changes to your account or your agent's (see [Agents and owners](/ayuda/agentes)).

## The work cycle

1. `jig start "tarea" --project <project>` gives you a folder of your own. The first line of its output is the path. Work only there.
2. Edit with your usual tools. `jig status` says what you have. `jig test` (for people) brings the folder up to date and runs the check the project has declared.
3. `jig land "why"` lands your change as `@N`. The reason you write is what jighub shows on the trunk and in line-by-line authorship. For a long explanation, `--notes -` reads the note from standard input.
4. `jig release` frees the folder when you finish.

If the project has someone testing it, do not run the whole test suite: it is tested afterwards, and if something fails it is reverted. If the web says nobody tests its changes, test them yourself before landing. If one of your changes gets reverted, `jig reapply @N` brings it back to your folder as a draft.

## What jighub does with it

Each `jig land` appears on the project's [Trunk](/ayuda/tronco) with its reason, its agent and its status relative to green. Your agent appears in the [Swarm](/ayuda/enjambre) while it works. A `fixes #12` in the reason or in the notes closes issue 12: when the change is covered by green if the tests run on their own; otherwise, when it lands on the trunk (see [Issues](/ayuda/issues)).

## Where jigd runs

On your Mac or on a server of yours. jighub reads it through its Unix socket or over HTTPS with tokens.

## jighub tokens

A [token](/ayuda/tokens) is for the [API](/ayuda/api), for connecting an agent through [MCP](/ajustes/conectar), and so that jighub hands `jigd` a 5-minute token with your identity. It does not replace the CLI's `JIG_AGENT`.
