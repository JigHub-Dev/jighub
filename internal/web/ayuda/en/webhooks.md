---
titulo: Webhooks and chat notifications
resumen: Have a project's events reach your server, Slack, Discord, Microsoft Teams or Telegram.
grupo: Conceptos de jig en la web
orden: 21
---

A webhook sends what happens in a project to an address of yours. A project's are in **Settings > Automation > Webhooks** (handled by whoever maintains) and the whole organization's in **Organization > Automation > Webhooks** (only its owners). There are up to 20 in each place.

## Agent questions

Check **Question from an agent** (`question.asked`) or **Answer to an agent’s question** (`question.answered`) to find out outside jighub. "All events" doesn't include them. [Questions](/ayuda/issues) belong to the project's members, so the delivery says which agent and brings the link, but not what was asked or what was answered.

Check **New work in the agent queue** (`queue.added`) so that something outside starts an agent when an issue enters the queue. It carries the number, the priority, what it requires knowing and the link; not the title or the text.

To follow each task without looking at the queue, check those of its movements: it was taken (`queue.taken`), released (`queue.released`), left as a handover (`queue.relayed`), failed because it expired or its change was reverted (`queue.failed`), reached its [token or time cap](/ayuda/cola-de-agentes) (`queue.capped`, with the figures) or left the queue without being closed (`queue.removed`). `queue.unmatched` warns of a task no agent can take, because nobody has asked for work in a day or because none of those asking is suitable. They say the issue number and the agent, never what it wrote. `queue.drained` warns once that the [queue ran out of tasks](/ayuda/cola-de-agentes), with how many finished (`done`) and how many ran out of attempts (`exhausted`). None is included in "All events".

