---
titulo: Using jighub without leaving git
resumen: Keep working in git, upload what is new with one command and bring down what was done in jighub with another.
grupo: Empezar
orden: 11
---

You can try jighub without changing how you work: you commit in git as usual and, whenever you like, you upload what is new or bring down what landed in jighub. Your repository and your GitHub or GitLab stay as they are. You need `git`, `jig` (with `jig login` done) and [`{{terminal}}`](/ayuda/terminal), and your jighub must accept `jig` over the network.

## Uploading

```sh
{{terminal}} subir .
```

The first time it creates the project in your personal space, private, with the folder's name, and uploads the history of the main branch (`main` or `master`; for another one, `--rama`). Before that it checks the limits: if something does not fit, it creates nothing and says what to do. `--dueno`, `--nombre`, `--visibilidad` and `--rama` change the defaults.

The following times, the same command sends only the new commits and says how many, to the same project and from the same branch (it is noted inside `.git`). If you are on another branch, it does not upload it unless you name it with `--rama`. To have your CI do it so nobody has to remember, see [Keeping jighub up to date from git](/ayuda/git-al-dia).

To look without uploading anything:

```sh
{{terminal}} subir . --estado
```

If you have several repositories in a folder, `{{terminal}} subir-varios ~/code` shows what it would upload from each one and what does not fit, without creating anything; with `--si` it uploads them all. The full story is in the help page “Bringing a repository from your computer”.

## Bringing down what was done in jighub

```sh
{{terminal}} bajar . --git
```

Without `--git`, `{{terminal}} bajar CARPETA` does not touch git: it downloads the project into a jig folder, or updates it if it already is one.

Someone, or an agent, may have landed changes in jighub. `{{terminal}} bajar --git` puts them as new commits on top of your branch, with their author and message. It rewrites none of your commits, so afterwards you can `git push` to your GitHub or GitLab as usual.

It touches nothing, and tells you what to do, in these cases:

- **You have uncommitted changes.** Commit them, or set them aside with `git stash push` and get them back with `git stash pop`.
- **You both changed the same lines.** It says in which files and gives the `git cherry-pick -x` to combine it by hand. Keep the `-x` option: with it `{{terminal}}` knows that change is already in jighub.
- **You are on another branch** than the one you uploaded.

`{{terminal}} bajar . --git --estado` only says what is new on each side. To do so, it leaves jighub's history in `jighub/main` (`git log jighub/main`) without moving your branches. It needs git 2.38 or later.

## If both sides moved on

`{{terminal}} subir` forces nothing: it shows what is new on each side. First you bring down and then you upload:

```sh
{{terminal}} bajar . --git
{{terminal}} subir .
```

When you upload, your commits land in jighub on top of what was there, with their message. Your repository does not change. If you resolved a conflict by hand and they no longer fit one by one, they land together as a single change, and the command says so.

## Getting the history out in git

`jig --server DIRECCION --project PROYECTO git export CARPETA` leaves in that folder a git repository with the main trunk, one commit per change. Repeating it only adds what is new. With `--push REMOTO` it also sends it to another git with your credentials, without forcing.

If you would rather have the project send it on its own, see [Sending the code to another git](/ayuda/espejo-saliente).

## What you cannot do

- jighub is not a git server: you cannot `git push` or `git clone` against its address.
- Nothing is automatic on your side: what you send to GitHub does not reach jighub until you run `{{terminal}} subir` again, and what is in jighub does not reach your git until you run `{{terminal}} bajar --git`.
- History is not overwritten. If you rewrite commits you already uploaded, the upload is rejected.
- It uploads one branch, to the main trunk. Git tags do not travel with the code. Where you can migrate from GitHub, its tags arrive when you bring over the releases.
- Each merge lands as a single change.
- The ids of `git export` are not yours: in jighub the history starts at the empty project. That is why you use `{{terminal}} bajar --git` and not `git pull` or `git merge` with that history.
- Submodules are left out (when bringing down, yours are not touched). Only the pointers arrive from Git LFS.
- A project that requires review does not accept history uploads.
- Pull requests and issues do not come with the code. More in [From GitHub to jighub](/ayuda/de-github-a-jighub).
