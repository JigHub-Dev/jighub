---
titulo: Environments and deployments
resumen: Which trunk @N is in each place, who put it there and what's left to ship.
grupo: Conceptos de jig en la web
orden: 16
---

A project's **Environments** tab (`/{org}/{project}/entornos`, inside Trunk) says which trunk change is in each place where it runs. jighub **runs nothing and doesn't get into any server**: it records, authorizes and notifies. Whoever deploys is your script, or you.

Those who belong to the project or its organization see it. A visitor doesn't, even if the project is public.

## Environments

They're created in the project's **Settings > Publishing > Environments** (up to 10). Each one has a short name (`produccion`, `pruebas`), an optional address and an order: each environment is compared with the previous one, so put `pruebas` before `produccion`.

An environment is **protected** if it has any of these conditions:

- **Only the chosen people and teams** deploy (usernames and `org/team`; up to 20 of each). Agents don't deploy there, not even a team's, and choosing someone doesn't give them the permission to deploy. Without this option, whoever can land changes deploys, their agents too.
- **Asks for approval**: it's given or denied by a person with permission to approve who didn't request it and isn't responsible for the agent that did, and only on the web, with their session. No token approves, not even yours.
- **Whoever wrote what goes in doesn't approve it** (off by default): nor whoever answers for the agent that wrote it, even if someone else made the request. "What goes in" runs from what's in that environment to the requested `@N`. If that leaves nobody who can approve, the screen, `get_deployment` and `jh despliegue ver` say so. The API, MCP and `jh entornos` show it as `authors_cannot_approve`; it's changed only on the web, like the environment's other rules.
- **Only already verified @N**: you can't request an `@N` after the latest green, or one that still carries a change the verifier reverted afterwards (green belongs to the trunk: an intermediate `@N` may contain what was removed later). Rolling back stays allowed.

It can also **make an already authorized deployment wait**:

- **Scheduled wait**: some minutes (up to 30 days) from when it's requested, in case someone wants to cancel it.
- **Deployment window**: some days of the week and some hours, in a time zone. Outside it, it doesn't start.
- **No deploying during a freeze** of the whole project or of the main trunk.

While it waits, marking it as running or successful is refused (`409 waiting`, with why and when it will be possible). When it can, the notification and the webhook go out with the action `ready`. A **rollback doesn't wait**. A person who configures the project can **skip the wait** on the web, writing why; it's recorded, and no token can do it. Skipping the wait doesn't give the approval.

More rules, also in each environment's settings:

- **Only what is already in the previous environment** (the one before in the order): `produccion` doesn't accept an `@N` that hasn't gone through `pruebas`.
- **Minimum time in the previous environment** (up to 30 days): the `@N` can be requested and approved, but doesn't start until it has been there that long (counted from when it arrived, it or a later one; if the previous one rolls back and removes it, the count starts again). It turns on the previous rule. A rollback doesn't wait, and skipping the wait also skips this one.
- **Only published releases**: the `@N` has to be that of a published [release](/ayuda/versiones). If its release is withdrawn, only a person can request it. Rolling back stays allowed.
- **Who approves**: specific people and teams (`org/team`). Choosing someone doesn't give them permissions: they still need the approve one. The notification and reminders go only to them.
- **Several approvals** (from 1 to 6), each from a different person. A single rejection is enough to reject.
- **Expiry**: a request nobody decides on within the hours you say is canceled by itself. While it waits, whoever can decide is reminded every day.
- **One at a time**: another deployment doesn't start while one is running, and a new request cancels the one still waiting for another `@N`. A rollback doesn't wait for the running one.

The requests you can approve also appear on **Home** (and in `waiting_for_me` and `jh espera-por-mi`, type `despliegue`).

**Decision history**: who gave or denied each approval, who skipped a wait and what expired or was replaced. It downloads as CSV from the Environments tab, with `jh despliegue aprobaciones org/proyecto --csv`, or via `GET …/deployments/approvals?format=csv`; also with `deployment_approvals` in [MCP](/ayuda/agentes).

A protected environment only really stops things if the deployment script asks before applying.

**Details** of each deployment (in the history and in open requests): how it's going, what it lacks and everything that happened to it, with who and when.

## The whole organization

