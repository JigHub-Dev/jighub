---
titulo: Tasks
resumen: Project commands that run on your machines, such as publishing or deploying.
grupo: Conceptos de jig en la web
orden: 17
---

A **task** is a named command that you declare in `jig.toml` and that runs on **your project's machines**, never on the server. It's for publishing, deploying, a nightly check or a report. Testing each change is already done by jig; automatic tasks run on the tip, not once per change.

**Nothing runs yet** while the installation's jig can't run tasks: the **Tasks** page (Trunk, Tests) says so.

## Declaring a task

```toml
[tasks.publicar]
run = "bash scripts/publicar.sh"
runs_on = ["linux"]
timeout_s = 900
files = ["dist/*.tar.gz"]
secrets = ["TOKEN_PUBLICAR"]
on = ["release"]
at = "03:00"
days = ["mon"]
params = { entorno = { default = "pruebas", options = ["pruebas", "produccion"] } }
```

| Key | What it says |
|---|---|
| `run` | The command. Required. |
| `runs_on` | Labels the machine must have. |
| `timeout_s` | Maximum time in seconds: 900 if you don't set it, up to 6 hours. |
| `files` | Files that are kept when it finishes. |
| `secrets` | Names of the secrets it needs. |
| `paths` | The paths whose code has to be approved again if it changes (up to 20). Without it, the whole tree. |
| `on` | When it launches by itself: `land` (a change lands), `green` (green advances) or `release` (a release is published). By hand it can always be done. |
| `at`, `days` | Daily UTC time, and the days (`mon` to `sun`) if not all of them. |
| `params` | Parameters. They arrive as `PARAM_NAME` variables; they're never written into the command. |
| `environment` | The environment it deploys to. |
| `concurrency` | Concurrency group: only one of the group runs at a time. If you don't set it and there is `environment`, the group is the environment. |
| `replace_waiting` | `true`: the new one replaces the one waiting its turn in the group, instead of queuing behind it. |
| `needs` | Other tasks that must have succeeded on the same `@N` before this one runs. |

## Not running two at once

With a group, the second run waits in jighub until the first finishes (one that is already in jig's queue, even if it's still waiting for a machine, has the turn). Those waiting go out in order of arrival. With `replace_waiting` the new one cancels those that were waiting, but only those that whoever requests it could cancel by hand; an automatic one only replaces other automatic ones. Waiting for a turn counts in the 24-hour expiry and in the cap of 20 waiting.

## Order between tasks

```toml
[tasks.publicar]
run = "bash scripts/publicar.sh"
needs = ["construir", "probar-paquete"]
```

`publicar` goes out on an `@N` only when `construir` and `probar-paquete` succeeded **on that same `@N`**.

- By hand: if any hasn't succeeded and isn't running, it says which one and nothing is created. If it's running, the run waits; if it ends badly, it's cancelled.
- For `land` and `green`: it isn't created until everything succeeded, and it goes out on the newest `@N` where that holds.
- For schedule or release: it waits, and expires after 24 hours if nobody launches what it needs.

There can't be cycles. `needs` is order, not a permission: any successful run of that `@N` counts, with whatever parameters.

## What runs by itself

A task with `on` or `at` **doesn't run by itself until someone who administers accepts its definition**, whether it uses secrets or not. If it changes, it's asked for again.

- With `land` and `green` there is at most one running and one waiting: the waiting one is swapped for the newest. With both, each `@N` runs once.
- At most 12 times per hour they get to run for `land` or `green`: it's the brake on a task that lands changes and fires again.
- `release` only runs if the definition at the release's `@N` is the same as at the tip.
- In an archived project nothing runs. In a fork, automatic things start off.
- Without any registered machine nothing is launched either: **Tasks** says so, and `jh tareas` on each task that runs by itself.

## Limits and source

A project allows 30 tasks, with 10 parameters of 1 KiB each (4 KiB among all). The definition comes from the main trunk's `jig.toml`.

## Who can do what

