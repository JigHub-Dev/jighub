---
titulo: Bringing a repository from your computer
resumen: Push a jig project, with its history, to a newly created project with jig push. Also if you come from Git.
grupo: Empezar
orden: 5
solo: remoto
---

Push a jig project you have on your computer, with its history, using `jig push`. If your code is in Git, see "Coming from Git?", at the end.

## First: a project without files

1. Open [New project](/nuevo).
2. Leave **I'll upload a repository I already have** checked (the first box). The project is born without a template, README, `.gitignore`, `jig.toml` or license.
3. When you create it, the commands appear with its name.

Push before creating or uploading anything from the web: as soon as the project has a file or a change, it can't be done anymore.

You need to be a contributor or more in the project. It isn't offered if the project is archived, if it requires review or if changes are braked right now.

## The commands

The first three are done once per computer. The push ones are run from your jig project.

{{subir}}

Change `my-org.my-project` for the name shown in your project and `ID` for the one in the report. `jig login` gives you a code you approve in [Connect a machine](/dispositivo); if you choose only some projects there, include this one.

- `--dry-run` pushes nothing: it says what would go out.
- Everything is pushed, with its history. Key files (`.env` and the like) **can get in**: only those stopped by the project's `[scan]` rules stay out. If they mustn't get in, take them out first; if they already did, change those keys.
- To push new changes, the same command without `--confirm`.
- Does your folder use no version control? Inside it, `jig init --project NAME`, with the name shown in your project's commands, and go on with the push commands. If `jig` warns about keys (`.env` and the like), add them to `.gitignore` first.
- The jighub project stays linked: it only receives what you push with `jig push`. To move to working in jighub, its owner unlinks it in Settings > Storage & delete > Archive, transfer or delete (since jig 308). It can't be undone.

## Coming from Git?

If your code is in a git repository, you can upload it with its history without publishing it elsewhere first. `git` and `jig` are needed.

### The command

With `jig` installed and signed in (the first three commands above), run this inside your repository's folder:

{{subir_git}}

Change `my-org.my-project` for the name shown in your project. The branch you're on is uploaded; for another, add `--branch name`.

### With a single command