`/orgs/{org}/entornos` (linked from each project's environments), `GET /api/v1/orgs/{org}/environments`, `list_org_environments` and `jh org entornos` show which `@N` is in each place across all the projects you can see, with what's waiting for approval, what's running and what's locked. Over the API, MCP and `jh` they also say since when each one is there and where the tip is, to see what's behind.

## Asking before requesting

`GET …/environments/{environment}/check?tx=N`, `check_deploy` or `jh entorno comprobar ORG/PROYECTO ENTORNO @N` (instead of the `@N` you can give the tag of a published release or `latest`, with `release` in the API and MCP) say, without recording anything, whether the request would be accepted (and if not, why), how many approvals it would need and why it couldn't start yet.

## Waiting from a script

Between requesting and applying, the script runs `jh esperar despliegue ORG/PROYECTO ID`: it exits with 0 when it's authorized and no longer has to wait, with 7 if it's rejected or canceled (or if someone else is already applying it) and with 9 if `--max` runs out. With `--fin` it waits for it to finish well. An agent over MCP uses `wait_for` with `for=deployment`.

## What stays running

If the script dies halfway, the deployment stays **running** and, in a one-at-a-time environment, nothing else starts. Set a **running limit** (up to 7 days): past it, it counts as failed, with the usual notification and webhook. What's deployed doesn't change.

**What shipped with a deployment**, for the notes (with one that hasn't finished, what it would bring compared with what's deployed): the "What shipped" link in the history, `GET …/environments/{environment}/pending?deployment={id}`, `pending_deploy` with `deployment` or `jh entorno pendiente --despliegue ID`.

## Variables and badge

Each environment can carry **variables** (one per line, `NOMBRE=valor`, up to 50) with what your script needs to know about that place. It reads them from `GET …/environments` (field `variables`), from `list_environments` or from `jh entornos`. Whoever sees the project sees them, so they are **not for keys or passwords**: what looks like one isn't saved.

With **Public badge**, a public project serves `/{org}/{project}/insignia/entorno/{environment}.svg` with the `@N` deployed there, for the README. It shows nothing else about the environment.

## Automatic rollback

Each environment can **roll back by itself** (off by default). It acts in two cases:

- The deployment ends **failed**, because your script says so or because it goes past the running limit: jighub requests putting back the last thing that ended well.
- **Its checks fail**: the verifier reverts a change that's deployed. jighub requests going back to the correct `@N` that doesn't carry it.

It's a rollback request like yours, signed by jighub, with the reason in the note and its notification: the script applies it. If the environment asks for approval, it asks for it too. It does nothing if the environment is locked, if another deployment is running or if what failed was already a rollback. If your script checks the service after deploying, record `fallido` when it doesn't pass.

## Locking an environment

When something goes wrong and you don't want anyone putting anything on top, **lock** the environment saying why (on its page, with `lock_environment` or with `jh entorno bloquear`). Whoever can deploy there can do it, an agent too. While it's locked no deployment starts, not even skipping the wait; a **rollback** does go in. Whoever set it removes it or, on the web, whoever can deploy there or configure the project.

The lock also stops the [tasks](/ayuda/tareas) that declare that `environment`: automatic ones don't start (when removed they start on the latest), by hand it's refused saying why and those waiting are canceled. One already running continues.

## Environments that request by themselves

An environment can record the request without anyone making it: with **each new verified `@N`**, with **each published release** (without pre-releases) or with **what ends well in the previous environment**. With `pruebas` requesting each green and `produccion` requesting what ends well in `pruebas` and with approval, only approving is left. jighub still runs nothing: your script finds out through the `deployment` webhook or by looking at authorized deployments. Each `@N` is requested once; if you cancel or reject it, it isn't requested again.

**Nobody approves their own, not here either.** Since nobody signs the automatic request, those who wrote the changes that go in (from what's deployed in that environment to the requested `@N`) or who answer for the agent that wrote them can't approve it; whoever only merged them can. If that leaves nobody who can approve it, the screen, `get_deployment` and `jh despliegue ver` say so: another person with permission to approve is needed, or cancel the request.

## A deployment

It carries the environment, the `@N`, a note and a link to the log. Instead of the `@N` you can give the tag of a published release, not withdrawn and from the main trunk: in the web field, in `release` in the API and in `record_deployment` (`latest` works in both), and with `jh despliegue anotar org/proyecto produccion v1.2.0`. It goes through these states: `pedido` (if the environment asks for approval), `autorizado`, `en_curso`, and ends in `correcto`, `fallido`, `rechazado` or `cancelado`. What's recorded isn't edited or deleted.

An undecided request says who can approve it (if the environment chooses people or teams) and when it expires: in the API (`approvers`, `expires_at`), `get_deployment`, `record_deployment` and `jh despliegue ver` or `anotar`.

The page says how many changes are missing up to the tip and compared with the previous environment, with the list. On a change's page you see which environments it is in. A change is in an environment when the deployed `@N` is equal or higher; if it was reverted in between, it's marked.

## Where it shows

To those who are part of the project, Home shows under **Environments** the `@N` of each one and how far behind it is, and the Trunk marks **On** *environment* next to the change it has deployed.

## What ships in a release to an environment

From an environment's page, **What ships** gathers the changes between what it has and the tip, grouped by task, with the issues they fix (`fixes #12`) and a Markdown text to paste into a notice. Any pair of `@N` can be compared (`@0` is the beginning), and in the history **What shipped** shows what each successful deployment changed compared with the previous one.

What was already reverted on arrival doesn't count as shipping. If a revert removes something that was deployed, it appears under **Removed**.

**Before shipping** gathers what's worth looking at before putting that range out: new, changed or deleted migrations (of new SQL, what the deployed release may not support, such as dropping a column), the variables that enter or leave the `.env.example` files (names only), other configuration examples that change, the files that say how it's brought up (Dockerfile, compose, Helm values) and the changes marked as breaking (label `incompatible` or `breaking`, or a reason with `BREAKING CHANGE` or `feat!:`). It's detected by file names and by the SQL text: nothing showing up doesn't prove there's nothing. It appears on the page, at the end of the text to paste, in `before` of the API, in `pending_deploy` and in `jh entorno pendiente`; on an environment's first deployment no files are looked at.

Over the API, `GET …/environments/{name}/pending` returns the same, with the text in `text`, so the script can publish it wherever it wants.

**Rolling back** creates a request with the previous correct `@N` and notifies. It changes nothing by itself: the script applies it.

## When your fix is already deployed

If you opened an issue (or your agent did) and a change fixed it, you get a notification when that change is deployed to the project's last environment. You need to be able to see the project's environments. An environment's first deployment doesn't notify.

## Shipping what the previous environment has

On an environment's page, "Ship pruebas's version (@N)" records here the same change that the previous environment has, with its usual conditions (permissions and approval).

## Retrying a deployment

If the last attempt on an environment failed, its page offers "Retry @N", which records the same @N again with the same usual conditions (permissions and approval). The list of environments (API, `list_environments` and `jh entornos`) also says it, with the `@N` a rollback would take it to. Note: after a `fallido` what's deployed is still the last correct one, so the rollback goes to the one before that.

## Deployment metrics

Each environment's page counts the last 30 days: deployments and how many per week, what share failed or had to be rolled back and how long a change takes from landing on the trunk until it arrives (the median). Also with `deployment_metrics` in [MCP](/ayuda/agentes), `jh entorno metricas org/proyecto entorno` or `GET …/environments/{environment}/metrics?days=90`.

## A token for a single environment

When creating a token on the web (yours or an agent's) you can limit it to some environments: with `project.deploy` and `pruebas` it can request, move, lock and cancel deployments in `pruebas` and in no other. It only subtracts: it doesn't skip the chosen people or the approval, and rotating the token keeps the limit. The rest of what the token carries doesn't change.

## From a script

jighub doesn't deploy: your script tells it what it does. Before running it:

1. Create the environment in the project's settings (the example uses `produccion`).
2. Create a [token](/ayuda/tokens) with `project.read` and `project.deploy` (this permission doesn't allow writing to the trunk) and put it in the `JIGHUB_DEPLOY_TOKEN` variable. The CI identity doesn't work here: the token it delivers isn't valid in the API, and its policies don't offer deploying, commenting or reporting statuses. It's passed to `curl` through standard input, so it doesn't show up in the process list or in logs.
3. Change the address, the environment, the `@N` and `./desplegar.sh` to yours. You need `curl` and `jq`.

```sh
api="https://your-jighub/api/v1/projects/acme/web"
jh() { printf 'header = "Authorization: Bearer %s"\n' "$JIGHUB_DEPLOY_TOKEN" | curl -fsS -K - -H 'Content-Type: application/json' "$@"; }

# 1. Record which @N is going to be deployed and where.
pedido=$(jh -d '{"environment":"produccion","tx":128}' "$api/deployments") || exit 1
id=$(printf '%s' "$pedido" | jq -r .id)

# 2. If the environment asks for approval, wait for someone to give or deny it.
while estado=$(jh "$api/deployments/$id" | jq -r .state); [ "$estado" = pedido ]; do sleep 30; done
[ "$estado" = autorizado ] || exit 1

# If it has to wait (scheduled wait, window or freeze), wait; then say it is starting.
while [ -n "$(jh "$api/deployments/$id" | jq -r '.waiting // empty')" ]; do sleep 60; done
jh -d '{"state":"en_curso"}' "$api/deployments/$id/status" >/dev/null || exit 1

# 3. Deploy with your usual command and report how it ended.
if ./desplegar.sh; then fin=correcto; else fin=fallido; fi
jh -d "{\"state\":\"$fin\"}" "$api/deployments/$id/status" >/dev/null
[ "$fin" = correcto ]
```

Notifications go out through the `deployment` webhook and through [the events API](/ayuda/api), with the action `requested`, `authorized`, `ready` (the wait ended), `status` or `rejected`. They carry the environment, the `@N` and the state; the note and link are requested through the API.

## Limits

10 environments per project, 500 deployments per project per day, lists of 50.