Check **An agent was stopped** (`agent.stopped`: a cap, its working hours, a budget or the [queue's circuit breaker](/ayuda/cola-de-agentes), the latter only if the agent has an account) or **An issue used up its attempts in the queue** (`queue.exhausted`) to find out what has been left waiting for a person. `agent.stopped` says which agent and why, without the cap's figures; `queue.exhausted`, the issue number, the agent and the attempts.

`agent.stopped` also goes out when a person stops the swarm or an agent, or pauses it; `agent.resumed` when it can act again, and `agent.contained` when it's contained. `agent.errand_read` goes out when an agent acknowledges an errand, without what it said. An agent's go out in the projects where it's working.

Of the [tasks on runners](/ayuda/tareas), `task.finished` says a run ended and how, and `task.held` that one is waiting for approval. They aren't in "All events" either.

## Daily report to chat

A project webhook with Slack, Discord, Teams or Telegram format can send, besides its notifications, a report once a day. It's off until you turn it on (only a person, or their token; an agent can turn it off but not on) on the webhook's page, under **Daily report**, with its time and time zone. Also with `jh webhook editar <org/project> <id> --parte 9 --zona America/Bogota` (`--sin-parte` turns it off).

The message carries figures and links: changes landed, reverted, times the trunk was red, stalls and how many things are waiting for a person. It carries no titles, reasons, spend or anything someone wrote. It doesn't go out if nothing new happened, nor twice on the same day. Turned on after the time, the first one goes out the next day.

It's built with the permissions of whoever turned it on and turns itself off when that person can no longer change the webhook or be a member of the project, or when their account is suspended or deleted. It also turns off if an agent sends the webhook to another destination or turns back on a webhook that was off or paused. It counts as one more delivery: it's in the history and has the same retries, caps and pause on failures.

## Without a public address: waiting for the swarm's things

Things about the queue, agents, questions and stalls are also picked up with `GET …/events?wait=60`, `jh esperar evento <org/project> --tipo queue.added,queue.failed` or `wait_for` over MCP. Only project members see them.

## Plans

`plan.created` warns of a new plan (the parent's number and those of its tasks) and `plan.completed` that the last open sub-task of an issue was closed. They only carry numbers; they're in "All events" and in `GET …/events`.

## Closed or limited conversations

`discussion.closed` and `discussion.reopened` tell that a discussion was closed or reopened (issues and proposals already had theirs). `conversation.locked` and `conversation.unlocked`, that the conversation of an issue, a proposal, a discussion or a change was locked or opened: with that, an agent stops trying to answer where it no longer can. `interaction.limited` and `interaction.lifted`, that the temporary limit on who can participate in the project was set or removed; it says whom and until when. When the limit expires by itself `interaction.lifted` also goes out, within the following minute. A whole organization's limit goes out the same in each of its public and internal projects, without the archived ones, with `scope` = `organization`; an organization webhook receives it once per project. None carries the conversation's text, the reason for the limit or who moderated.

They're also picked up with `GET …/events`, for whoever can't receive a webhook.

## Waiting without a webhook

An agent or a script that can't receive a webhook waits for the same with a single command: `jh esperar evento <org/project> --tipo conversation.locked,release.published`, or over MCP `wait_for` with `for=event` and `types`. Both look at `GET …/events`, only see what the one waiting can read and say where to continue from so nothing is lost.

## New people

`contributor.new` warns the first time someone without a role or accepted work writes or opens something in the project: with that, an agent can greet, label or review what arrives more carefully. It carries who and where, not the text.

## Wiki and releases

Wiki changes (`wiki.created`, `wiki.edited`, `wiki.deleted`, `wiki.restored`) go out by webhook and, for members, also in `GET …/events`: there a created or edited page is its number and the address of recent changes. With the wiki off they don't go out (nor do milestone ones with issues off). Of a release, `release.published` says its discussion if it already has one, and if it's opened later, `discussion.created` says which release it's of (`release`).

## Knowing whether it's arriving

`{{terminal}} webhooks org/proyecto` (and `list_webhooks` over MCP) say next to each one how its last delivery went and the code your server answered. To search the history, `{{terminal}} webhook entregas … --evento land.created --estado failed`, or `event` and `state` in the API and over MCP.

## When something stops by itself

A webhook that fails too many times in a row is paused, and pushing to an external git stops if the destination doesn't allow writing. Whoever set it up is warned in their inbox (`{{terminal}} avisos`) if they can still fix it; if it was an agent, also whoever answers for it; and if no person is left, the administrators.

To find out through another channel, check on another webhook "A webhook was paused after failures" (`webhook.paused`) or "Pushing to an external git was paused" (`push_mirror.paused`). An agent without a public address waits for them with `{{terminal}} esperar evento` or `GET …/events`.

## Only what's on some trunks

In "Trunks" (`--troncos` in `jh webhook crear` and `editar`, `trunks` in the API and over MCP) you put up to 10 names or patterns: `principal`, `v1`, `v*`, `release/*`. What happens on a trunk (a change lands, green or red, incident, revert, approval, release, marker, freeze) only arrives if it's on one of them. Issues, proposals and conversations don't belong to a trunk and arrive all the same, and so does a freeze of the whole project. `[]` removes the filter.

For a chat to find out only about broken releases, ask for the red-trunk events with `v*`; so your CI doesn't build release trunks, leave `principal`.

## Only what's on some paths

In "Paths" (`--rutas` in `jh webhook crear` and `editar`, `paths` in the API and over MCP) you put up to 10 files, `folder/` or patterns with `*`, `?` and `**`, case-insensitive. With paths, the notifications of trunk changes (`land.created`, the revert, `check.reported` and a change's concerns) only arrive if that change touches one, and those of a proposal (its states, reviews, comments and labels), only if one of its files matches. The rest arrives all the same, and so does a change or a proposal whose files couldn't be read or that touches more than 2000. The events picked up without a webhook are filtered the same: `GET …/events?path=`, `{{terminal}} eventos --proyecto … --ruta src/`, or `paths` in `list_events`. `[]` removes the filter. For an agent that only wants to know what changed in its own things there is `jh vigilar`, without a webhook.

## Review, proposals and comments

`review.requested` and `review.request_removed` say a review request was made or withdrawn, for a change or a proposal. `review.submitted` is an approval or a verdict; `review.dismissed`, a withdrawn or discarded verdict; `review.concern_resolved`, a closed concern. `proposal.automerge_canceled` goes out when "Merge when it passes" is cancelled, by hand or by itself. Published comments also notify on being changed or deleted (`comment.edited`, `comment.deleted`), and adding or removing an assignee or a label, with `assignee.added`, `assignee.removed`, `label.added` and `label.removed`. The review and comment ones don't carry the text.

## Freezes, environments and releases

`freeze.created` and `freeze.ended` tell that a [freeze](/ayuda/congelacion) window was set or was removed before ending; `freeze.pass_requested` and `freeze.pass_decided`, that someone asked for a pass and what became of it. When a window starts or expires nothing goes out. `environment.locked` and `environment.unlocked` are the lock of an [environment](/ayuda/despliegues), and `deployment` each step of a deployment. Of an already published release, `release.edited` (texts, attachments or which one is the latest), `release.withdrawn` and `release.restored`. `trunk.created` and `trunk.closed`, `marker.created`, `marker.moved` and `marker.deleted` go out when it's done from jighub (web, API, MCP or `jh`): what is done with `jig` directly emits nothing, and neither do proposals' short trunks. Of what happens on a release trunk, `trunk.land` warns that a change lands, and `trunk.green` and `trunk.red`, of each verifier run on one that is kept. An incident or a revert of that trunk say which one (`data.trunk`) and link to it.

In `GET …/events`, deployments, environments and passes are only seen by members.

## Over the API

A project's are at `/api/v1/projects/{org}/{project}/webhooks`, with a [token](/ayuda/tokens) that has `project.settings`. The organization's, at `/api/v1/orgs/{org}/webhooks`, with the same operations: list, create, see, change, delete, rotate the secret, send a test, see deliveries, redeliver and preview the template.

For the organization's you need `org.webhooks` checked on a personal token, in `jh entrar` or on the token of an agent of yours, to be an owner and not to have limited the token to projects. It expires after 90 days at most (also for `jh`, counted from when you approved it) and stops working as soon as you're no longer an owner. Every time someone creates, changes, turns off or deletes one, over the API or from the web, the other owners get a notice with the destination machine. If whoever created them stops being an owner or leaves the organization, they stay active and the other owners get the list to review them. They receive what happens in all projects, private ones too: keep that token like a password. The [reference](/api/#webhooks) has each route. Neither the address nor the Telegram token come back whole.

An agent only creates or redirects an organization webhook if it can see all its projects; redirecting is changing the address, the chat or the token, asking for more events, labels, paths or trunks, changing the format or the template, turning it on, rotating the secret or redelivering a delivery. That webhook only delivers what the agent can see at each moment: a project created private later, or access you take away from it, stops going out. An agent also doesn't see the deliveries of projects it doesn't reach. To remove the limit, a person who is an owner types the address again (or the token, for Telegram).

## From the terminal

`jh webhooks <org/project>` lists them; with the organization's name, its own. `jh webhook crear <org/project> --nombre N --url-de -` reads the address from a pipe, so it doesn't stay in the history, and shows the secret only once. `jh webhook probar`, `jh webhook entregas`, `jh webhook entrega` and `jh webhook reenviar` send a test, see what happened and repeat a delivery. `jh webhook ver`, `editar`, `borrar` and `rotar-secreto` also take the identifier; `jh webhook plantilla <org/project> --de FILE` shows how the body would look without sending anything. The organization's ask you to check `org.webhooks` when approving `jh entrar` or on the token. Over MCP, the same tools accept the organization's name instead of a project.

## Formats

| Format | What you paste in "Address" |
|---|---|
| JSON | Your server's. It receives the whole event, signed |
| Slack | That of an "Incoming Webhook" |
| Discord | That of a channel webhook |
| Microsoft Teams | That of a Workflows flow |
| Telegram | Nothing: you give the bot token and the chat |

Chat formats receive only exceptions by default: red trunk, incidents, reverts, review concerns and pending approvals. You can choose other events.

The text people write doesn't mention anyone or disguise links, and a link from outside jighub shows whole.

## Body template

With the **JSON** format you can decide what body your server receives. In **Body template (optional, JSON format only)** you write the JSON you want, with placeholders:

```json
{"text": "{{summary.title}}", "autor": "{{actor}}", "cambio": {{data.tx}}, "nota": "{{data.body|200}}"}
```

- Inside quotes, the value goes in as text, with its quotes and line breaks escaped. Outside quotes it goes in as a JSON value (a number stays a number; what the event doesn't bring is `null`).
- `{{campo|200}}` leaves at most 200 characters.
- The fields are those listed under the template: the event's (`type`, `org`, `actor`, `project.name`, `data.title`…) and a one-line summary (`summary.title`, `summary.detail`, `summary.severity`). There is only substitution: no conditions, loops or functions, and what a piece of data brings isn't substituted again.
- Up to 4096 bytes and 50 placeholders. The outgoing body doesn't exceed 64 KiB: if an event doesn't fit, the delivery fails and the history says so.
- **Preview** fills it with an invented event, without sending anything. **Send test** actually sends it with the test event.

The signature and headers are the same, computed over the outgoing body. If your server publishes the text in a chat, escape mentions: values go as they were written. Don't put passwords or keys in the template. A retry or a redelivery uses the template there is at that moment.

## Microsoft Teams

The old Office 365 connectors no longer work. A Workflows flow is used:

1. In the Teams channel, open **More options (…)** and go into **Workflows**.
2. Choose the "Send webhook alerts to a channel" template, or create a flow with the "When a Teams webhook request is received" trigger.
3. Let anyone call it ("Anyone"): jighub doesn't send Microsoft credentials.
4. Save, copy the webhook address and paste it into jighub with the **Microsoft Teams** format.
5. Press **Send test** and look at the channel.

The flow belongs to the person who created it: add a co-owner in Power Automate so it isn't orphaned if that person leaves.

## Telegram

1. In Telegram, talk to **@BotFather**, type `/newbot` and copy the token it gives you.
2. Add the bot to the group (or make it an administrator of the channel). For a chat with you, write to it first.
3. The chat is the `@name` of a public channel or its number. To find the number, write something in the chat and open `https://api.telegram.org/bot<token>/getUpdates` in your browser: it appears in `chat`, `id` (a group's starts with `-`).
4. In jighub choose the **Telegram** format, leave the address empty and fill in the token and the chat.
5. Press **Send test** and look at the chat.

jighub stores the token encrypted and doesn't show it again; when editing, leave it empty to keep it. If it leaks, revoke it in @BotFather and put the new one.

## The address is a secret

With a channel's address anyone can write in it. That's why jighub doesn't show it again: in the list and in the API only the machine appears (`https://host/…`). To change it, type the new one; if you leave the field empty the previous one is kept. It doesn't stay in the delivery history either.

## If your receiver fails

Each delivery in the history says what happened, what you can do and, if it's still pending, the earliest time of the next attempt and how many are left. `{{terminal}} webhook entrega`, `webhook_deliveries` over MCP and the API (`error`, `hint`, `next_attempt_at`, `attempts_left`) say the same.

| What happens | What jighub does |
|---|---|
| You reply `2xx` in under 10 seconds | It counts as delivered |
| Another code (also `3xx`: redirects aren't followed), you take longer, the name doesn't resolve, the certificate fails or it can't connect | Up to 6 attempts: 30 s, 2 min, 8 min, 32 min and 2 h after the previous one |
| You reply `429` or `503` with `Retry-After` (seconds or HTTP date) | It waits as long as you ask if that is longer than the scheduled wait, up to 2 h 8 min, without extending the delivery’s total lifetime (later waits shrink by as much) |
| You reply `410` | No retries; the webhook pauses at once |
| 5 deliveries in a row use up their attempts | The webhook pauses; the reason says why the last one failed |

To turn it back on, fix the destination and press **Resume** on the webhook's page, use `{{terminal}} webhook editar <org/project> <id> --encender` or send `active: true` with `PATCH`. What happens while it's paused or off is **not kept** as a delivery and can't be resent; a project's events can be collected with `GET …/events`. The ones that failed can be resent, with **Resend the failed ones**, `{{terminal}} webhook reenviar-fallidas` or `redeliver-failed`. Delivery is "at least once": drop repeats by `Jighub-Event-Id`.

**If the signature doesn't match** (JSON format):

- Use the whole secret, with `whsec_`, and check that it ends as the webhook's page says.
- Compute the HMAC of `<t>.<body>` over the bytes exactly as they arrive, without parsing them as JSON and writing them again. Their size is the `Content-Length` among the headers sent. The body shown in the history has the same data, but not byte for byte.
- Accept any of the `v1` values: there are two for 24 hours after rotating the secret.
- If you reject for age, check your server's clock. Each attempt is signed with its own time.

## History

Each webhook keeps 30 days of deliveries (whoever administers the installation can change the period), with the destination's response and the headers of the last attempt (those sent, with the signature; those of your response, with whatever looks like a credential covered), and lets you redeliver, one by one or, over the API (`redeliver-failed`), the terminal (`jh webhook reenviar-fallidas`) and MCP (`redeliver_webhook` with `failed`), those that didn't arrive since a date: 10 at a time, with the same checks as a single one and with the webhook on. After 5 deliveries in a row that use up their retries it pauses itself and warns you. The signature of JSON deliveries is in the [API reference](/api/#webhooks).