With `jh` (jighub's terminal), `jh subir .` creates the project in your personal space, private, and uploads the folder. First it checks the caps: if something doesn't fit, it creates nothing and says what to do. `--dueno`, `--nombre`, `--visibilidad` and `--rama` change the defaults. It needs `git`, `jig` and having run `jig login`.

What it uploads and what it doesn't, and what it will tell you if something doesn't fit:

- **One branch**, with its history: the main one (`main` or `master`). If you're on another, it asks you to name it with `--rama`. With a detached HEAD, or a half-done rebase, it doesn't guess. The other branches with work of their own and the tags stay behind; it names them.
- **Only what's committed.** It warns about what you have uncommitted.
- **Submodules:** jighub doesn't receive their content; it tells you which they are and how to upload each one separately.
- **Git LFS:** the pointer arrives, not the file. It gives you the commands to put the content in a new commit, without rewriting history; anything over the per-file size limit does not fit and stays a pointer.
- **Names:** two paths that only differ in capitals or in Unicode form (NFC and NFD), those that aren't UTF-8 and those that go through `.git` or `.jig` don't get in. It names them and gives you the commands to upload a new, already fixed branch, without touching yours.
- **Empty repository, or a folder that isn't a repository:** it tells you how to make the first commit. Inside a repository that is higher up, it doesn't upload it without you naming it.
- **Working copies** (`git worktree`): its branch is uploaded, to the project with the repository's name.
- **Key files** (`.env` and the like) committed in git: **can get in**, and `jig git upload` doesn't name them. Only those stopped by the project's `[scan]` rules stay out.

### Many repositories at once

`jh subir-varios ~/code` looks at the git repositories in the direct subfolders of that folder (giving several paths also works) and **shows a plan without creating anything**: which would be created and with what name, which get completed, which are already up to date and which don't fit, and why. Each one goes through the same checks as `jh subir`, and before starting it says your plan's quota. With `--si` it creates and uploads:

```sh
jh subir-varios ~/code
jh subir-varios ~/code --si
```

- The projects are born private, in your personal space. `--dueno` and `--visibilidad` change that for all.
- One that fails or doesn't fit doesn't stop the others. At the end there's a summary; `--json` gives it as data.
- If it gets cut off, or after fixing what didn't fit, repeat the same command: what's already uploaded isn't repeated or duplicated, and what has new commits gets sent.
- Two folders whose names only differ in capitals are the same project for jighub: it uploads neither until you give them different names. `--lista repos.txt` reads one path per line and, if you want another name, a tab and the name.
- Working copies (`git worktree`) of the same repository count once.
- For those you cloned from GitHub, GitLab, Bitbucket, Gitea or Codeberg, it tells you the `jh migrar` command that brings their issues, labels, releases and pull requests (public repositories; a private one is migrated on the web).

### If you have its address

You can paste it into **Repository address**, in [New project](/nuevo): the commands come out with the `git clone` in front. It has to be https, without username or password. The server doesn't connect to it or keep it.

### What remains

The history remains from `@2`, because `@1` is the empty project. One change lands per commit, with git's author and message; merges are flattened. The `fixes #12` in old messages don't close issues: they stay as a mention.

The uploaded history doesn't send notifications or webhooks for each commit, nor close issues: a single notification per upload reaches whoever administers the project.

### Limits

- {{topes}}
- Everything is checked before anything gets in, and an upload goes in whole or not at all. If a single change touches something that requires a person's approval, the whole upload is rejected.
- Key files (`.env` and its variants, `*.pem`, `*.key`, `id_rsa`, `.npmrc` and the like) stay out, without stopping the upload, when the project's `[scan]` rules or your version of jig don't allow them, and the command names them. Otherwise, **they get in**: a project stops nothing while its `jig.toml` has no `[scan]`. `.env.example` always gets in. If any key was in git, change it: leaving it out of jighub doesn't make it secret again.
- A shallow clone doesn't work: fetch its history first with `git fetch --unshallow`.

If the upload gets cut off, repeat the same command: what you already sent is kept for 24 hours and only what's missing goes.

### If an error appears

jighub doesn't find out about a rejected upload: nothing gets in and the reason appears in your terminal. The [getting started steps](/nuevo) of each empty project list these cases with this installation's caps. The messages below are quoted as your terminal prints them, in Spanish.

- **«quedaron fuera»** ("were left out", not a failure): when uploading to an empty project, large files, compiled binaries and `node_modules`, `target` and `.venv` don't make the upload fail: they stay out and the command names them.
- **«el tope es»** ("the cap is") or **«tope por archivo»** ("per-file cap"): a file that is too large. Remove it from the whole history (`git filter-repo --strip-blobs-bigger-than 10M`, with the size the message says; `git filter-repo` is installed separately).
- **«el máximo por subida es»** ("the maximum per upload is") (or, with `{{terminal}}`, «se manda en un solo paquete», "is sent in a single package"): it only happens when uploading on top of changes made in jighub. Upload it in parts: `git branch parte` at a commit in the middle, upload `parte` and then your branch. A first upload has no cap on the total.
- **«un proyecto no admite más»** ("a project allows no more"): too many files. Any commit in the history counts, not just the last; current ones are counted with `git ls-files | wc -l`. Remove folders (`git filter-repo --invert-paths --path FOLDER`) or split it into several projects.
- **«entran como mucho»** ("at most … get in"): too many commits at once. First upload a branch pointing to an old commit and then yours, which sends only what's missing.
- **«es un clon superficial»** ("it's a shallow clone"): `git fetch --unshallow` and repeat.
- **Key files that «quedaron fuera»** ("were left out", not a failure): the upload goes in without them. Change the keys that were in git. To take them out of your git history too: `git filter-repo --invert-paths --path FILE`.
- **«no es un avance directo del tronco»** ("not a fast-forward of the trunk"): the project already has something (a README, a `jig.toml`, a license or some change) and your repository doesn't start from there. If it was born with files, create another one checking **I'll upload a repository I already have** and upload to that. If it's your repository, already uploaded, and changes landed in jighub afterwards, don't repeat `jig git upload`: run `{{terminal}} bajar . --git` and then `{{terminal}} subir .` ([Using jighub without leaving git](/ayuda/usar-sin-dejar-git)).
- **«el token no tiene el alcance»** ("the token doesn't have the scope", error 403), if you just created the project: run `jig login` again and repeat the upload. The permission your computer had saved is from before the project and takes up to about 5 minutes to renew itself.
- **The same error with a project that isn't new**: that name doesn't exist in jighub or you don't have permission on it. [Create it first in jighub](/nuevo) or copy the command from its getting started steps. `jig git upload` doesn't create projects.
- **«pide la aprobación de una persona»** ("requires a person's approval"): take it out of the history and land that change afterwards with `jig land`.
- **«el contenido descomprimido pasa de»** ("the uncompressed content exceeds"): it doesn't fit in the space left. Make room in Settings > Your work > Storage, or take the big things out of the history.
- **«ya se rechazó hace poco»** ("it was already rejected recently"): you repeated the same upload without changing it. Change what you upload.
