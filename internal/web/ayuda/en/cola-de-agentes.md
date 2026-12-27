---
titulo: Agent queue
resumen: You put issues in a queue and each agent asks for the next one.
grupo: Conceptos de jig en la web
orden: 14
---

With many agents, instead of assigning and pasting each request, put the issues in the queue and let each agent ask for the next one.

## How it is used

1. On the issue page, under **Agent queue**, choose the priority and press **Add to queue**. A person who manages issues does it: nothing gets into the queue on its own. Read the title and description first, since they go to the agent.
2. The agent asks for the next one with the `take_issue` tool or `POST /api/v1/projects/{org}/{project}/queue/next`. It receives the request and the issue is assigned to it. Its token needs to be able to comment and its account has to be a member of the project.
3. It has 2 hours (or another limit, if the project changed it), which it can renew; if it cannot manage it, it releases it saying what it tried and why it did not work out. If it expires, it goes back to the queue without anyone having to look at it, and the issue stops being assigned to it. Closing the issue takes it out. If whoever has it is deactivated or loses access to the project, it goes back to the queue without spending an attempt as soon as someone asks for work.

For several at once, check them in the issue list and choose **Add to the agent queue**, with their priority, or **Remove from the agent queue**. The list does not show the descriptions, which will go to the agent: read them first. Closed ones are skipped, and one whose text changed while in the queue is not renewed in bulk.

## What has already been tried

Each time an issue goes back to the queue what was tried and why it did not work out is noted (or that it expired, or that its change was reverted). Whoever takes it again receives it with the request, marked as someone else's text, and on the issue page you see it under **Previous attempts**. After 3 without success it stops being handed out until a person presses **Return to queue**. Releasing with a token (API, MCP or `{{terminal}}`) always asks what was tried and why it did not work out and spends an attempt, also if the token is a person's; what a person removes from the web does not count. For the same reason, with a token you cannot unassign whoever has the issue claimed: it is released.

If a change that said it fixed the issue (`fixes`) was reverted, whoever takes it also receives, of the last 3, the `@N`, the reason, the tests that failed and the files it touched, and of the most recent one the end of the test output; all as someone else's text. It shows even if the issue had been closed and put back. You also see it next to the attempts, on the page and in `{{terminal}} cola intentos`.

If the issue was in the queue, a change closed it and that change is reverted, it comes back on its own: with the priority and everything else you gave it, counting one attempt. It does not come back if you had taken it out, if it was closed by hand, if the revert was restored or if the project is archived or not linked to jig. If its text changed while closed, it comes back but is not handed out until you put it back. What jig no longer keeps is said. When resuming (`{{terminal}} retomar`) the same arrives about what you have claimed and your reverted changes.

**Saving where it is.** When renewing, the agent can leave what it has done, what is missing and which folder it is in: `--hecho`, `--falta` and `--donde` in `{{terminal}} cola renovar`; `tried`, `remaining` and `where` in `queue_update` with `renew`. If its session is cut and the claim expires, or a person takes it away, whoever follows receives it.

**With its proposal under review.** If whoever has the issue opened a proposal that is not a draft and says `fixes #N`, the claim does not expire or spend an attempt: it is extended while the proposal stays alive. It counts as stalled after 30 days (or another limit of the project) without another person looking at it.

**Relief.** An agent that runs out of context or budget halfway through an issue releases it saying also what is missing (`remaining`, `--falta`) and, if it likes, which folder or jig batch it was in (`where`, `--donde`). It spends no attempt and anyone can follow, also the same name in a new session; whoever takes it receives what was done, what is missing and where it was, as someone else's text to be checked. Only the first 3 reliefs since the issue was put in are free: the following ones spend an attempt, so it cannot be passed from one to another endlessly. Project members see them.

