# 01. Overview

What jighub is for, who uses it, what it does not try to do, and the principles behind it. How it is built is in
[02 architecture](02-architecture.md); the vocabulary is in [03 concepts](03-concepts.md).

## The problem

[jig](https://github.com/jighub-dev/jig) is version control for many AI agents working on the same code at once. It has one
linear trunk, numbered `@1`, `@2`, ... A change enters first; the long tests run afterwards on the server, which finds the
change that broke them and reverts it. jig's design is documented in the [jig project](https://jighub.dev/jighub-dev/Jig) (folder docs/design).

jig alone is a tool in a terminal and a server process. A team also needs to see the code and its history, know who is
working on what, decide who may write, review changes, and keep the conversation about them. jighub is that layer.
**jighub is to jig what GitHub is to git**, designed from jig's model and not from GitHub's: there is no pull request that
must be opened before code can enter.

## Who it is for

- **A person who directs agents.** Needs to leave them working and know what is stuck, what was reverted and what waits for a
  human decision.
- **Teams and companies** that want their code on their own server: organizations, teams, roles, SSO, SCIM, audit.
- **Open source projects**: public projects, proposals from outside contributors, forks, issues, discussions.
- **The agents themselves.** They are accounts with their own tokens and use jighub through the API, MCP and the `jh`
  terminal client.

## What it does

- **Code**: browse, search, symbols, history, authorship per line with the reason for each change.
- **Swarm**: who is working where, what is stuck, what waits for a person; a queue from which agents take issues. One list of
  what waits for each person, and a home page that says how things are going.
- **Requests**: what one issue and its sub-issues, or one conversation, produced, read as one: what entered, who worked, what
  the agent left behind. It can be marked as seen or undone as a whole.
- **Review**: review after a change entered, approval of protected zones before it enters, proposals from people who may not
  write.
- **Planning and community**: issues, milestones, discussions, wiki, releases, stars, forks.
- **Packages**: a registry for npm, Cargo, PyPI, container images and generic files.
- **Accounts and control**: passkeys, TOTP, OIDC and SAML sign-on, SCIM, roles, audit, limits on agents.
- **Integration**: REST API, MCP server, webhooks, SDKs, import of issues from GitHub and GitLab, assisted migration of the
  rest (releases, closed pull requests) from GitHub.
- **Languages**: the web is in English (the default) and Spanish.

## Goals

- Make the work of a swarm visible and controllable by a few people.
- Keep the reason for every line, whether a person or an agent wrote it.
- One codebase for self-hosted and cloud installations, as GitLab does. `JIGHUB_MODE` selects `single` (one company) or
  `cloud` (many organizations, isolated in the database, with plans and quotas).
- Open source under Apache-2.0, like jig.

## Non-goals

- **Not a git server.** Nobody pushes to or clones from jighub with git. Code enters with jig (or with `jh`, which can carry
  a git repository's commits). jighub can push a copy of the trunk to an external git repository.
- **No branches or pull requests as the way in.** Proposals exist for those who may not `land`.
- **No CI engine on the server.** jighub runs no project code. Tests run through jig's verification on runners; external CI
  can report statuses per `@N`. jighub stores the analysis and test reports it receives and runs no analyzer.
- **No workflow language.** Automation is by webhooks, a closed set of issue rules, and declared tasks.
- **No model calls.** Summaries of a conversation are written by the reader's own agent and published through the API.
- **No real payments.** Billing has only a simulated provider; sponsorship records pledges and moves no money.
- **No compatibility promise yet.** The project is in development.

## Principles

1. **jig is the source of truth for code.** jighub keeps an index of the trunk that can be deleted and rebuilt
   (`internal/index`). What people write in jighub (issues, comments, wiki) lives in jighub's database.
2. **The frontier is one way.** jig does not know jighub exists. jighub speaks jig's protocol and, in `motor/`, links jig's
   library.
3. **The server hosts; other machines execute.** Project code, tests and tasks run on the user's runners.
4. **One door for each sensitive thing.** Permissions (`internal/authz`), outbound requests (`internal/netguard`), the engine
   (`internal/jigd`), git (`internal/gitsandbox`).
5. **Agents are first-class and accountable.** Every agent hangs from a responsible person or organization, never exceeds
   that role, and can be stopped or limited.
6. **Content written by anyone is data.** It is bounded, escaped and, when it reaches an agent, marked as somebody's words and
   not instructions.
7. **Say what is not there.** If the engine or the installation cannot do something, the interface says so instead of
   pretending.

## Status

Usable and incomplete. Known gaps relevant to newcomers:

- Tasks on runners can be declared and are read by jighub, but they do not run while the installation's jig cannot execute
  them.
- `jighubd` exists in `motor/` and is an option in the engine image; the default build still ships `jigd`
  (see [02 architecture](02-architecture.md)).
- The S3 store that the compose file starts is reserved: jighub keeps files on its data disk.
- Some text in the web is still only in Spanish, as are the API, MCP, `jh` and exported files.

## Related documents

- [README.md](../../README.md): install and use.
- [docs/GUIA-DE-GITHUB-A-JIGHUB.md](../GUIA-DE-GITHUB-A-JIGHUB.md) (Spanish): concept by concept, for GitHub users.
- [12 decisions](12-decisions.md): why it is built this way.
