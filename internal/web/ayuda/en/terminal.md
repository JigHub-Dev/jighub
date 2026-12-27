---
titulo: jighub from the terminal
resumen: Issues, proposals, review, notifications and releases without opening the browser.
grupo: Empezar
orden: 40
---

`{{terminal}}` is jighub's terminal program. It talks to the same API as any client, so it can do what you can and follows the same rules as the web. It isn't `jig`: `jig` is the version control and `{{terminal}}` is what happens around it. The name is provisional.

## Getting it

If your installation distributes it, you install it with its address in place of `jighub.example.com`:

```sh
curl -fsSL https://jighub.example.com/jh/install.sh | sh
```

It leaves `{{terminal}}` in `~/.local/bin`, without sudo; if that folder isn't in your `PATH`, the installer says the missing line. It is updated with `{{terminal}} actualizar`. It is for macOS and Linux; on Windows, inside WSL2 (`wsl --install`).

If that address answers 404, your installation doesn't distribute it: it is built from jighub's code, which is public, with Go and a C compiler:

```sh
git clone https://github.com/jighub-dev/jighub
cd jighub
bash scripts/generar.sh go
go build -o {{terminal}} ./cmd/terminal
```

Leave the file in a folder in your `PATH`.

To complete commands and options with Tab, add to your `~/.zshrc` the line `source <({{terminal}} completar zsh)` (in bash, `source <({{terminal}} completar bash)` in `~/.bashrc`; with the bash 3.2 that macOS ships, that form loads nothing and doesn't warn: put `eval "$({{terminal}} completar bash)"` in `~/.bash_profile`; in fish, `{{terminal}} completar fish > ~/.config/fish/completions/{{terminal}}.fish`).

To avoid typing the project in every command, put `JH_PROYECTO=org/project` in the environment: it applies to commands that start with it (`{{terminal}} issues`, `{{terminal}} issue ver 12`), and what you type wins. `{{terminal}} propuesta` on its own shows that group's commands.

### Without typing the project in a jig folder

Inside a `jig start` folder, the commands that read, open, comment, edit, label or take work from the queue get it on their own: it is the jighub project linked to the folder's jig one (`{{terminal}} issues`, `{{terminal}} issue ver 12`, `{{terminal}} issue comentar 12 --texto ...`). If the command changes something, it says which project it used.

- Those that delete, land on the trunk, approve, deploy or run ask for it written out. `{{terminal}} ayuda <command>` says whether a command allows it.
- The folder never chooses the server: that follows the rules of [Several jighubs](#several-jighubs).
- If no project you can see is linked, or there are several, it doesn't guess and tells you.
- What you type wins, and then `JH_PROYECTO`. A path that looks like a project is written `./docs/api`.

### Aliases

```sh
{{terminal}} alias poner mios "issues --buscar asignado:yo"
{{terminal}} alias poner ver -- issue ver
{{terminal}} alias lista
{{terminal}} alias quitar mios
```

What you type after the name is added to the command. An alias can't be named like a command or lead to another alias. They are saved in your settings: a project you clone can't give you any. `{{terminal}} ayuda <alias>` shows the command it runs.

## Signing in and out

```sh
{{terminal}} entrar https://jighub.example.com
```

It shows an 8-letter code. Open it on [the device page](/dispositivo), check the machine's IP and name, and choose:

- If you are coming to propose a change, the **To propose changes** button (or **To propose from a fork**) ticks what you need. It approves nothing: you check what is ticked and press Approve.
- In which projects: the ones you tick or all those you can see.
- What it will be able to do. Read always goes. If you already have a role in some project, comment and propose come ticked; if not yet, nothing comes ticked. Landing on the trunk (merging, reviewing, publishing) and approving protected zones come unticked, and "all those you can see" never comes preselected.

The session appears in [Machines](/ajustes/maquinas), where it is revoked. `{{terminal}} salir` closes it from the machine itself and deletes what was saved.

Right after signing in, `{{terminal}} primeros-pasos` says what your account is missing and where each thing is done. `{{terminal}} subir` and `jig clone` also use the `jig` session: if on that machine `jig` hasn't signed in to the server yet, `{{terminal}} entrar` ends with the `jig login …` command that is missing.

## If something doesn't work

```sh
{{terminal}} doctor             # the server, the clock, the sessions, jig and jigd, where you can create
{{terminal}} doctor acme/web    # also, whether you can read and write in that project
{{terminal}} doctor .           # also, the git repository of this folder
```

It checks without changing anything: that the address answers and with which certificate it fails, that the clock isn't off (over 60 s, `jig` fails), your `{{terminal}}` session and the `jig` one, that `jig` is there, in the `PATH` and up to date, that `jigd` is there (without it, `jig clone` fails), in which organizations you can create projects and the quota left. With a project it says whether you can read it and write in it: in a private one your role in the organization isn't enough, you need one in the project. With a folder (one with a slash is written `./a/b`) it says how it stands against the project, the same as `{{terminal}} subir . --estado`. You get one line per check, with the command that fixes each problem. It works without having signed in (`--servidor <address>` checks a particular one) and with `--json` an agent reads it; it exits with 0 if there are no failures.

## Several jighubs

You can sign in to more than one (your company's and another): one session per server is kept and the access of one is never sent to another.

```sh
{{terminal}} entrar https://jighub.example.com
{{terminal}} entrar https://other.example.com
{{terminal}} quien                                   # both
{{terminal}} servidor usar https://jighub.example.com  # in the project folder
{{terminal}} avisos --servidor https://other.example.com
```

To know which one to go to, `{{terminal}}` looks, in this order: `--servidor`, the one noted for the folder (or one containing it) and, if there is only one session, that one. With several and nothing to decide, it does nothing and tells you. You make the note and it stays in your settings: a project you clone can't choose a server. `{{terminal}} servidor soltar` removes it.

## Agents

An agent doesn't sign in with a code: it uses its `jh_agt_` token, passed through a pipe so it doesn't stay in the history or the process list.

```sh
{{terminal}} entrar https://jighub.example.com --con-token < token.txt
```

To begin, `{{terminal}} guia` shows the day-to-day commands on one screen and `{{terminal}} ayuda --json` gives them all as data. On arriving at a project, `{{terminal}} proyecto ver` and `{{terminal}} ficha`; the tasks, one by one, in [Agents and responsible persons](/ayuda/agentes). And for whoever runs a whole project, from triage to closing: [Running a project using only {{terminal}}](/ayuda/llevar-un-proyecto-con-jh).

Signing out deletes the token from the machine, but doesn't revoke it: that is done on the agent's page. See [Tokens](/ayuda/tokens).

When the token has less than 7 days left, each command says so once on the error output, without touching what it prints (not with `--json` either). An agent's is renewed by its responsible person; `token rotar` changes the secret, but doesn't extend the period.

With that session, an MCP client connects without having the token in its configuration:

```sh
claude mcp add jighub -- {{terminal}} mcp
```

`{{terminal}} mcp` speaks MCP over standard input and output and forwards to `/mcp` of your session's server. `--conjuntos codigo,issues` asks only for those tool sets and `--solo-lectura`, only the read ones. It needs a personal or agent token: the session of someone who signed in with a code doesn't work on `/mcp`. So as not to close yours, sign in with the token in another folder and give it to the client:

```sh
{{terminal_var}}="$HOME/.{{terminal}}-mcp" {{terminal}} entrar https://jighub.example.com --con-token < token.txt
claude mcp add jighub --env {{terminal_var}}="$HOME/.{{terminal}}-mcp" -- {{terminal}} mcp
```

## With nobody in front

In CI, a deployment or an agent there is no need for `entrar`. Put in the environment, as the machine's secrets, `JH_TOKEN` (the `jh_agt_` or `jh_pat_` token; or `JH_TOKEN_FILE` with the path of a file that holds it) and `JH_SERVIDOR` (`https://jighub.example.com`):

```sh
{{terminal}} quien
{{terminal}} proyecto descargar team/project "@$CHANGE" --zip -o code.zip
{{terminal}} check publicar team/project "@$CHANGE" pruebas success --url "$LINK"
```

Nothing is saved to disk, the token wins over saved sessions, it isn't printed, `git` and `jig` don't inherit it and it only travels to the server in `JH_SERVIDOR`: a `--servidor` different for the command, and without `JH_SERVIDOR` it doesn't run.

## Commands

They go here by what you want to do, with a few from each family. `{{terminal}} ayuda` names them in one line per group, `{{terminal}} ayuda --todo` lists them all with their options, `{{terminal}} ayuda issue` explains a group and `{{terminal}} ayuda <word>` shows those that mention it.

### Catching up

```sh
{{terminal}} estado                                         # what's on your plate: reviewing, notifications, your proposals and issues
{{terminal}} avisos --tipo mencion --proyecto team/project
{{terminal}} aviso hecho 1234
{{terminal}} espera-por-mi                                  # what is waiting for you, first what has someone blocked
{{terminal}} retomar                                        # what you left half done
{{terminal}} eventos --desde-ahora
{{terminal}} buscar-issues "is:open asignado:yo"
```

### Finding and reading code

```sh
{{terminal}} proyectos
{{terminal}} proyecto ver team/project
{{terminal}} abrir team/project "@120"                   # the web address, to hand to a person
{{terminal}} buscar "func Open" --proyecto team/jig --ruta internal --contexto 2
{{terminal}} buscar-archivos team/project "server lenguaje:go"
{{terminal}} archivo ver team/project internal/server.go:40-80 go.mod --numeros
{{terminal}} esquema team/project internal/server.go     # functions and types, without reading the whole file
{{terminal}} simbolo team/project Abrir                  # definition and usages
{{terminal}} llamadas team/project Abrir                 # who calls it (with --a-que, what it calls)
{{terminal}} leer team/project internal/server.go --simbolo Server.Abrir   # only that function
{{terminal}} leer 'https://jighub.example.com/team/project/archivo/@120/src/inicio.go#L12-L30'
```

### Knowing who, when and why

```sh
{{terminal}} autoria team/project internal/server.go --lineas 40-80 --breve
{{terminal}} lineas team/project src/inicio.go 12-30     # which changes they went through
{{terminal}} quien-puso team/project "func Open" --ruta src
{{terminal}} quien-revisa team/project internal/server.go
{{terminal}} quien-esta team/project src/web             # before editing
{{terminal}} comparar team/project @120 @140 --diff
{{terminal}} restaurar team/project src/inicio.go @110 --ver
```

### Changing the code

```sh
{{terminal}} puedo-entrar team/project src/inicio.go
{{terminal}} archivo cambiar team/project src/inicio.go --buscar "8080" --por "9090"
{{terminal}} propuesta abrir team/project --titulo "Fix startup" --carpeta .
{{terminal}} propuesta abrir team/project --titulo "Fix startup" --base @120 --parche change.diff
{{terminal}} check publicar team/project @121 pruebas success
{{terminal}} cambio llevar team/project @121 --a v1 --ensayo
{{terminal}} revertir team/project @121                  # says what would happen; writes nothing without --confirmar
```

A proposal's patch is a unified diff made on top of the change you give in `--base`.

### Reviewing and merging

```sh
{{terminal}} propuestas team/project --buscar "is:abierta revisor:yo"
{{terminal}} propuesta resumen team/project 3            # before reading the diff
{{terminal}} propuesta diff team/project 3
{{terminal}} propuesta comentar team/project 3 --ruta src/inicio.go --linea 12 --texto "The error is missing"
{{terminal}} propuesta revisar team/project 3 --version 2 --visto-bueno
{{terminal}} propuesta falta team/project 3              # what it still needs to merge
{{terminal}} propuesta unir team/project 3 --version 2
{{terminal}} revisar team/project @121 --reparo --texto "A test is missing"
{{terminal}} cambio comentar team/project @121 --texto "corregido en @124"
{{terminal}} aprobaciones team/project
```

### Issues and planning

```sh
{{terminal}} duplicados team/project "Falla al entrar"   # before opening
{{terminal}} issue abrir team/project --titulo "Falla al entrar" --texto-de informe.md
{{terminal}} issue etiquetas team/project 12 --poner fallo,urgente --quitar duda
{{terminal}} issue depende team/project 12 --poner 3,4
{{terminal}} issue mapa team/project --hito v1           # what can be started and what is waiting
{{terminal}} issue lote team/project 1,2,5 etiquetar --valor fallo
{{terminal}} issue cerrar team/project 12 --duplicado-de 7
{{terminal}} triaje team/project --incluir sin-responsable,sin-hito   # without --incluir, without those two
{{terminal}} hoja-de-ruta team/project
```

### Conversing and documenting

```sh
{{terminal}} discusiones team/project --sin-responder
{{terminal}} discusion responder team/project 7 --texto "With version 2"
{{terminal}} buscar-wiki "despliegue"
{{terminal}} pagina ver team/project despliegue --a despliegue.md
{{terminal}} pagina editar team/project despliegue --version 3 --texto-de despliegue.md
{{terminal}} documentacion buscar "tokens"                  # this help, without a browser
```

### Sharing work among agents

```sh
{{terminal}} cola tomar team/project
{{terminal}} cola soltar team/project 12 --motivo "Access is missing" --intentado "Tried the test token"
{{terminal}} preguntar team/project --texto "Que base de datos uso" --opciones postgres,sqlite --parado
{{terminal}} nota dejar team/project --ruta src --texto "The tests need the database running"
{{terminal}} enjambre team/project                       # trunk, stuck points, agents and queue
{{terminal}} enjambre team/project --seguir              # repeats it when it changes
{{terminal}} enjambre parte --horas 8                       # what happened while you weren't looking
{{terminal}} agente pausar robot --motivo "Check what it did"
{{terminal}} gasto presupuesto team/project
```

With a person’s token, `retomar`, `cola tomar` and `preguntar` also need to know the name you work under: `--agente NAME` or the `JIG_AGENT` variable. With an agent token it is not needed.

### Green, red, tasks and deployments

```sh
{{terminal}} tronco team/project
{{terminal}} verificacion por-que team/project
{{terminal}} verificacion inestables team/project
{{terminal}} incidentes team/project
{{terminal}} incidente tomar team/project 3               # so that nobody else fixes it at the same time; release: incidente soltar
{{terminal}} tareas team/project
{{terminal}} tarea ejecutar team/project pruebas
{{terminal}} entornos team/project                       # which @N each one has
{{terminal}} despliegues team/project
```

### Publishing and watching what is published

```sh
{{terminal}} version notas team/project --cambio @120 --desde v1.3
{{terminal}} version siguiente team/project --tronco v1
{{terminal}} version publicar team/project v1.4 --ensayo
{{terminal}} version bajar team/project ultima --en descargas
{{terminal}} proyecto descargar team/project @120 --zip -o code.zip
{{terminal}} paquetes team/project
{{terminal}} sitio ver team/project
{{terminal}} dependencias team/project
{{terminal}} analisis resultados team/project --nivel error
```

### Bringing repositories and administering

```sh
{{terminal}} subir .                                        # creates the project with the folder's git repository
{{terminal}} bajar proyecto                                # downloads it into a jig folder, or brings it up to date
{{terminal}} bajar . --git                                 # brings what's new to your git repository
{{terminal}} migrar team/project github dueno/repositorio
{{terminal}} webhooks team/project
{{terminal}} organizacion miembros equipo
{{terminal}} instalacion salud                              # whoever administers the installation
```

## Analysis reports from CI

With a token that has `project.checks` (without `entrar`: see "With nobody in front", above), send the report for the change you tested:

```sh
{{terminal}} analisis sarif team/project "@$CHANGE" resultados.sarif
```

`analisis informes`, `analisis resultados` and `analisis cubierto` show them (with `--cambio @N`, those of that change; with `cubierto --ruta`, the uncovered lines). Dismissing requires `project.settings`. The session opened with a code can neither send nor dismiss: that goes with a token. See [Analysis results](/ayuda/analisis).

## Writing files without a folder

Without permission to land changes you don't need another way: this stays as a proposal. For a long job, `{{terminal}} proyecto derivar` and `{{terminal}} proponer` (below). `{{terminal}} contribuir team/project` says which one applies to you.

`{{terminal}} escribir` creates, changes and deletes files as a single change. `--base` is the `@N` you read them at: if any changed afterwards, nothing is written. `--poner index.md` uploads your `index.md` with that path; `--poner docs/a.md=borrador.md` uploads another file. Several go separated by commas, so a path with `,` or `=` doesn't fit here. If you can't land directly on the trunk, it stays as a proposal and says so. With `--id` you can repeat a cut-off send without it landing twice.

`{{terminal}} escribir acme/web --parche arreglo.diff --ver` says what a unified diff would change without writing anything; without `--ver`, and with `--motivo`, it applies it as a single change. `--parche -` reads it from a pipe and `--base` is optional: without it, it goes on the tip.

The program says which files go out before sending them. It doesn't upload a symbolic link, nor follow a linked folder that leaves the folder you are in, nor send a file that carries your session's token.

## Proposing from a jig folder

If the project requires review, `jig land` doesn't get in: you work in the folder as always (`jig start`, `jig sync`) and propose from it with `--carpeta`. The program asks jig what changed and on which `@N`, reads those files and uploads them; before sending them it says which they are. To upload a new version, `{{terminal}} propuesta version team/project 4 --de 1 --carpeta .`, with all the folder's changes.

It uploads nothing if the folder is from another jig project, works on another trunk, has unresolved conflicts or what changed goes over a proposal's limits (by default, 200 files, 1 MiB per file and 8 MiB in total; the server says which and how much is over). A symbolic link isn't uploaded. A folder that goes in by proposal doesn't release itself: once it is merged, `jig release`.

Uploading a version and merging ask for the version you start from. If another person uploaded one in the meantime, nothing is done and the program says so.

## Proposing from a fork

It is the way for someone who can't write in the original: you work in your [fork](/ayuda/derivados) with `jig`, land your changes there with `jig land` and, from that same folder, type `{{terminal}} proponer`. The program works out the fork, the trunk and the original project, says which range of `@N` it is going to propose and asks you for the title and the text. It uploads no files from your machine: the proposal comes from what already landed in the fork.

Without a terminal (an agent, a script) everything goes by options: `--titulo`, `--texto` or `--texto-de`, `--desde` and `--hasta` to narrow it, `--derivado` and `--a` if more than one is possible, and `--propuesta N --de V` to upload a new version. If your fork isn't public, whoever reads the proposal will see those changes: the program asks before sending, or requires `--publicar-privado`.

The token needs to read the fork and propose in the original, nothing more.

If you don't have a fork yet, `{{terminal}} proyecto derivar team/project my-org/nombre` creates it; see [Forks](/ayuda/derivados). To fork, when you approve `{{terminal}} entrar` press **To propose from a fork**: it ticks **All you can see**, **Create new empty projects** and what proposing and commenting need (not landing on the trunk: you land the fork's changes with `jig`).

To propose on someone else's project, when you approve `{{terminal}} entrar` press **To propose changes** and tick the project: it leaves **Open proposals and upload versions** ticked and, to reply to the review, **Comment and open issues**.

## Trying a proposal before merging it

`{{terminal}} propuesta descargar team/project 3` brings the whole project as it ends up with the proposal into a new folder, without `git` or `jig` and without executing anything of what is brought. It is code that hasn't landed yet: read it before running it.

`propuesta diff` shows the whole diff of the current version. With `--a ARCHIVO` it saves it as it is; open a folder with `jig start`, apply the file there with `patch -p1` and try it as usual. Binary or too large files don't go in the diff: the program says which. Don't land that folder on the trunk: the proposal is merged with `propuesta unir`.

## Waiting

To catch up before starting, `{{terminal}} tronco novedades team/project` says what landed on the trunk since your last visit (`--visto` notes it). To watch what happens, `{{terminal}} eventos --seguir` prints each thing as it arrives.

A single command waits, without you asking in a loop:

- `{{terminal}} esperar propuesta team/project 4`: for a proposal to be mergeable or to land. It exits with 7 if changes are requested, something blocks it (what `propuesta falta` says) or it can no longer advance on its own (it is a draft, it couldn't be brought up to date with the one below or its tests wait for a person to approve running them), and with 6 if it is closed, another version is uploaded or a comment or review arrives meanwhile. With `--comentario` it waits for just that, the comment or the review, and exits with 0. With `--dependencias` it waits for what it depends on to land, and with `--pruebas`, for running its tests to be approved. The three options go one at a time.
- `{{terminal}} esperar llevada team/project 4`: for the proposal to reach the release trunks requested (with `--tronco v1`, only that one). It fails if one doesn't get in, if nobody requested it, if it is closed without merging or if, unmerged, it gets stuck (changes requested, it fails or something blocks it, or it can't advance on its own).
- `{{terminal}} esperar version team/project v1.4`: for the release to be published with its files, the scheduled one too. It fails if it is a draft with no time, if the scheduled one didn't go out, if it is withdrawn or if its files fail.
- `{{terminal}} esperar marcador team/project produccion`: for the marker to move from where it is (or from the `--desde @N` you say; with `--tronco`, on that of a release trunk). It fails if it is fixed or doesn't exist.
- `{{terminal}} esperar cambio team/project @12`: the checks published on a change.
- `{{terminal}} esperar revision team/project @12`: a change's review; it fails if an open concern remains.
- `{{terminal}} esperar respuesta team/project ID`: the answer to an agent's question.
- `{{terminal}} esperar discusion team/project 7`: for a question to have an accepted answer, or for a new comment in another discussion.
- `{{terminal}} esperar evento team/project --tipo wiki.edited,conversation.*`: for something to happen in the project. Without `--tipo`, anything. It says which `--desde` to continue with so as not to lose what happens between one wait and the next.
- `{{terminal}} esperar turno team/project`: for you to be able to land changes.
- `{{terminal}} vigilar team/project src/web/ api.go:10-40 --desde @120`: for someone else to change yours (several paths, lines or `--simbolo archivo#Nombre`), saying whether it touched your lines; `--plazo` is how long it waits. Without waiting: `{{terminal}} cambios … --desde @120`.
- `{{terminal}} esperar ruta team/project src/web`: for a change on the main trunk to touch that file or that folder. Without `--desde` it starts at the tip; on finishing it says which `--desde` to continue with.
- `{{terminal}} esperar verde team/project @12`: for the verifier to approve that change; it fails if it is reverted. Without `@N`, for the trunk not to be red.
- `{{terminal}} esperar retenido team/project A3`: for a change held by a protected zone to be approved or rejected; it fails if it is rejected.
- `{{terminal}} esperar cola team/project`: for there to be a free task in the queue (it doesn't take it). It says which `--desde` to continue with: that way only those that appear afterwards count.
- `{{terminal}} esperar issue team/project 12`: for #12 to close, for example because yours depends on it. It exits with 7 if it is closed without being done or as a duplicate, if it is transferred or if it used up its attempts in the queue. With `--comentario` it waits for someone to comment.
- `{{terminal}} esperar plan team/project 7`: for a task in #7's plan to finish, be discarded or fail, or for the plan to be complete. It also says which `--desde` to continue with.
- `{{terminal}} esperar tarea team/project ID`: for a task on a runner to finish well.
- `{{terminal}} esperar despliegue team/project ID`: for a deployment to be able to start; with `--fin`, for it to finish well.

With `--json`, what each wait answers adds `wait`: how it ended (`outcome`: `done`, `failed` or `pending`), why (`reason`) and a sentence (`message`); `wait_for` gives the same reason with `reason=`. In an archived project, waits for review, path, queue, issue, plan and discussion fail right away (`project_archived`).

It exits with 0 if it happened, 7 if it failed, 6 if a message arrives for you and 9 if time runs out: 30 minutes, or what `--max` says (`90s`, `2h`; 24 hours at most). If your access is withdrawn, the wait ends with a no. `{{terminal}} esperar propuesta team/project 4 && {{terminal}} propuesta unir team/project 4 --version 2` merges only if everything went well. To leave it requested without waiting there is `propuesta unir --cuando-pase`.

## Conversations

`propuesta comentarios` shows each thread with its identifier and whether it is resolved. `propuesta hilo resolver team/project 4 ID` closes it and `propuesta hilo reabrir` opens it again; you need to be able to comment. If the project asks to resolve conversations before merging, with this it is done without opening the browser. An agent only closes or reopens the threads it opened: in the others it can reply "done in @N" and whoever opened them or whoever reviews closes them.

## Editing without overwriting

`issue editar` and `propuesta editar` change the title (`--titulo`) or the text (`--texto`, `--texto-de`). They ask for `--visto`: the mark `ver` shows below the text. If another person changed the title or the text after you read them, nothing is saved and the program says so.

`etiquetas` and `responsables` add (`--poner`) and remove (`--quitar`) only what you name; the rest stays. Proposals have no assignees.

## Correcting a comment of yours

`issue ver`, `propuesta comentarios` and `cambio comentarios` show each comment's `id`. With it, `issue comentario editar`, `propuesta comentario editar` and `cambio comentario editar` change the text. They only work on your own comments, and the previous text stays in the history. So as not to overwrite a change made meanwhile (by you in another session or by another agent with the same account), `issue comentario ver`, `propuesta comentario ver`, `cambio comentario ver` or `discusion comentario ver` show the text and its mark; repeat it in `--visto` when editing and, if the text is already different, nothing is saved. Without `--visto` it is written as usual.

`issue clasificar` sets an issue's milestone by its title, the type, the due date (`--vence YYYY-MM-DD`) and the status (`todo`, `doing` or `review`) for whoever can triage. `--hito ""`, `--tipo ""` and `--vence ""` remove them. Overdue ones are seen with `issues team/project --buscar is:vencido`.

## Organizations

`organizaciones` says which ones you are in; `organizacion ver`, `miembros`, `proyectos`, `externos`, `reglas` and `incumplimientos` show each one, and `organizacion trabajo` what each agent does in it and what is stuck. They are also created and changed (`organizacion crear`, `organizacion editar`, `equipo crear`, `equipo sumar`), you invite with `enlace crear` and `org exportar` takes away what is its own. Changing roles or rules takes a person on the web.

## A project's settings

`proyecto ver` is the first thing on arriving: in one answer it says what it is, your role, how the trunk is, whether you can land changes now, what has to be respected, the root guide files and how much is open (with `--json`, what was read of each part). `proyecto acceso` and `proyecto reglas` show who gets in and what is required. `proyecto editar` changes the displayed name, the description and the sections; `congelaciones` and `congelacion crear|quitar` brake landings for a while, and `proyecto marcadores-protegidos` keeps the list of patterns. Each thing requires the same as on the web.

## Accounts and integrations

`observados` and `suscripciones` show what you get notifications about. `agentes` lists yours; `agente horario`, `troncos` and `uso` say when and where one can get in and how much it uses, `agente informe` what landed from it and `agente parar` stops it in all its projects. An agent sees its limits with `mis-topes`. `aplicaciones`, `aplicaciones-mias` and `envio-git ver` show what is connected; authorizing an application or setting up pushing is done by a person on the web.

## Security, packages and visits

`claves-filtradas` lists the keys found in the code (never their value) and `clave-filtrada marcar` says they were rotated. Key scanning comes turned off: `clave-filtrada ajustes org/proyecto --buscar si` turns it on (a person, or an agent with the project's settings). `reporte-seguridad crear` reports a flaw privately. `paquetes` and `paquete ver` show what is published, and `trafico` page visits. Publishing a security advisory and withdrawing a package version are done on the web.

## For programs

- What has no command: `{{terminal}} api /projects/org/proyecto/issues` calls that API route (within `/api/v1`) on the server you signed in to and prints the JSON. To write: `--metodo POST` with `--datos` or `--datos-de cuerpo.json`. It doesn't go out to another server or show headers or the token.
- Whole lists: `{{terminal}} api "/projects/org/proyecto/issues?limit=100" --paginar` follows `next_cursor` and produces a single JSON. It stops at 100 pages (`--max-paginas`, up to 1000) or at 32 MiB and says from which cursor to continue; on a 429 it waits and goes on.
- Retrying without duplicating: `--metodo POST … --clave-idempotencia una-clave-tuya`. Repeated with the same key and the same body (10 minutes) it returns the answer of the first time.
- `--json` returns the API's answer. Control characters come out escaped.
- `--campos number,title,author.name` trims that JSON so it takes less room (implies `--json`; valid wherever `--json` is). In a `{data, next_cursor}` list the fields are those of each element and `next_cursor` is kept, as are the other standalone values (`truncated`, `total`). The dot goes down one level, also within lists: `labels.name`. A field no element has is an error that says which there are; the command will already have been done, so don't repeat it in one that writes. Errors come out whole.
- It never asks anything: if something is missing, it fails and says so. The exception is `proponer` with a terminal in front.
- A mistyped command (missing or extra arguments, unknown option or one without a value) says what failed, shows the usage and the help of that command and, if there is a clear typo, proposes the similar one.
- Exit codes: 0 fine, 2 mistyped command, 3 no session, 4 no permission, 5 doesn't exist, 6 conflicts with what there is, 7 rejected, 8 server or network, 9 "esperar" ran out of time, 1 other failure.
- The session is saved in the system keychain (Keychain on macOS, `secret-tool` on Linux, Credential Manager on Windows). If there is none or it doesn't respond (on Windows, for example, when coming in over SSH), it stays in a file only your account can read, and `{{terminal}} entrar` warns you. If the keychain locks or stops responding later, commands say so, and `{{terminal}} salir` doesn't count as deleted what is still in it.
- `{{terminal_var}}` changes the folder where the session is saved, to have another identity on the same machine. With it the session always goes to a file in that folder.

## What is saved

One session per server, in the keychain or, if there is none, in a file only your system account can read (600, in a 700 folder) inside your settings folder. The program only sends each token to the server you signed in with, doesn't follow redirects and requires https except on your own machine. It never prints the token.

Texts written by other people may try to send commands to your terminal. The program strips those characters before showing them.

If your organization requires applications to be approved, an owner has to approve the identifier `jighub-terminal`.