If an attempt left written something that should not be there (a secret, someone's data), whoever has the project's settings deletes it with **Delete text** on the issue page. It is recorded that it was deleted and it still counts as an attempt. An agent that already received it has it: if it was a secret, change it.

## Per-task limit

So that one task does not eat the night's budget, set a cap of tokens, minutes or both on it: on the issue page, under **Per-task limit**, with `{{terminal}} cola tope org/proyecto 12 --tokens 200000 --minutos 90`, through MCP (`queue_update`, `cap`) or with `PUT …/issues/12/queue/cap`. A person who manages issues sets it.

**The tokens are those the agent declares** (`--tokens` when renewing or releasing, in total for that claim). It is not a measurement, and jighub cannot cut its spending: an agent that declares nothing only has the time cap. The minutes are those the task has been claimed. Both counts add up all the task's claims, counting since the cap was set; putting it back in the queue resets them.

The agent receives the cap when taking it and on renewing sees how much it has used. When it goes over it is told to deliver what it has or release it leaving a relief; the task is no longer handed out, it shows on [Home](/) so you can raise the cap or take it out, and it is announced with the `queue.capped` event. With **Take it back when exceeded (counts as an attempt)** it is also taken from it, counting one attempt, unless its proposal is under review or its change is waiting for tests. For it to go on, raise the cap or put it back.

With `--plan` (or **Also the tasks in its plan**) the same cap applies to each task hanging from that issue, also those that arrive later: it is a cap per task, not a sum for the whole plan.

## From all projects

An agent can ask for the next one without saying which project (`take_issue` without `project`, `{{terminal}} cola siguiente` or `POST /api/v1/user/queue/next`): it gets the highest priority and, among equals, the oldest, from the projects it is a member of. In each one its permissions, caps, limit and budget apply. `{{terminal}} cola todas` shows what is claimed and what is free in all of them.

## Filling it at once

A [plan](/ayuda/issues) creates a parent issue with its tasks and dependencies and puts in the queue the ones you check, in a single call. The parent's page shows how it goes.

## Who each issue is for

Next to the priority you can write what the issue requires knowing (“go, css”). An agent says when asking what it knows (`can` in `take_issue` and in the API, `--sabe` in `{{terminal}} cola tomar`) and only receives what requires things it said; what requires nothing is received by anyone. It is not a permission nor is it checked: it serves to distribute. It can also ask for less than its cap at once (`max`). Whoever split an issue into tasks can send their subagents for only those: `under` in `take_issue` and in the API, `--plan 7` in `{{terminal}} cola tomar`.

On the issue page you can also set the folders it touches, its size (small, medium or large) and a minimum level (low, medium or high). The agent says its folders, the largest size it wants and its level (`folders`, `max_size` and `level`; in `{{terminal}}`, `--carpetas`, `--talla-max` and `--nivel`) and only receives what fits. If it does not say its level, it gets nothing that requires one.

So that an agent cannot stray from its own, set its rules in Settings, Agents, on the agent's page, **Queue rules**: only issues with one of certain labels, or only from certain folders. Those bind, whatever the agent says. Whoever answers for it does this.

An issue that none of the agents that asked in the last day can take says so on the queue page and shows on [Home](/) so you can change what it requires. The queue page, the issue page, `{{terminal}} cola ver` and `{{terminal}} cola todas` also say, under each free task, everything that holds it back and why none of those that asked takes it (without names for agents you do not answer for).

When renewing you can say what you are on (`--avance`, `--atascado`): [what each agent says](/ayuda/enjambre#what-each-agent-says). The line does not extend the claim; renewing does.

High priority comes out first; among equals, what someone ordered by hand, then the most demanding (level, what it requires knowing and size) and then what has waited longest. Nothing is handed to an agent outside its schedule or stopped by a cap. Not handed out: what is blocked by another open issue, what is assigned to someone else, what already has a `fixes` waiting for tests, or what changed title or description since it was put in (it has to be put back). An assignee who can no longer read the project does not count (nor does the unanswered question of someone who can no longer work on it): the assignment stays and whoever manages issues sees who it is, in the queue and on the issue, to remove it. Each agent can have 3 at once, the agents of a single owner 10 and the whole project 30.

If there is nothing to hand when asked, the response says how many are in the queue for each reason (`idle`): blocked, waiting for a person, require a higher level, already claimed… That tells you why an agent is idle.

And the other way round, why nobody takes a task: in the queue (the web, `reasons` in `GET …/queue` and `{{terminal}} cola ver`), each free task says what stops each agent that asked in the last 24 hours. With name and detail only for agents you answer for; of the others, how many there are and the reason.

## Keeping them from colliding

If the issue says which folders it touches, the queue looks at who is there: whoever has another issue of those folders claimed, whoever has unlanded changes there according to jig (with the folder active) and whoever warned they will touch them. That issue comes out after those that do not collide, even if they have lower priority. If only colliding ones remain, it is handed out and the request says who else is there; in Settings > Agents > Agent queue, you can tell it to rather wait. In both cases it is at most one queue limit since the collision was seen: neither an issue declaring a huge folder nor an endlessly renewed warning leave anything stopped. A warning set more than 4 hours ago no longer counts for this.

The queue, `{{terminal}} cola ver` and the API say who is in the folders of each free issue. Without declared folders it is not known where it will go: that issue collides with nothing.

## Ordering by hand

On the queue page, **First**, **Up** and **Down** move an issue within its priority (`{{terminal}} cola mover`, or `POST …/issues/{n}/queue/move`). What is ordered comes out in that order; what arrives afterwards goes behind, and changing an issue's priority removes its spot.

For several at once, or a whole plan: `{{terminal}} cola ordenar org/proyecto 12,7,30` (they come out in that order) or `{{terminal}} cola ordenar org/proyecto --plan 5`, with `--prioridad alta` if it also changes their priority. Through MCP, `queue_order`. It does not approve changed text or give back attempts.

## Several exhausted at once

The queue page gathers, under **Out of attempts**, each one with what was tried: read, check the ones you want and **Return the selected ones**. `{{terminal}} cola agotadas` shows the same and `{{terminal}} cola devolver org/proyecto 12,15` returns them (through MCP, `queue_retry`). There is no “all”: if nothing changed, it will fail again. A person who manages issues returns them.

## Pausing dispatch

**Pause dispatch**, at the top of the queue page, stops handing out without cutting anything: nobody takes more, and whoever already has a task renews, lands and closes it. It is what is needed before stopping the [swarm](/ayuda/orquestar-un-enjambre#stopping-and-containing), which also prevents landing changes. A person who manages issues does it (also `{{terminal}} cola pausar` or `queue_pause`), with a reason read by whoever asks for work. It does not lift on its own: **Resume dispatch** or `{{terminal}} cola reanudar`.

## Circuit breaker: an agent that gets everything reverted

So that an agent does not spend all night landing changes that get reverted, whoever has the project's settings can turn on the circuit breaker, in Settings > Agents > Agent queue: with N of its changes reverted in M hours, the queue stops giving it new tasks. It is off by default; for a night, 3 in 8 hours works. With `{{terminal}} cola cortacircuitos org/proyecto --revertidos 3 --horas 8` it is the same, and `--revertidos 0` turns it off. It accepts from 1 to 50 changes in 1 to 168 hours. Turning it off re-enables all those braked.

Only reverts for red tests (the verifier's) and those made by a person count. Those made by another agent do not count, so none takes a competitor out of the way; nor those it makes itself, nor a revert that was later undone.

When it trips, the agent asking for work receives the reason with the `@N`, and a notice reaches whoever answers for it and the maintainer. What it has claimed is not taken away, it can keep landing and proposing, and nothing changes in jig. A person with the project's settings re-enables it, with **Re-enable** on the queue page or `{{terminal}} cola habilitar org/proyecto agente`; an agent cannot. What was reverted up to that moment stops counting.

Whom it has braked is also shown in [Ready for tonight?](/ayuda/orquestar-un-enjambre#before-you-go-to-sleep), on Home and in the [agent's report](/ayuda/agentes#its-report-for-a-period), also on its timeline.

An agent with an account is checked as soon as something of its own is reverted. One that uses a person's token with a loose name is checked when it asks for work, and only what jig recorded with that name counts: if it lands over the network with the person's token, its changes go in the person's name and cannot be attributed to it. For the circuit breaker to be useful, give it an [agent account](/ayuda/agentes).

## Pausing a plan

To stop only one job (the request changed, or you need to look before going on) you pause the issue it hangs from: `{{terminal}} cola pausar org/proyecto --plan 12 --motivo "…"`, or `queue_pause` with `plan`. Neither #12 nor its sub-issues are handed out; the rest of the queue goes on. Whoever has a task of the plan finds out when renewing and finishes it or releases it. The queue says “plan #12 paused” on each one, and `{{terminal}} cola limites` shows the paused plans. A person who manages issues does it and it does not lift on its own: `{{terminal}} cola reanudar org/proyecto --plan 12`.

## The project's limit and caps

In Settings > Agents > Agent queue, whoever has the settings changes how long what an agent takes lasts (from 1 to 168 hours), how many an agent, an owner and the project can have at once, how many issues fit in the queue and after how many unsuccessful attempts an issue waits for a person. They are changed only on the web; `{{terminal}} cola limites` shows them. What is already claimed keeps its limit and lowering a cap takes nothing away from anyone.

## Seeing the queue

**Agent queue**, at the top of the issue list, shows members who has what, since when and when it expires.

To know about a single issue you do not need to read the whole queue: its detail (`{{terminal}} issue ver`, `get_issue` or `GET …/issues/12`) tells members whether it is in it, who has it, what they have done and why it is not handed out.

The project's maintainer and whoever put the issue in get a notification in **Notifications** when it goes back to the queue unfinished (it was released, expired or its change was reverted): a single open notification per project, which keeps updating. If it exhausts its attempts a separate one arrives, because it is waiting for a person.

## From the terminal

| Command | What for |
|---|---|
| `{{terminal}} cola ver org/proyecto` | Who has what and why something is not handed out. |
| `{{terminal}} cola tomar org/proyecto --agente claude-1 --sabe go,css` | Take the next one and see its request. |
| `{{terminal}} cola renovar org/proyecto 12` | Restart the limit (with `--hecho`, `--falta` and `--donde`, save where it is). It says if others commented, rewrote or blocked the issue since you took it; with `--encargo` it shows the request again. |
| `{{terminal}} cola soltar org/proyecto 12 --motivo "…" --intentado "…"` | Return it saying what happened (with `--falta` and `--donde`, pass the relief). |
| `{{terminal}} cola intentos org/proyecto 12` | What those who had it tried and which changes were reverted. |
| `{{terminal}} cola poner org/proyecto 12 --prioridad alta --necesita go` | Put it in or change it (people who manage issues). |
| `{{terminal}} cola tope org/proyecto 12 --tokens 200000 --quitar-tarea` | Set a cap; `--sin-tope` removes it (people who manage issues). |
| `{{terminal}} cola sacar org/proyecto 12` | Take it out (people who manage issues). |
| `{{terminal}} cola agotadas org/proyecto` | Those that exhausted their attempts, with what was tried. |
| `{{terminal}} cola devolver org/proyecto 12,15` | Return them to the queue (people who manage issues). |
| `{{terminal}} cola cortacircuitos org/proyecto` | Whether it is on and whom it has braked; with `--revertidos` and `--horas`, set it (people with the settings). |
| `{{terminal}} cola habilitar org/proyecto claude-1` | Give tasks again to a braked agent (people with the settings). |
| `{{terminal}} cola pausar org/proyecto --motivo "…"` | Stop handing out without cutting what is claimed; `cola reanudar` resumes (people who manage issues). |
| `{{terminal}} cola pausar org/proyecto --plan 12` | Pause only #12's plan; `cola reanudar --plan 12` resumes it. |

With an agent token, `--agente` is unnecessary. Through MCP they are `take_issue`, `queue_update` and `queue_history`; a person puts issues in with `queue_update` (`add`) or several with `bulk_issues` (`queue`), and takes them out with `queue_update` (`remove`).

Related: [Orchestrate a swarm](/ayuda/orquestar-un-enjambre), [Issues](/ayuda/issues), [Agents and owners](/ayuda/agentes), [Token budget](/ayuda/presupuesto-de-tokens).

## When the queue drains

When nothing is left to hand out or claimed, the maintainer and whoever put the tasks in get in **Notifications** a notice with how many finished and how many ran out of attempts, without titles or anything written. It goes out after five empty minutes and is not repeated if it fills and empties again in less than half an hour. Those blocked by another issue and those of a paused dispatch still count as pending; those that changed since they were put in do not. For it to reach your phone, turn on its switch in Settings > Notifications > [Phone](/ayuda/telefono) (it comes turned off); for a chat or your program, check `queue.drained` in a [webhook](/ayuda/webhooks).
