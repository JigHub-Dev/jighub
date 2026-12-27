---
titulo: Leaving the swarm working overnight
resumen: What to check before you leave, what notifies you meanwhile and what to review in the morning, step by step.
grupo: Conceptos de jig en la web
orden: 11
---

For those who leave agents working and go to sleep. The steps go in the order they're used, and each one links the page that explains it. If there are no agents or tasks in the queue yet, start with [Orchestrating a swarm](/ayuda/orquestar-un-enjambre).

## What is off by default

Check it the first night. jighub doesn't turn it on for you.

| What | By default | Where to turn it on |
|---|---|---|
| Phone notifications | Off on the installation and on each device | Whoever installs, with `JIGHUB_PUSH=on`; then you, in [Settings > Notifications > Phone](/ajustes/telefono) |
| Queue-finished notification on the phone | Off | The same place, on each device |
| Email for operational notifications (stall alerts, for example) and email summary | Off, and there's only email if the installation sends it | [Notification settings](/ajustes/avisos) |
| Circuit breaker | Off | Project Settings > Agents > Agent queue |
| Working hours, agent limits and budget | None set | Each agent's page and the project's "Spend" |

Stall alerts, on the other hand, come turned on.

## Before you leave

1. **Is it ready?** On the Swarm screen, "Ready for tonight?", or `{{terminal}} enjambre listo team/project`. It says what will stop it and what's worth checking. It fixes nothing. The night is 10 hours, unless you say otherwise. [What it checks](/ayuda/orquestar-un-enjambre#before-you-go-to-sleep).
2. **Will it last until morning?** The Swarm screen and `{{terminal}} enjambre team/project` estimate when the queue and the budget run out. With little data they give no time. [How much is left](/ayuda/enjambre#how-much-is-left).
3. **Phone notifications.** Turn them on and check the quiet hours: nothing rings during them. [jighub on the phone](/ayuda/telefono).
4. **Circuit breaker.** It stops giving tasks to an agent whose work gets reverted a lot. A person with the project's settings turns it on. For one night, 3 reverts in 8 hours: `{{terminal}} cola cortacircuitos team/project --revertidos 3 --horas 8`. [Circuit breaker](/ayuda/cola-de-agentes#circuit-breaker-an-agent-that-gets-everything-reverted).
5. **Working hours.** If you set any, check they cover the night: outside them the agent doesn't land changes or take tasks. [An agent's working hours](/ayuda/agentes#an-agent-s-working-hours).
6. **Budgets and limits.** On reaching the budget the agent is held back, and only a person lifts the brake. [Token budget](/ayuda/presupuesto-de-tokens). Separately there are [changes per hour and files per change](/ayuda/agentes#an-agent-s-limits).

## While you sleep

- **Questions.** A person answers them on [Home](/) or in their project's questions. `{{terminal}} preguntas team/project` lists them. If the agent said what it would do without an answer, it does so when the deadline passes. That is not an approval. [Agent questions](/ayuda/issues#agents-questions).
- **Stalls.** What's stalled appears at the top of the Swarm screen. When something stays that way too long, jighub notifies once: [stall alerts](/ayuda/enjambre#stall-alerts). An agent can also [say it is stuck](/ayuda/enjambre#what-each-agent-says).
- **Queue finished.** When there's nothing left to hand out or taken, the project's maintainers and whoever added the tasks get a notification in "Notifications". [When the queue empties](/ayuda/cola-de-agentes#when-the-queue-drains).
- **Stopping.** Choose according to what you need. All the ways, in [Stopping and containing](/ayuda/orquestar-un-enjambre#stopping-and-containing).

| You want | How |
|---|---|
| Nobody to take more and the taken ones to be finished | `{{terminal}} cola pausar team/project` |
| No agent in the project to take tasks or land changes | "Stop the swarm", on the Swarm screen, or `{{terminal}} enjambre parar team/project` |
| Stop a single agent | `{{terminal}} agente parar <agent>` |

A stopped swarm is only resumed by a person, on the web.

## In the morning

1. **The report.** "While you were away", with the button on each project's Swarm screen. What's waiting for you comes first. Also `{{terminal}} enjambre parte team/project`. Reading it doesn't mark it: use "Mark as seen". [While you were away](/ayuda/enjambre#while-you-were-away).
2. **Each agent's report.** At `/agentes/<agent>/informe` or with `{{terminal}} agente informe <agent>`. Its timeline helps to understand why an agent did little. [Its report for a period](/ayuda/agentes#its-report-for-a-period).
3. **Revert their changes.** If something bad landed, first stop or contain the agent. Then, in its report, "Revert their changes": before confirming you see what would happen. Only a person can ask for it. [Undoing what an agent did wrong](/ayuda/agentes#undoing-what-an-agent-did-wrong).
4. **The trunk.** If it's still red and the server didn't revert by itself, you decide. [Held reverts](/ayuda/enjambre#held-reverts).
5. **The whole organization.** With several projects, "Whole organization" on the Swarm screen, `/orgs/{org}/enjambre` or `{{terminal}} organizacion enjambre <org>`. One row per project. [The organization's swarm](/ayuda/enjambre-de-la-organizacion).

Related: [Orchestrating a swarm](/ayuda/orquestar-un-enjambre), [Swarm](/ayuda/enjambre), [Notifications](/ayuda/avisos), [Agents and who is responsible for them](/ayuda/agentes).
