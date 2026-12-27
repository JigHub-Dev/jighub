# From GitHub to jighub

A guide for teams that work on GitHub (or GitLab) today and want to move to jighub. It covers what changes and how to move your code and your team.

jighub is not GitHub under another name. The engine, jig, works differently: a single straight-line trunk, changes that land before they are tested and a server that reverts what breaks. Almost everything that changes comes from there. If you only read one thing, read the section “What does not exist or is different”.

## The concept map

| On GitHub | In jighub and jig | What changes |
|---|---|---|
| Repository | Project (`/{org}/{project}`) | It lives in `jigd`, jig's server. jighub reads it and keeps a separate index that can be rebuilt. |
| `main` branch | The trunk, a straight line of changes `@1`, `@2`... | There are no branches. Changes are numbered: `@N`. See [Trunk, @N, green and revert](/ayuda/tronco). |
| Working branch | Working folder (`jig start`) | Each task has its own folder, which starts from the tip of the trunk. No branch is published or named. |
| Commit | Change `@N` | It lands with a mandatory reason (`jig land "why"`) and, if needed, a long note. |
| Pull request | `jig land`, review afterwards and Proposals | You merge first and review afterwards. Those without write permission use [Proposals](/ayuda/revision). |
| PR review | Review of an `@N` already landed | “Ok” or “with concerns”; it never blocks. An open concern notifies the authoring agent. |
| Merge commit, squash, rebase | Do not exist | A `land` is always a change with a single parent. |
| GitHub Actions | `check`, `[verify]` and `@verde` | `check` runs on every `land` and is cheap; `[verify]` runs on the server after landing. There are no YAML workflows. |
| Green CI status | `@verde` and `@verde-completo` | Markers that point to the last `@N` that passed verification. See [Swarm, verification and approvals](/ayuda/enjambre). |
| Branch protection and CODEOWNERS | Protected zones | A `land` that touches a zone stays pending until a person approves it. They are declared in `jig.toml`. |
| Releases and tags | Fixed markers and Releases | A fixed marker does not move (like a tag); a release rests on one and freezes its notes. See [Trunks, markers and releases](/ayuda/versiones). |
| Issues | Issues (`/{org}/{project}/issues`) | With a board and milestones. `fixes #12` in the reason closes the issue: when the change is covered by green if tests run on their own; otherwise, on landing on the trunk. |
| Projects | None | The Issues board and the roadmap cover planning; there are no custom organization fields or views. |
| Discussions | Discussions | See [Discussions](/ayuda/discusiones). |
| Forks | Forks | A copy with the same history, within the same installation. See [Forks](/ayuda/derivados). |
| Stars and watch | Stars and Watch | See [Discovering projects, stars and watching](/ayuda/descubrir). |
| Organizations, teams and roles | Organizations, roles and visibility | See [Permissions, roles and visibility](/ayuda/permisos). |
| Personal tokens | jighub tokens | For the API; see [Tokens](/ayuda/tokens). |
| Webhooks | Webhooks | To notify an external CI or chat when a change lands. |
| Git blame | `jig blame` and the “why” of each line | Each line carries the agent, the `@N` and the reason it landed with. See [line-by-line authorship](/ayuda/autoria). |

## What does not exist or is different

- **There is no pull request before merging.** A `land` goes into the trunk as soon as it compiles and passes `check`. Review comes afterwards. The only thing that waits before landing is protected zones, and only if the project declares them.
- **“Merge first, test later.”** Long tests slow nobody down: the server runs them on the trunk. If something fails, the server finds the culprit and reverts its change; the revert stays in history with its reason. A reverted change comes back to your folder with `jig reapply @N`.
- **No merges, no graph.** There are no merge commits or history with two parents. When you upload your repository, git merges are flattened into a single change.
- **No branches.** For long, isolated work, the usual thing is to split it into small changes that land often. When that is not enough (maintaining an earlier release, for example), there are additional named trunks, which are created and closed on the Trunks screen; see [Trunks, markers and releases](/ayuda/versiones).
- **History is not rewritten.** There is no `amend`, no `push --force`, no interactive rebase. A mistake is fixed with another change.
- **No YAML workflows.** The [wiki](/ayuda/wiki), [packages](/ayuda/paquetes) and [dependency alerts](/ayuda/dependencias) are there. To automate something when a change lands, use webhooks.
- **CODEOWNERS only suggests reviewers.** It does not protect paths: protected zones are declared again in `jig.toml` (below).

