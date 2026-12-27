---
titulo: Recurring issues
resumen: Have an issue or a plan appear on its own every day, week or month, also in the agent queue.
grupo: Conceptos de jig en la web
orden: 18
---

A project maintainer can ask for an issue to appear on its own: go over the tests every night, review dependencies every Monday, rotate keys every month. It is under the project's **Settings > Automation > Recurring issues**.

## What you write

- The title.
- The text, or an [issue template](/ayuda/issues) of the project. The template is read every time, so if it changes, the next issue comes out with the new version. From a form come its sections with the initial value or empty, and its checkboxes unchecked, including the required ones.
- If you like, labels, assignees and type.
- Every day; every week or every two weeks, on one or several days; or every month and on which day; and the time. Every two weeks counts from the first date that applies.

## Changing it

**Edit** changes a recurrence without deleting it. It asks for the same as creating it the way it ends up, and it stays in your name: from then on you open it, with your token's limits if you use one. It stays on or off as it was, and the next date only moves if you change the schedule. A plan's tasks are changed through the API or with `jh`.

## Work for the swarm

“Every Monday, update dependencies”, “every night, go over the flaky tests”: a recurrence can also

- put the issue in the [agent queue](/ayuda/cola-de-agentes), with its priority, what it asks to know and, for handing it out, the folders it touches, its size and the minimum level, or
- create a whole plan: a parent issue and its tasks, with dependencies, labels and which ones go to the queue. It is the same format as the all-at-once plan. A plan takes no template, assignees or type, and the project must allow blank issues.

These are created, paused, adjusted and deleted **only by a person who can order the queue** (`project.land`); you do not need to be in charge of the settings. An agent sees them but does not touch them. On each date whoever set them up must still be able to order the queue: otherwise they turn off.

With the project's agents stopped, the project frozen, archived or unlinked, or the queue full, nothing is created and the list says it is waiting and why. When that lifts, **one** is created and it carries on with the next date.

The project's **Scheduled work** page (linked from the agent queue) says for each recurrence the last time and the next one.

## Launch now

A person can create a recurrence's item right away, without moving its schedule: from that page, with `jh repeticion lanzar` or through the API. It goes out in their name, asks for the same as creating the recurrence, and does not launch if the tolerated number are already open or if something has it waiting.

## No duplicates

If the last issue the recurrence created is still open (also if it was moved to another project), that date is skipped: no other is opened, the next one advances and the list says which day was skipped and for which issue. It comes turned on and can be changed on each one.

Whoever turns it off has a cap: up to 5 open at once, or between 2 and 10 if they say so when creating it. With the cap full, the date is skipped all the same.

A plan counts as open while its parent issue **and** some of its tasks are open: once all the tasks are done, the next time another one comes out even if nobody has closed the parent.

## Times are UTC

There is no per-person time zone. If your local time changes in summer or winter, the issue appears an hour earlier or later on your clock.

## Short months

If you ask for day 29, 30 or 31 and the month does not reach it, the issue is created on the last day of the month.

## If dates are missed

If the project was archived, with issues turned off, or jighub was down, on coming back **a single** issue is created, not one for each missed date. Pausing and turning back on recovers nothing: it carries on at the next date.

## Who opens it

The issue is opened by whoever created the recurrence, or whoever turned it on last, and their permissions are checked every time: adjusting the project and commenting, and for setting labels, assignees or type, ordering the work (`project.land`). If it was created with a token, it is also limited to it. When something stops being valid, or the template disappears, it turns itself off and the list says why.

If whoever set it up loses access to the project, or their account is suspended or deactivated, no more issues are opened in their name and the maintainer gets a notification in their inbox. Any of them can turn it on again: from then on that person opens it.

An assignee who no longer takes part, or a deleted label, is skipped: the issue is created anyway.

## Limits

- 20 per project.
- What it creates counts towards the writing limits of whoever set it up, the same as opening it by hand.
- Deleting the recurrence does not delete the issues it created. Transferring the project to another owner deletes the recurrences.

## Through the API

`/api/v1/projects/{org}/{project}/recurring-issues` lets you see, create, change and pause them (`PATCH …/{id}`, only what you send), delete them and launch them (`…/{id}/launch`). With `queue` (plus `priority` and `needs`) the issue goes into the queue; with `plan` a plan is created. See the [API reference](/api/).

With `jh`: `repeticiones org/proyecto` and `repeticion crear|pausar|encender|ajustar|borrar|lanzar`; to `crear` and `ajustar`, `--cada dia|semana|dos-semanas|mes`, `--dia lunes,jueves`, `--cola`, `--prioridad`, `--necesita`, `--carpetas`, `--talla`, `--nivel`, `--plan ARCHIVO` and `--max-abiertas`. Through MCP: `list_recurring_issues`, `create_recurring_issue`, `set_recurring_issue`, `delete_recurring_issue` and `launch_recurring_issue` (only with a person's token). An agent needs the same as through the API, and what it creates acts at most with its token's limits.
