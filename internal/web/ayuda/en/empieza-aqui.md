---
titulo: Start here
resumen: If you were invited: create your account, bring the team's project or upload your repository, and deliver your first change.
grupo: Empezar
orden: 0
solo: remoto
---

Follow the steps in order. You need a Mac with Apple Silicon (not Intel) or Linux x86_64 with Ubuntu 24.04 or newer; to upload something of yours, its folder: with Git (you need `git`), with jig or with no version control at all.

On Windows, everything is done inside WSL2: open PowerShell as administrator, run `wsl --install`, restart, open "Ubuntu" and carry on there. Install whatever is missing with `sudo apt install git curl` and keep your repository inside Ubuntu (on `/mnt/c` it is much slower).

In the commands, replace `my-user` with your username and `my-project` with your project name, both in lowercase.

## If you were invited to an existing project

You don't need to upload anything or have an agent. Do this:

1. Create your account or sign in (step 1) and press **Accept** on the invitation page.
2. Install jig and sign in (step 3).
3. Bring the project (step 5). On its page, **Download** and **Work on your machine** shows the commands with its name already filled in.
4. Take a task: open an issue and press **I’ll take it**.
5. Ask for a folder, work in it and deliver from there with `jig land "closes #12: why"`, with the issue number. Then `jig release`.
6. What you landed shows on the [Trunk](/ayuda/tronco) with its `@N` number. Reviews of your work arrive in [Notifications](/avisos).

If the project doesn't appear or `jig clone` says you don't have access, you still need to press **Accept** or be given the role.

## 1. Create your account

{{cuenta}}

## 2. Create the project

{{crear}}

The project starts empty and its page shows you the commands to upload your code, with its name already filled in.

## 3. Install jig and sign in

jig is the version control jighub uses. Install it on your computer:

```sh
{{instalar}}
```

```sh
{{ruta}}
```

That second line only lasts for this terminal. So you don't have to repeat it, add it to `~/.zshrc` (zsh) or `~/.bashrc` (bash; on a Mac, `~/.bash_profile`); in fish it is `fish_add_path ~/.jig/bin`. Then sign in with your account:

```sh
{{entrar}}
```

It gives you a code. Approve it in [Connect a machine](/dispositivo): choose **All where you have a role**, leave **Land changes on the trunk** selected and press **Approve**. You may be asked to confirm it's you first.

## 4. Upload your project

Upload before landing any change: a project that already has files doesn't accept the upload. Follow what matches your folder.

### If it uses Git

Run this inside your repository's folder:

```sh
{{orden_subir}}
```

It uploads the branch you are on, with its history. Keep your git repository, don't delete it. Continue at step 5.

### If it uses jig, or no version control

Without version control, first, inside the folder: `jig init --project my-user.my-project`.

From the folder, look at what it is going to upload:

```sh
{{orden_ensayo}}
```

The report gives an id. Use it to upload, replacing `ID` with it:

```sh
{{orden_push}}
```

It uploads everything, with its history: key files (`.env` and the like) can get in; only those stopped by the project's `[scan]` rules are left out. After that, the project only receives what you upload with `jig push`, so skip steps 5 and 6. To send new work, land the changes in your jig (`jig start` gives you the folder and `jig land` lands them; editing the original folder doesn't change what gets uploaded) and repeat the command without `--confirm`.

## 5. Bring the project

Once per project:

```sh
{{clonar}}
```

Nothing appears in the folder you are in: the copy stays inside `~/.jig`.

## 6. Put an agent to work

Any agent that can run commands in your terminal will do, such as Claude Code or Codex. It works with the permission you gave in step 3, so open it on the same computer. Before opening it, in that terminal:

```sh
{{ruta}}
export JIG_AGENT=my-agent
```

It signs its changes with that name. Now paste this to it and replace the task with yours:

```text
Work on my project my-user.my-project. Use jig, not git.
1. Ask for your folder:
   {{orden_carpeta}}
2. Work only inside the folder you end up in.
3. When you finish, from that folder: jig land "why you are making the change"
4. Then: jig release
The task: describe what you want here.
```

For another task, the agent asks for another folder with the same command.

## 7. See what it did

Open your project at `{{sitio}}/my-user/my-project`. The [Trunk](/ayuda/tronco) shows each change with its `@N` number, its reason and who made it. While the agent works, you can watch it in the [Swarm](/ayuda/enjambre).

{{pruebas}}

If you also want it to read and open issues, comment and propose changes, [connect it to jighub](/ajustes/conectar).

To have it work through issues, review or look after dependencies, copy [three example agents](/ayuda/agentes-ejemplos).

## 8. Invite your team

In your project, **Settings > Who can > Access**: create an invitation link, choose **Contributor** and send it however you like. Each link works for one person and expires after 7 days. Whoever opens it creates their account, presses **Accept** and follows the section [If you were invited to an existing project](#if-you-were-invited-to-an-existing-project).

{{atajo_jh}}

## How much fits

{{topes}} {{espacio}}

With the default plans, a free account allows 10 projects in your personal space. All the limits are in [Limits](/ayuda/limites).

## If something fails

- **`command not found` when typing `jig`:** the `PATH` line from step 3 is missing.
- **You already had jig:** the installer doesn't change it. Update it with `{{actualizar}}`.
- **The token doesn't have the scope:** check that the name is in lowercase and run `jig login` again.
- **`non_fast_forward` when uploading:** the project already has something. Create another one with the box in step 2 checked.
- **Files are missing:** files that are too large and generated ones don't get in, nor key files (`.env`, `*.pem`…) that the project's `[scan]` rules or your version of jig don't allow. The upload goes on without them and the command names them; if a key was in git, change it.
- **Nothing gets uploaded:** a shallow clone (`--depth`) won't do.
- **The upload is cut off:** repeat the same command; what was already sent is kept for 24 hours.

There are more errors in [Bringing a repository](/ayuda/traer-repositorio).