## Bringing your code

The server does not download repositories from elsewhere: you upload the code from your computer, with its history. In [New project](/nuevo) leave **I'll upload a repository I already have** checked; on creating it the commands appear. One change lands per commit of the branch you are on, with git's author and message; merges are flattened.

**Lane names.** If the project already carries history made with jig, an organization owner afterwards links, in [Settings > Your work > Authorship](/ajustes/autoria), each lane name with its account: check the names, choose the account and link. The history is older than the accounts and the name alone proves nothing: without the link you do not see “@…'s agent” and whoever answers for the agent cannot withdraw what a protected zone holds back.

The project's **Getting started** screen gives you the exact commands and, if it is missing, a suggested `jig.toml` according to the language.

**Everything else** (issues, releases, closed pull requests) is brought afterwards, with the “Assisted migration” further down. If you only want the issues, there is also `/{org}/{project}/issues/importar`.

## Keep using git in the meantime

From your computer (that is how jighub.dev is used, and any jighub that receives `jig` over the network), stay in your git repository, commit as always and use `jh`, with `jh entrar` and `jig login` done:

```sh
jh subir .
jh bajar . --git
```

`jh subir` takes your new commits to jighub and `jh bajar --git` brings into your branch what landed there. If both sides moved on, `jh subir` forces nothing: first `jh bajar . --git` and then `jh subir .`. jighub is not a git server: do not `git push` or `git clone` against its address. [Using jighub without leaving git](/ayuda/usar-sin-dejar-git) tells the whole story.

**Only on the server machine.** If you work on the same machine where `jigd` runs (a server of yours), jig also talks to git through the `git-remote-jig` bridge, which comes in `~/.jig/bin`. It does not work against a remote server:

```sh
export PATH=~/.jig/bin:$PATH
git clone jig::my-project
```

Inside the clone, `git push origin main` lands **one `land` per commit**, with its `check` and its later verification:

```sh
git fetch origin
git rebase origin/main
git push origin main
```

- Only the `main` branch exists. The server keeps a git mirror with one commit per `@N`, with the reason and jig's data as trailers (`Jig-Tx`, `Jig-Agent`...).
- A `push` only moves forward on the last `@N` you saw: if the trunk moved on, run `git fetch` and `git rebase origin/main` first.
- A rejection (`check` fails, there is a conflict or the zone requires approval) comes back as `remote rejected` with jig's message.
- A jig working folder is not a git repository: do not use `git` inside it.

## Moving a team with agents, step by step

1. **One person prepares the machine.** They install `jig` and `jigd` and check that `jigd` is running with `jig health`.
2. **Upload the project**: in [New project](/nuevo), leave **I'll upload a repository I already have** checked, upload it with its history and open its “Getting started”.
3. **Create the organization and the roles.** Whoever leads is maintainer or owner; whoever lands changes, contributor; the rest, reader. See [Permissions, roles and visibility](/ayuda/permisos).
4. **Register the agents.** In [Settings, Agents](/ajustes/agentes) create one account per agent: it always hangs from an owner. The account name is the value of `JIG_AGENT` with which that agent lands changes, and so its changes count for it. See [Agents and owners](/ayuda/agentes).
5. **Install the agent kit** once per machine (a person does it, not an agent):

   ```sh
   jig agent-kit install --global
   ```

   Also, `jig start` installs in each working folder, outside the trunk, the instructions and hooks for Claude Code.