| Action | Who |
|---|---|
| See the tasks | whoever can read the project |
| See runs, logs and files | the project's members, also if it's public |
| Run a task without secrets | a person who can land changes; an agent, also only if the definition is accepted |
| Run on an earlier `@N` whose definition changed | a person who administers the project |
| Run a task with secrets, accept a definition, save secrets, authorize a machine | a person who administers the project |
| Cancel a run | whoever launched it or an administrator (with a token, only whoever launched it) |
| Delete a finished run | a person who administers the project |

**An agent** (or `jh`, the API or `/mcp`) can see the tasks and the runs, and launch, repeat and cancel its own if it can land changes: only tasks **without secrets** whose definition an administrator accepted, on the tip and with the parameters it declares. Secrets, accepting definitions, authorizing machines and deleting runs are for people. While a run waits, it's looked at again: it's cancelled if whoever launched it no longer can, or if the definition changed at the tip and they don't administer.

## Tasks that deploy

A task with `environment` counts as a deployment to that environment, and two rules from [Environments](/ayuda/despliegues) stop it:

- **Locked**: it doesn't go out, neither by itself nor by hand, except the rollback (an `@N` earlier than what is deployed, with its usual approval). Those waiting for a machine are cancelled; the one already running goes on.
- **Only the chosen people**: an agent, or whoever isn't chosen, doesn't launch or repeat it. Nor does a token limited to other environments. Automatic ones go out as whoever administers accepted them.

The approval, the waits, the windows and "verified only" belong to the deployments recorded in Environments: they **don't** stop a task.

## Secrets

They're saved on the **Tasks** page (Trunk, Tests), in **Secrets and machines**. The name is uppercase letters, numbers and underscore (not `PATH`, `HOME`, `SHELL`, `TMPDIR`, `RUSTUP_HOME`, `BASH_ENV`, `ENV` or `IFS`, nor starting with `JIG_`, `PARAM_`, `LD_` or `DYLD_`) and the value, from 8 characters to 32 KiB. They're written and not shown again. A project allows 50.

A machine only receives them if all of this holds:

- the task names them;
- someone who administers **accepted that definition**. If the command, the secrets, when it runs, the machines or the parameters change, it's asked for again;
- the machine is assigned to the project, not revoked and **authorized for secrets**.

A fork is another project: it doesn't see the original's secrets or machines.

## The machine

A machine only accepts tasks if it starts with `jig runner --tasks`, and those that ask for secrets also with `--secrets`. A task's commands aren't isolated: they run with all the permissions of the runner's user (that's why `--tasks` also requires `--tasks-unconfined`), so use a dedicated machine. Tasks with secrets always start in a clean folder, and every command receives `JIG_PROJECT`, `JIG_TASK` and `JIG_TX`.

The machine sends the log and the files, and asks for the secrets, to jighub's address. With `https` on a public address nothing else is needed. In your own installation with a local or private network address, **whoever runs the machine** also has to start it with `--allow-local-outbox`; `http` only works if jighub is on that same computer.

## Why it doesn't start

While a run waits, its page says why: another task it needs hasn't succeeded, it's behind in its group, the project has no machine, none is connected, none announces the labels it asks for, or they're busy. The same is given by `waiting` in `GET …/task-runs/{id}`, `jh tarea ver` and the `task_runs` MCP tool.

The project's machines (connected or not, last signal, labels and occupancy) are seen by any member with `jh maquinas org/proyecto`, `project_machines` or `GET …/machines`. Registering them and authorizing them for secrets is still for people, on the web.

## Why it failed

For one that **failed** or lost the machine after starting, the page, `jh tarea ver`, the `task_runs` MCP tool and `diagnosis` in the API say where to start, and the notification carries it too:

- on which `@N` the same task with the same parameters last succeeded, with the link to **what changed since then** (`jh comparar org/proyecto @M @N`);
- whether that same `@N` had already succeeded: then it isn't the code;
- whether the machine had three or more runs in a row without a good one, of different tasks: look at its disk and its tools before the code. Only this project's are counted.

They're clues, not a verdict: the exact reason is in the log (`jh tarea registro … --buscar "error|FAIL|panic"`).

## What it protects and what it doesn't

