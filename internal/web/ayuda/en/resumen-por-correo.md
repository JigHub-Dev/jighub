---
titulo: The email digest
resumen: Every day or every week, what is waiting for you and what the swarm did.
grupo: Conceptos de jig en la web
orden: 16
---

For people who work with many agents and want to keep up without opening the web. On the web, what is waiting for you is on **[Home](/)** and what happened without asking anything of you, in **[Notifications](/avisos)**.

It is off. In [Settings, Notifications](/ajustes/avisos#correo) you choose the frequency (never, daily or weekly, from Monday), the hour and your time zone, and which projects; checking none means all. It goes to your notification email, from that hour on, and only if something happened since the last one: what was already pending isn't enough. Each email has a link to stop receiving it without signing in.

## What it contains

First what is waiting for you (with the questions that went unanswered and what each agent did) and then what landed, what was reverted, what is red, what is stuck, the deployments, the tests and tasks that ran and the spend of the projects you are a member of, plus your pending reviews, the announcements you asked for and your agents.

- A change is yours when jighub knows which account landed it; the name the folder declares isn't enough. Agents are listed by name: nobody is ranked by how much they did.
- The announcements are those of the organizations you asked that notification from, without those of a project or account you muted or blocked.

It is put together when it is sent, with the permissions you have then. Reasons and titles written by others go on one line and without links; on the web, the notification keeps only figures and names. If your installation sends no email, it isn't offered.

## From a program

`GET /api/v1/user/today/email` says how the subscription stands; an agent reads that of whoever answers for it. It is changed with `PUT` and, for example, `{"frequency": "dia", "hour": 8, "timezone": "America/Bogota", "projects": ["equipo/app"]}` (what you don't send stays as it is; the token needs `user.notifications` and can't be an agent's), or from the [terminal](/ayuda/terminal) with `jh avisos resumen-correo dia --hora 8 --zona America/Bogota`. Through MCP, with `today_email`.