6. **Write `jig.toml`.** Put the cheap stuff in `check` (compile, a linter) and the full suite in `[verify]`. It replaces your GitHub Actions workflows. If the project has none, “Getting started” suggests one.
7. **Declare the protected zones** where you had CODEOWNERS or branch rules: migrations, money, security. A `land` that touches them stays pending until a person approves it:

   ```toml
   [approval]
   commands = ["check", "test"]

   [[approval.zones]]
   name = "migraciones"
   paths = ["migrations/**"]
   ```

   Check a path with `jig zones <path>`.
8. **Have each agent use this cycle.** Every agent exports its name, asks for a folder, works only in it and lands its change:

   ```sh
   export JIG_AGENT=nombre-del-agente
   jig start "describe la tarea" --project my-project
   jig land "por qué lo haces"
   jig release
   ```

9. **Live side by side for a while.** Those who keep using git use `jh subir` and `jh bajar --git` (above). When everyone is on jig, archive the GitHub repository so nobody pushes there out of habit.
10. **Review the new flow.** Look at the project's [Trunk](/ayuda/tronco) and [Swarm](/ayuda/enjambre): who is working, what landed, what is green and what was reverted.

## From git to jig: command table

They are all in the jig CLI (`jig help` lists them). Those that ask about history require `--project <project>` if outside a working folder there are several projects.

| With git | With jig | Notes |
|---|---|---|
| `git clone` | `jig start "tarea" --project p` | It gives you a working folder; the first line of the output is its path. To only read: `jig export --project p carpeta`. |
| `git checkout -b rama` | `jig start "tarea" --project p` | There are no branches: the folder is your workspace. |
| `git status` | `jig status` | Inside your folder: what you have, conflicts and distance to the trunk. |
| `git diff` | `jig diff` | Your draft against its base. `jig diff @N` is a change; `jig diff @A..@B`, the net difference between two points. |
| `git add`, `git commit` and `git push` | `jig land "why"` | It merges with the trunk and lands as `@N`. A long note: `--notes -` from standard input. |
| `git pull --rebase` | `jig sync` | Brings the new trunk changes into your folder. |
| Resolving a conflict and `git add` | `jig resolve <path>` | After editing the ranges marked with `<<<<<<<`. |
| `git log` | `jig log --project p` | Filters: `--path <path>`, `--agent <a>`, `--since 2h`. |
| `git show` | `jig show @N` | With `--diff` it brings the diff per file. |
| `git blame` | `jig blame <path>` | With `--follow` it follows renames. |
| (does not exist) | `jig why <path>:<line>` | The reason that line landed with. |
| `git grep` | `jig search "pregunta" --code` | Search by meaning, local. For exact text `rg` still works. |
| `git tag v1.0` | `jig mark create v1.0 @N --fixed "motivo"` | Fixed marker. With `--moving` it is one that is moved by hand. |
| `git archive` | `jig export @N carpeta` | `jig export --green carpeta` exports the last green one. |
| `git stash` and `git reset` | `jig photos` and `jig undo <photo>` | jig takes snapshots of your folder; `undo` goes back to one. |
| `git revert` | The server does it | If a change breaks green, the server reverts it. `jig reapply @N` brings it back to your folder. |
| `git branch -d` | `jig release` | Frees your folder when you finish. `jig land` does not free it. |
| `git remote add` and `git clone url` | `jh subir .` and `jh bajar . --git` | Your git repository stays as it is. `git clone jig::p` only on the server machine; see above. |
| Waiting for a required reviewer's approval | `jig approvals` | Only for protected zones: the `land` comes out pending (code 6) and `jig approvals` says when there was a decision. |

## Assisted migration

If the source is GitHub, use [Migrate from GitHub](/migrar/github) (also linked from [New project](/nuevo)). It goes to a project that already exists. Upload the code first, so that releases and pull requests hang from their `@N`. A single screen brings, in this order:

