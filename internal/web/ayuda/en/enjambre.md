---
titulo: Swarm, verification and approvals
resumen: Who is working on what right now, how the trunk is tested and what is waiting for a person.
grupo: Conceptos de jig en la web
orden: 11
---

The **swarm** is the set of agents working at once on a project. In jig each agent has a **folder** of its own, with no branch or branch name: the folder starts from the trunk at an `@N`, the agent edits there and lands its change with `jig land`.

## The swarm at a glance

At the top of the Swarm screen are two lists, before who is working on what: what's **stalled** and what's **waiting for a person**. Each thing says since when and links to where it's solved. What has been there longest comes first; a red trunk, before everything stalled.

| Stalled | When it appears |
|---|---|
| Red trunk | There is an open incident. |
| Conflict, Did not compile, Rejected | The last land attempt of a folder that is still busy didn't get in. |
| Queue is stuck | A batch or a turn of the `land` queue has been running for more than 10 minutes. |
| Could not land | Something approved couldn't land and nobody has picked it up (last 7 days). |
| Stumble | Unresolved stumbles of the last day; the 5 most recent. |
| Stalled, No heartbeat | A busy folder has gone 30 minutes without a signal (10 for a subagent's) or has no heartbeat. |
| Stall | One of the [stall alerts](#stall-alerts) is open. |
| Says they are stuck | [The agent itself said so](#what-each-agent-says). Appears right after a red trunk. |

| Waiting for a person | When it appears |
|---|---|
| Question | An agent asked and nobody has answered. |
| Approval | A change touches a protected zone and is pending, on any trunk. |
| Held | The trunk is red and it didn't revert by itself: someone decides. |
| Deployment | Approval was requested. Seen by whoever sees the environments. |
| Task | A task or a run doesn't run until someone approves it. |
| Limit | An agent stopped by a limit. Seen by whoever answers for it, the organization's owners and the agent itself. |
| Budget | There is a brake set by the [token budget](/ayuda/presupuesto-de-tokens). |

The overview is for members. If one of its sources couldn't be read, the screen says which: an empty list then doesn't mean there's nothing. `GET /api/v1/projects/{org}/{project}/swarm`, `swarm_status` in `/mcp` and `{{terminal}} enjambre org/proyecto` give the same. These three and the screen also bring, only to members, the [intent notices](/ayuda/autoria) ("I'm about to touch") of the whole project.

## Ready for tonight?

Before you go to sleep, the **Ready for tonight?** button on the Swarm screen says what will stop it and what's worth checking, each thing with what to do and the link. `{{terminal}} enjambre listo team/project`, `swarm_ready` and `GET /api/v1/projects/{org}/{project}/swarm/ready` give the same. What is checked is in [Orchestrating a swarm](/ayuda/orquestar-un-enjambre#before-you-go-to-sleep). The whole night, step by step, in [Leaving the swarm working overnight](/ayuda/enjambre-de-noche).

## What each agent says

An agent can say in one line of up to 100 characters what it's doing ("testing", "3 of 5 done") and whether it's stuck. It appears under its folder, in quotes and with its time; an agent without a busy folder appears under "Agents without a folder saying what they are on". It's their word: jighub doesn't check it, it doesn't count as a sign of life and doesn't extend any queue claim.

Whoever says they're stuck goes to the top and shows to whoever answers for them on Home, only once while it lasts. The line expires by itself after 30 minutes (2 hours if stuck) and accepts one change every 30 seconds; declaring yourself stuck doesn't wait. To answer, send them an errand: from that row you go to the project's Swarm, where **Send an errand** is next to the agent.

There is also a notice outside, once per stall and without their line: a notification (and its email, at most one per hour per agent) to whoever answers for them and is a member, which is turned off in Settings, Notifications or by muting the project; and the `agent.stuck` event for webhooks that select it and for whoever collects events while being a member.

| How it is said | |
|---|---|
| Terminal | `{{terminal}} enjambre avance org/proyecto "voy 3 de 5"`, or `--avance` and `--atascado` in `cola renovar` and in `esperar` |
| MCP | `doing` and `stuck` in `wait_for` and in `queue_update` with `renew` |
| API | `POST /api/v1/projects/{org}/{project}/swarm/progress` |

Project members see it.

## Stall alerts

For those who leave agents working and don't want to watch. jighub checks each project every 5 minutes and notifies **once** when something has been stalled too long; the alert closes by itself when it passes.

| Alert | When, by default |
|---|---|
| Nothing lands | There is work in the queue and active agents, and nothing lands in 2 hours. |
| Red that lasts | The trunk has been red for more than 1 hour. |
| Lots of reverts | In the last hour more than 30% of what lands is reverted (with 3 reverts or more). |
| A file that keeps clashing | The same file clashes 3 times without any of its changes landing. |
| An issue that won't go in | The same queue issue has had 3 attempts. |
| Tasks with no machine | A [task](/ayuda/tareas) has been in the queue for 1 hour and no machine takes it (it was turned off, or none advertises what it asks for). It says how many are waiting and whether any is connected; each one expires after 24 hours. |

It notifies administrators and whoever answers for the affected agents, in **Notifications** (and by email whoever has it turned on); there are also [webhooks](/ayuda/webhooks). With the swarm stopped or `principal` frozen, the "nothing lands" one doesn't go out. Only the `principal` trunk is watched.

A person changes the thresholds in the project's **Settings > Agents > Stuck alerts**; 0 turns an alert off. The alerts and thresholds can also be read with `GET /api/v1/projects/{org}/{project}/swarm/alerts`, `swarm_alerts` in `/mcp` and `{{terminal}} enjambre alertas org/proyecto`.

## Copying swarm settings from another project

So you don't configure each project: in a project's **Settings > Agents**, **Agent queue**, **Questions** or **Stuck alerts**, press **Copy swarm settings from another project**. Choose the source and what to copy (queue lease and caps, what to do if only what clashes is left, question deadlines and caps, alert thresholds), press **See what changes**, which shows each current figure and the new one, and then **Apply**. What you don't choose stays as it is and the change is recorded in the audit log.

It's done by a person who can change the project's settings and is a member of the source, in the same organization. Neither an agent nor a token. For several targets at once, it's in the organization's project list ([Copying settings](/ayuda/crear-proyecto)).

An agent can read the three settings at once with `GET /api/v1/projects/{org}/{project}/swarm/settings` or `{{terminal}} enjambre ajustes org/proyecto`, if it's a member.

## How much is left

For those who leave the swarm working and want to know **at what time it runs out of work or budget**. It's an **estimate**: it assumes the pace of the last 6 hours continues. It appears on the Swarm screen, in **While you were away**, in `forecast` of the API, in `{{terminal}} enjambre` and `{{terminal}} enjambre parte`, and in `swarm_status` and `swarm_report` in `/mcp`. It's for project members.

- **The queue**: tasks finished (or landed and waiting for tests) per hour, and when the remaining ones would run out. It doesn't count those waiting for a person, which are said separately, or what's added later.
- **The spend**: tokens declared per hour, and when the project's budget and that of each agent that has one would be exhausted. If it renews before that, it says so.

With little data **no time is given** and it says why. You need, in the last 6 hours and spanning at least 1 hour, with the latest less than 2 hours old: **5 finished tasks** for the queue and **3 spend submissions at different moments** for a budget. No time is given either with the swarm stopped, with dispatch paused (the queue) or more than 48 hours ahead.

The spend is only what's declared. If the same `key` is resent with its accumulated total, that total counts entirely at the time of the last submission and the estimated time comes earlier than the real one.

## While you were away

For those who leave agents working and come back later. **While you were away** (`/{org}/{project}/enjambre/parte`) says what happened in a period, and first what needs a person:

1. What's waiting for a person and what's stalled, as it is now: what's in the table above, plus the stopped swarm, your stopped or paused agents and the queue tasks that are no longer handed out.
2. By project, what happened in the period: questions that expired unanswered, red trunk and when it recovered, reverted changes and why, land attempts that didn't go through, queue tasks not out and finished, what landed, how many times verification and tasks ran (and how much they added up to), requested or finished deployments and token spend.

The period is, without asking for another, **since you marked it as seen** (24 hours if you never did). Also the last N hours or from a date, up to 30 days back. Opening the page doesn't mark it: it's marked with the **Mark as seen** button.

It belongs to each project's members. jig keeps only the last batches of the `land` queue, so in long periods the oldest conflicts don't show; the screen says from when it sees them. The spend counts tokens sent or corrected within the period.

**Download as Markdown** downloads the same report as a file, with what other people and agents wrote between marks and in code blocks.

`GET /api/v1/user/swarm-report`, `GET /api/v1/projects/{org}/{project}/swarm/report`, `swarm_report` in `/mcp` and `{{terminal}} enjambre parte` give the same; `{{terminal}} enjambre visto` or `mark_swarm_report_seen` mark it.

## Who is working on what

At `/{org}/{project}/enjambre` you see, per folder: the agent, the task, since when it has been working, how many trunk `@N` it is behind and which paths it has touched according to its last snapshot. Also the **hot zones**, where two or more agents touch the same thing. It's only a warning: it never blocks anyone.

In a public project, someone who isn't a member (with or without an account) doesn't see this detail: only how many agents are working and whether the trunk is green. The rest is for the organization's members and whoever has a role in the project.

## Verification

`/{org}/{project}/verificacion` shows the verifier's state: the `@verde`, how many changes are untested, the run in progress, open incidents with their suspects and recent reverts with the command to recover each one. How to turn on a project's verifier (modes `manual`, `idle` and `continuous`) is in jig's guide.

## Held reverts

The server only reverts on its own when a second runner confirms who broke the tests. With a single runner there's nobody to confirm it: the change is **held**, not reverted, no incident is opened and the green doesn't advance. **Verification** shows it with its `@N`, the agent, the failing tests and what jig said, and the status strip warns with **Held**.

Whoever can land changes in the project decides:

- **Revert it**, with the **Revert** button or with `jig revert @N --reason "motivo"`. Landing a change that fixes it also works.
- **Dismiss the suspicion**, if it's a false alarm: `jig verify --dismiss @N "motivo" --project <project>`. It's typed on the server machine: over the network, jig asks for an administration permission that jighub doesn't give. The suspicion also goes away by itself when the full suite passes, with that change in, on a runner different from the one that accused it.

For the server to revert by itself, two runners with different keys are needed. If both belong to the same responsible they count as one, unless the installation has `trust_own_org_runners` in `jigd.toml`.

## Approvals

A project can declare **protected zones** in its `jig.toml`. A `land` that touches one of them doesn't land: it stays pending (`A3`, `A4`...) until a person approves or rejects it. `/{org}/{project}/aprobaciones` lists what's pending and lets whoever has permission to approve decide. Agents don't approve. Nobody approves their own: neither what they wrote, nor what an agent of theirs landed or ran with their token, nor a change they put something into. If there's no other person who can approve, invite someone as Maintainer in the project's access settings.

The card links to what would change (**See its changes before deciding**). There, strings that look like keys are covered. With an old jig on the server there's no content to show and the card warns it: don't approve without having seen it.

Held changes on the other open trunks also appear, with the trunk's name; the history lets you choose which one to look at.

Who decides is recorded with their identity, not with a declared name.

## Protected zones

A zone is a named group of paths. By default a project protects none: they're declared in the trunk's `jig.toml`.

```toml
[[approval.zones]]
name = "pagos"
paths = ["src/pagos/**", "migraciones/**"]
```

Removing or changing zones also waits for a person's approval.

Where they show:

- In **Code**, protected folders and files carry the **protected zone** mark. A file's page also says which one.
- When editing, uploading, moving or removing, a notice says so before saving.
- On a change's page, the **Protected zones** panel shows the paths that triggered it and who approved it.
- In **Compare**, a strip says which zones the range touches and how many files of each.
- In **Approvals**, **Approval policy** lists the zones in force.

If jighub can't know whether a path is in a zone, it says so where you write or approve: assume it may be. The marks and the **Compare** strip are only for the main trunk.

## Incident notes

Whoever writes a note on an incident can delete it. It's deleted for good and there's a record that it was deleted.

## Incident figures and report

The **Incidents** list brings, by week, how many were opened and recovered, the time red and how long the green took to come back. By day or month and over another range: `jh incidente metricas org/proyecto --por mes --dias 365`, `GET …/incidents/metrics` or the `incidents` tool with `metrics`.

On an incident's page, **Download report** downloads a Markdown with the summary, the timeline, the failing tests and, if you're a member, the notes (`jh incidente informe org/proyecto 3`, `GET …/incidents/3/report`). What another person wrote or the tested code printed is marked as outside text.

Related: [The organization's swarm](/ayuda/enjambre-de-la-organizacion), [Orchestrating a swarm](/ayuda/orquestar-un-enjambre), [Trunk, @N, green and reverts](/ayuda/tronco), [Review, approvals and proposals](/ayuda/revision), [Notifications](/ayuda/avisos).