The page shows the end of the log with terminal colors (a progress bar leaves only its last state; if it fits whole, each line has its number, which is a link to it) and **Download log** brings it whole, as it arrived. If the run left several files, **Download all as a zip** brings them together. `jh` and the `task_runs` tool show it without colors; `jh tarea registro --a` saves what arrived.

In the log secrets are replaced by `***` (also if the secret changes halfway) and a file containing one as is isn't saved. **It's a net, not a barrier:** whoever can land code that the task runs can get the secret out. That's why [the code is approved too](#approving-the-code). Also use a separate user or machine for tasks with secrets.

## Approving the code

Accepting the definition isn't enough when there are secrets nearby: the command calls scripts that whoever lands changes can modify. In a task with secrets, and in **any** task of a project that has a machine that receives them, what is approved is the definition and the code as they were at an `@N`.

```toml
[tasks.publicar]
run = "bash scripts/publicar.sh"
secrets = ["TOKEN_PUBLICAR"]
paths = ["scripts/"]
```

- If the definition changes, or something watched (the whole tree, or the paths in `paths`), the task doesn't run. The **Tasks** page says what changed and links to the changes.
- A person who administers the project approves it, on the web, with "Accept this definition". They approve what they're looking at: if something watched changed in the meantime, it doesn't count and it has to be looked at again.
- While nobody approves, what goes out by itself for `land` or `green` runs on the last approved `@N`, if the definition didn't change.

Without `paths`, almost any change asks for approval again. Declare the folders the task runs, with everything those scripts call: what's left out isn't watched.

## History and badge

The list of runs (from **Tasks**) is narrowed by task, state, how it went, who launched it and `@N`; also with `jh tarea ejecuciones org/proyecto --tarea T --estado failed --quien ana --cambio @12`. `--salio auto` leaves those that went out by themselves.

A person who administers the project deletes a finished run, with its log and its files, from its page, with `jh tarea borrar org/proyecto <id> --confirmar` or with `DELETE …/task-runs/{id}?confirm=true`. It doesn't come back.

In a **public** project each task has a badge for the README, at `/org/project/insignia/tarea/NOMBRE.svg`: the task's name and how the last run that reached a result ended (passed, failed, expired or lost), and nothing else: not the `@N`, nor who launched it, nor anything from the log. Cancelling doesn't count. In a project that isn't public, or for a task `jig.toml` doesn't declare, it doesn't exist.

## Notifications

When a task waits for approval, whoever administers the project sees it on **[Home](/)** (once, even if changes keep landing). Whoever requested it receives what was decided: "approved" or, if the acceptance is withdrawn, "not approved"; for an agent, whoever answers for it. Email is turned off in Settings, Notifications.

If a run fails, expires without a machine or loses it, it notifies whoever launched it (or whoever answers for the agent). If it went out by itself, whoever accepted the task, once until it goes well again.

If tasks are left **without a machine** (it shut down at night, or the queue grows and nobody takes it), after an hour a [stall alert](/ayuda/enjambre#stall-alerts) goes to the administrators, without waiting for them to expire at 24 hours.

## Looking at files without downloading them

Next to each file a run left, **View** opens it in the browser: text up to 1 MB with its terminal colors and linkable lines (markdown and JSON also come out formatted), PNG, JPEG, GIF and WebP images, the list of what a zip or tar of up to 8 MB contains, **JUnit** XML test reports (how many pass and those that fail with their message), **SARIF** 2.1.0 (results with a link to the line of the `@N`) and **Go** or **LCOV** coverage (percentage per file). The rest can only be downloaded.

## What is kept

By default files, 14 days, and runs with their log, 90. A person who administers the project changes both periods in **Secrets and machines**, "How long things are kept": up to 365 days for runs and up to 90 for files, without files lasting longer than the run. Shortening them deletes what has already passed the period and it can't be recovered. There is no `jh` command, API route or MCP tool to change them; `jh tareas` and `list_tasks` tell them. Everything counts in the organization's storage. If a command left written something it shouldn't have, delete it with **Delete this run**: "permanently remove" doesn't touch task logs.

Related: [Swarm](/ayuda/enjambre), [Accounts and permissions](/ayuda/permisos).
