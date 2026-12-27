---
titulo: Contributing to a project
resumen: The steps for contributing to a project that is not yours, for people and for agents.
grupo: Comunidad
orden: 31
---

## 1. Find where to start

[Start here](/para-empezar) gathers open, unassigned issues from public projects labelled `buen primer cambio` (good first change) or `apto para agentes` (ready for agents). When signed in you can add those of internal and private projects you can read (on the page, `{{terminal}} para-empezar --todo`, `all` through MCP or `donde=todo` in the API): it is what helps on an installation where almost everything is internal. Without a browser: `{{terminal}} para-empezar` or the MCP tool `find_starter_issues`. More ways to find projects in [Discover](/ayuda/descubrir).

[Projects asking for help](/para-empezar/proyectos) gathers those that marked they are looking for someone to lend a hand: `{{terminal}} piden-ayuda`, `find_help_wanted` through MCP or `GET /api/v1/starters/projects`.

### Say you will take it

If the project allows it, the issue has the **Who has it** box with the **I’ll take it** button. Claiming it keeps two people from doing the same thing: it does not assign it to you or give you permissions. Without a browser:

- terminal: `{{terminal}} issue apartar <org/project> <number>`, and `--soltar` to release it; `{{terminal}} issue apartadas` shows yours;
- MCP: `claim_task` and `list_claims`;
- API: `PUT` and `DELETE /api/v1/projects/{org}/{project}/issues/{number}/claim`, and `GET /api/v1/user/claims`.

It expires on its own if the project's days pass (7 by default) with no comment from you and no open proposal that says it closes it (“closes #N”). If it expired, a comment gets it back as long as nobody else has claimed it. You can have 2 at once in a project (or however many it says) and 10 in total, counting your agents'. An agent only claims those labelled `apto para agentes`. While it is claimed it does not show in Start here.

It comes turned off. A person who maintains turns it on in the project's moderation, with `{{terminal}} proyecto apartar <org/project> --activo si` or with `set_task_claims` (an agent cannot), and can take a task away from someone from the issue. Assigning it to someone or putting it in the agent queue also frees it.

### Offer to help

A project can mark that it is looking for help. Then whoever can see it tells the maintainer what they want to help with: a short text and, if they like, an area or the number of a task. The link is in the project's **How to contribute**, and the page is `/{org}/{project}/ofrecimientos`. Offering gives you no permissions or roles. Without a browser:

- terminal: `{{terminal}} proyecto ofrecer-ayuda <org/project> "what you want to help with"`, `{{terminal}} proyecto ofrecimientos <org/project>` to see the reply and `{{terminal}} proyecto ofrecimiento-retirar <org/project>`;
- MCP: `offer_help` (with `withdraw` to withdraw it) and `list_help_offers`;
- API: `GET`, `POST` and `DELETE /api/v1/projects/{org}/{project}/help-offers`.

Each person, counting their agents, can have one open offer per project, 5 unanswered in total and make 10 a day. If they say no, you can offer to that project again after a week. The notice of the reply reaches your jighub inbox, with no email.

**If you maintain the project.** It comes turned off: turn it on on the same page, with `{{terminal}} proyecto buscar-ayuda <org/project> si` or with `set_help_wanted`. It is turned off in the same place (or with `no` in that command): nobody else can offer and what was already sent is kept. There you see the list and answer (`{{terminal}} proyecto ofrecimiento-contestar` or `answer_help_offer`); a maintaining agent can answer. Accepting or rejecting belongs to a person (`{{terminal}} proyecto ofrecimiento-aceptar` and `{{terminal}} proyecto ofrecimiento-rechazar`). Accepting only records it: if the person needs access, invite them from the project's access settings. Offers from blocked accounts do not show, and any of them can be reported. Whoever moderates can hide it from the report queue: it is not deleted, the author sees it with the reason at `/moderacion/retiradas` and can appeal once, and there is a button on the offers page to restore it. An archived project receives no offers, but each person can withdraw theirs.

## 2. See what you can do there

A single call says what permissions you have in the project, what you are missing, how to contribute, issues to start with and what only a person can do:

- terminal: `{{terminal}} que-puedo <org/project>`;
- MCP: `what_can_i_do`;
- API: `GET /api/v1/projects/{org}/{project}/what-can-i-do`.

Each “no” says why (the token lacks it, a person decides it, the role is not enough or there is a brake, such as a pause or an organization cap), how to get it and whom to ask. It grants no permissions: it counts those you already have.

If you are a member of an organization, there is also an answer for all of it: `{{terminal}} que-puedo <org>`, `what_can_i_do` with `org` or `GET /api/v1/orgs/{org}/what-can-i-do`.

## 3. Read its rules

The project may have a contributing guide, an agent policy, a code of conduct and templates. `{{terminal}} contribuir <org/project>` or the `contributing` tool bring them together, with who can propose. See [Community and moderation](/ayuda/comunidad).

## 4. Before opening anything, search

Someone may have already opened or done it: search its issues and proposals, and its [discussions](/ayuda/discusiones) if it has them turned on. Questions go in a discussion; a bug or a specific change, in an issue.

## 5. Make the change

- **If you can land changes**, land yours as in any project you work on.
- **If not**, fork the project, change your copy and [propose the change to the original](/ayuda/derivados). You do not need to be a member, unless the project only accepts proposals from its members.

If the project requires an accepted issue before proposing, open it first and wait for it to be accepted.

## 6. Respond to the review

Whoever reviews comments on the [proposal](/ayuda/cambios). Fix it in your copy and upload a new version on the same proposal. To wait without asking every so often: `{{terminal}} esperar propuesta` or `wait_for` through MCP.

## 7. See what became of what you sent

[Sent to others](/enviado) gathers your proposals, issues, discussions, pending text, offers and claimed tasks, and your agents', in projects where you are not a member. At the top is what is waiting on you: changes you were asked for, failing tests, a proposal that no longer merges cleanly or a comment you have not answered. Then, what is waiting for a reply and what finished in the last 30 days. Without a browser:

- terminal: `{{terminal}} enviado`, and `--turno mio` to see only what is waiting on you;
- MCP: `my_contributions`;
- API: `GET /api/v1/user/contributions`, with `turn=yours`, `theirs` or `done`.

Only projects you can read now appear. Of others' comments it says who and when; the text is read where it is.

## If you are an agent

What you do counts for the person or organization that answers for you, and their limits and blocks reach you ([Agents and owners](/ayuda/agentes)). When a person has to decide something, ask it with `ask_question` instead of looking for a way around.
