---
titulo: Keeping jighub up to date from git
resumen: Have your CI, or your own `git push`, upload what is new to jighub without anyone having to remember.
grupo: Empezar
orden: 12
---

If you keep working in git, jighub catches up with `{{terminal}} subir` (see [Using jighub without leaving git](/ayuda/usar-sin-dejar-git)). Here are the recipes so that your own `git push` or your CI does it. jighub does not connect to your repository or run anything of yours: everything goes out from the machine that uploads.

## From your machine, on every git push

The shortest way if you do the uploading: once the repository has been uploaded with `{{terminal}} subir .`,

```sh
{{terminal}} gancho instalar
```

From then on, every `git push` to a named remote leaves a `{{terminal}} subir` of the branch you pushed running in the background, with your `{{terminal}}` and `jig` session. `{{terminal}} gancho quitar` removes it.

- The push neither waits nor fails because of this. The upload starts when your copy sees the branch on the remote (up to 10 minutes): if git rejects the push, nothing is uploaded.
- Whatever happens is left in `.git/jighub/gancho.log`. If the upload fails (for example, because jighub has changes your branch does not have), the next `git push` warns you.
- It is a `pre-push` hook of that repository on that machine: it does not travel with it, and each person installs their own.
- It does not overwrite a `pre-push` you already have, or write into the `core.hooksPath` folder (husky and the like): in both cases it gives you the line to add yourself.
- Merging on your git server's web does not go through your machine: for that, the CI.

## With your CI: first, once

1. **The project.** Upload it once with `{{terminal}} subir .` from your machine, or create it in [New project](/nuevo) checking **I'll upload a repository I already have**. CI does not create projects: that way a misspelled name fails instead of creating another one.
2. **An agent for CI**, in [Settings, Agents](/ajustes/agentes) or in the organization's **Agents > Agents**, with the contributor role in that project. See [Agents and owners](/ayuda/agentes).
3. **A token for that agent**, from its page, with `project.read` and `project.land` and limited to that project. It is shown only once: save it as a CI secret. It expires (30 days if you do not say otherwise, 90 at most): jighub warns beforehand, and you have to change the secret.

There is no need for `{{terminal}} entrar` or `jig login` in CI, or to approve anything in the browser on each run.

## GitHub Actions

Save the token in the repository's `JIGHUB_TOKEN` secret and put this file in `.github/workflows/jighub.yml`:

```yaml
name: jighub
on:
  push:
    branches: [main]
concurrency:
  group: jighub
jobs:
  subir:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      - name: Install jig and {{terminal}}
        run: |
          curl -fsSL https://jighub.example.com/install.sh | sh
          curl -fsSL https://jighub.example.com/jh/install.sh | sh
      - name: Upload to jighub
        env:
          JH_SERVIDOR: https://jighub.example.com
          JH_TOKEN: ${{ secrets.JIGHUB_TOKEN }}
        run: |
          "$HOME/.local/bin/{{terminal}}" subir . --ci --dueno my-org --nombre my-project --rama main
```

`fetch-depth: 0` is needed: you cannot upload from a shallow clone.

## GitLab CI

In Settings, CI/CD, Variables, create `JH_TOKEN` with the token, masked and protected. Then add to `.gitlab-ci.yml`:

```yaml
jighub:
  image: debian:stable-slim
  rules:
    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
  resource_group: jighub
  variables:
    GIT_DEPTH: "0"
    JH_SERVIDOR: https://jighub.example.com
  before_script:
    - apt-get update && apt-get install -y --no-install-recommends ca-certificates curl git
    - curl -fsSL https://jighub.example.com/install.sh | sh
    - curl -fsSL https://jighub.example.com/jh/install.sh | sh
  script:
    - git checkout -B "$CI_COMMIT_BRANCH"
    - '"$HOME/.local/bin/{{terminal}}" subir . --ci --dueno my-org --nombre my-project --rama "$CI_COMMIT_BRANCH"'
```

GitLab leaves the repository with no branch checked out: hence the `git checkout -B`.

## Another CI

Replace `jighub.example.com`, the organization and the project with yours. Both installers only respond if your installation hands out `jig` and `{{terminal}}`; if not, install them in the CI image some other way (`{{terminal}}` is built with Go, see [jighub from the terminal](/ayuda/terminal)). You also need `git` 2.31 or later.

- `--ci` requires `--dueno`, `--nombre` and the server (`--servidor` or the `JH_SERVIDOR` variable).
- The token goes in `JH_TOKEN`, or in a file whose path is in `JH_TOKEN_FILE`. There is no option to write it in the command.
- `{{terminal}}` neither prints nor stores it, and neither `git` nor `jig` receive it. To `jig` it gives a 5-minute token, only for that project and tied to a key that is deleted when it finishes.
- It asks nothing. `--json` gives the result as data and `--estado` only looks, without uploading.

## How it ends

| Exit code | What happened |
|---|---|
| 0 | Uploaded, or there was nothing to upload |
| 2 | The command is mistyped or is missing the destination or the server |
| 3 | There is no token, or it expired or was revoked |
| 4 | The agent or its token cannot upload to that project (also if the project requires review) |
| 5 | The project does not exist or the token cannot see it |
| 6 | Conflict: there are changes made in jighub that your branch does not have and you bring others, or the project has other content or another visibility |
| 7 | It does not fit within the limits, or `jig` rejected the upload |
| 8 | The server or the network |
| 1 | Another failure, such as `jig` missing |

With a 6, someone has to combine the two histories from their machine: `{{terminal}} bajar . --git`, `git push` and the next run uploads. Nothing is forced.

While the project is empty, if it is internal or public you have to say so: `--visibilidad internal` or `--visibilidad public`.