1. Labels and milestones.
2. Issues, with their comments, labels and milestone.
3. Releases, tied to the `@N` of their tag.
4. Closed pull requests. A merged one hangs from the `@N` where its code landed, with its description and conversation; one closed without merging (or whose commit is not found on the trunk) remains as a closed issue with the label “pull request”.
5. Open pull requests (and open GitLab merge requests), from every source: they come in as proposals, with their description, comments and the link to the original. They are signed by whoever wrote them there, with no account here: nothing is merged or run by itself, their reviews come in as comments (not as approvals) and nobody is notified. If you are their author at the source, or it was migrated without a token (or with a project, group or access token, which isn’t a person’s), your approval doesn’t count as someone else’s. One that can’t be brought (it targets another branch, its starting point isn’t on the trunk, it changes too much, it carries links or submodules, or the project’s key check stops it) stays as an open issue and says why.

You need an `organizacion/repositorio` address and, for private repositories or to avoid hitting the API limit, a GitHub token with read permission (it is stored encrypted and deleted when finished). If it is interrupted, it resumes where it left off; repeating it duplicates nothing.

If you come from GitLab, use [Migrate from GitLab](/migrar/gitlab): it brings the same, with merge requests (`!N`) instead of pull requests. It works for `gitlab.com` and for your own installation (its https address under **GitLab server**). The project is written as `grupo/proyecto` or `grupo/subgrupo/proyecto`, and the token, read-only, with `read_api` permission. Confidential issues and merge request approvals are left out.

### Which token to create

Without a token only public repositories are visible, and the source throttles requests. The token is pasted into the web form: `jh migrar` and MCP do not carry tokens. The minimum is enough:

| Source | Which token | Permissions |
|---|---|---|
| GitHub | Fine-grained (Settings, Developer settings), only for that repository | Read-only on Issues, Pull requests, Contents (releases and their files) and Discussions. Metadata comes on its own. For each issue's state in Projects, also the organization's Projects |
| GitHub | If you prefer a classic one | `repo` (careful: it can also write) and `read:project` for Projects |
| GitLab | Personal or project access (with Reporter role or higher) | `read_api` |
| Gitea or Forgejo | Read-only | Repositories, issues, organizations and users |
| Bitbucket Cloud | Atlassian API token or access token | Read repositories and pull requests |

If the token lacks a permission, the migration stops and says so; add it and press **Resume** with the token: what was already brought is not repeated. When it finishes, revoke the token at the source.

### What is not brought

- **Other branches.** Upload the main one. Git tags stay as markers on their `@N` (`jh subir` and `jh migrar … github`), and those with no `@N` holding exactly their content are named when it finishes.
- **Symbolic links that leave the project.** jig does not keep them: `jh subir` names them before uploading and, if the upload is rejected because of them, says how to remove them from the history.
- **The content of Git LFS and submodules.** `jh subir` says how to bring each one.
- **What configures the repository:** Actions workflows (the files arrive, but are not run), secrets and variables, branch protection, webhooks, deploy keys and applications.
- **People:** members, teams and permissions. Invite them before migrating: an issue assignee is only set if there is an account here with the same username and access to the project; otherwise it is noted in the text.
- **GitHub Projects:** for each open issue, the column, due date and estimate; the other fields are written at the foot of the description. Its views and automations do not come.
- **The GitHub wiki** goes separately: it is another repository. Clone it with `git clone https://github.com/owner/repo.wiki.git` and upload it with `jh pagina importar org/proyecto repo.wiki`.

### Before deleting the old repository

1. Check that the migration finished and read its notes, under **What wasn’t linked**.
2. Look on the same page at **What still points to the source** (or `jh migracion ver org/proyecto ultima`): these are the addresses that stop opening once you delete.
3. That report does not look at the code. Search it yourself: `jh buscar "github.com/owner/repo" --proyecto org/proyecto`.
4. Keep a full copy, with all its branches and tags: `git clone --mirror https://github.com/owner/repo.git`.
5. Better to archive the old repository instead of deleting it: it stops accepting changes and its addresses keep opening.

## Where to go next

- [What jighub is](/ayuda/empezar) and [Connect jig to this installation](/ayuda/conectar-jig).
- [Trunk, @N, green and revert](/ayuda/tronco): the model that replaces branches.
- [Review, approvals and proposals](/ayuda/revision): how you review without a pull request.
