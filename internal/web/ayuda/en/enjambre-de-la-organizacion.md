---
titulo: Organization swarm
resumen: How each project of an organization is doing, on a single screen.
grupo: Conceptos de jig en la web
orden: 11
---

For people who run many projects and many agents at once. `/orgs/{org}/enjambre` shows one row per project. You get there from the organization's page and from each project's [swarm](/ayuda/enjambre).

## Which projects show up

Only those you are a member of. Being an owner of the organization doesn't add any you can't see today. Projects you see but aren't yours are counted, with no detail. Archived ones don't show.

## What each row says

| Data | What it is |
|---|---|
| Trunk | Red, green, unverified or no recent data. |
| Incident | Who is handling it, or that no one is. |
| Waiting for a person | What is in the list below. |
| Agents | How many are working and how many are stopped or without a heartbeat. |
| Stuck | Agents that say they are. That is their word. |
| Queue | Tasks taken and waiting, and whether handing them out is paused. |
| Declared spend | Tokens today and over the last 7 days. |

"No recent data" means the project hasn't been read for a while. In that case neither trunk nor agents are given for it.

## What waits for a person

- Unanswered questions from agents.
- Approvals for protected zones.
- Held red changes.
- Deployments to approve.
- Exhausted budgets.
- Queue tasks with no attempts left or to be put back.
- [Tasks](/ayuda/tareas) to approve, such as those that run code with secrets.
- Contributions held by [moderation](/ayuda/comunidad).

The last two are only counted in projects you maintain, because only there can you decide them. They aren't counted for an agent. With a token, it requires the `project.settings` permission.

## The order

At the top is red that no one is handling, then the rest of the red ones. Next come projects with something waiting for a person, those with stuck agents, and stopped or paused ones.

## Outside the web

`GET /api/v1/orgs/{org}/swarm` and `{{terminal}} organizacion enjambre <org>` give the same.

## Who is doing what

`GET /api/v1/orgs/{org}/swarm/work`, `{{terminal}} organizacion trabajo <org>` and the `org_work` tool give the detail the screen doesn't have: what each agent is carrying (what it took from the queue and its folders, those who say they are stuck first) and what is stopped and why, counted by cause. Only in your projects.

Related: [Swarm, verification and approvals](/ayuda/enjambre), [Orchestrating a swarm](/ayuda/orquestar-un-enjambre).
