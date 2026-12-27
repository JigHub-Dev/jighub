---
titulo: Automations
resumen: No-code rules to assign, label and notify about issues.
grupo: Conceptos de jig en la web
orden: 17
---

A project maintainer can ask jighub to do some things on its own, in the project's **Settings > Automation > Automations**. You don't write code: you pick one of these rules.

| When | jighub |
| --- | --- |
| an issue is opened | assigns it or adds a label |
| an open issue gets a label | the same |
| a change that fixes it lands | the same |
| an issue is closed | the same |
| an open issue has gone the number of days you say without activity | notifies its assignees in their inbox; if it has none, you |

On the screen you choose what to do (assign, label or notify) and, in the first two, when. You can also create them with `jh regla crear`, through MCP or through the API. A rule can't be edited: to change it, delete it and create another.

To have a new issue appear every week or every month, see [Recurring issues](/ayuda/issues-repetidos).

## Before saving

"See what it would affect" shows the issues that match today. The open, label, fix and close rules only count what happens **from the moment you save them**; the stalled-issues rule also notifies about those already stalled.

## When it acts

jighub checks what gets opened, labeled, fixed and closed every minute, and what has stalled every hour. "Activity" is any change to the issue: a comment, a label, an assignee or its state. It notifies once per stall: if the issue moves and goes quiet again, it notifies again.

At the bottom of the screen you see what each rule did, for 90 days, even if you delete it. Creating, pausing, turning on and deleting rules, and jighub turning one off, are recorded in the organization's audit log.

## If a rule doesn't act

`jh reglas` (through MCP, `list_automations`; through the API, `GET …/automations`) says so for each rule:

- **Turned itself off**, with its explanation (`disabled_reason_text`): fix what it says and turn it on.
- **On but not acting** (`waiting_reason`): the project is archived, has issues turned off or has no link to its history.
- **Held back by the limit** (`throttled_at`): what's left gets done in the following hours.

If it says none of that: except for the stalled-issues rule, it only counts what happened since it was created or turned on, and what was already done (the issue already had the label or assignee) isn't repeated. `jh regla registro` (`automation_log`) shows what it did do and why what failed did.

## Permissions

The rule acts with the permissions of whoever created it or last turned it on, and they are checked every time. If that person loses permission over the project settings, the rule turns itself off and the project maintainer gets a notification. Assigning and labeling also require being able to organize the project's work (`project.land`).

If you create it or turn it on **with a token** (a person's, an agent's or an application's), the rule can do no more than that token: what the token covered is saved, and the narrowest of that, what it covers today and what the account can do applies. If the token is revoked, expires, is rotated or stops covering it, the rule turns off and the screen says why. To remove the limit, a person pauses it and turns it on from the web.

A rule also turns itself off if its label, or the person it assigns to, disappears. You can turn it on again once that is fixed; it then runs under your name.

## Limits

- 20 rules per project.
- 30 actions per hour per rule, and 100 per hour per project. What doesn't fit waits for the next hour. Deleting a rule and creating it again doesn't reset the count.
- Stalled issues are checked every hour, 20 at a time: at most 20 notifications per hour per rule.
- Days without activity: 1 to 365.
- A rule doesn't trigger another: the label a rule adds doesn't count for "when labeled" rules, and none opens or closes issues.
- They send no email and run nothing of yours.

## From the terminal and MCP

`jh reglas`, `jh regla crear`, `jh regla pausar`, `jh regla encender`, `jh regla borrar` and `jh regla registro`; `jh regla probar`; through MCP, `list_automations`, `preview_automation`, `create_automation`, `set_automation`, `delete_automation` and `automation_log`. An agent can use them if its token allows configuring the project: the rule can never do more than that token.

## Through the API

`/api/v1/projects/{org}/{project}/automations` lets you view, create, pause and delete them, and `…/automations/preview` shows what one would affect. See the [API reference](/api/).
