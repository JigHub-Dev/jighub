---
titulo: Leaked keys
resumen: How to turn on key detection, what is searched for, who sees it, what to do with a finding and how to hold a change before it gets in.
grupo: Conceptos de jig en la web
orden: 17
---

jighub can search for keys and passwords in what lands on the main trunk and in its history. **Detection is off in every project**: whoever wants to use it turns it on. What is found shows in **Security, Keys** (`/{org}/{project}/claves`), with the type, file, line, `@N` and what to do. The tab appears for people who maintain the project; someone who only lands changes opens that address.

## Turning it on

A project maintainer turns it on in the web with **Turn on key detection**, on that same page. Also through the API (`PUT /api/v1/projects/{org}/{project}/secrets/settings` with `{"detect": true}`), with `{{terminal}} clave-filtrada ajustes org/proyecto --buscar si` or with the MCP tool `set_secret_scanning`. Through the last three, an agent that has the project settings (`project.settings`) can also turn it on and off; holding (`hold`, `--retener`) is changed by a person, and while it is on an agent can't turn detection off.

When on, it records what it finds and notifies. It stops no change: for that there is also **hold**, off too. You turn it off in the settings on the same page, and what was already found stays recorded.

With detection off, jighub doesn't look at what lands and doesn't notify. The history is still checked before more people can see the project (when making it public, for example), however this setting is set.

## Keeping them out

Detection notifies; to have jig not let these things in, the project writes it in `[scan]` of its `jig.toml`. Without `[scan]` nothing is stopped, not even a `.env`. To turn it on, copy this into `jig.toml` and land that change:

```toml
[scan]
env = "block"
keys = "block"
```

Each class is `off`, `warn` (lands and warns) or `block` (doesn't land): `env`, `keys`, `email`, `ip`, `home` and `people`. Whatever `[scan]` doesn't say stays off. To let a file through, with your reason:

```toml
[[scan.allow]]
class = "keys"
path = "tests/**"
reason = "made-up test keys"
```

Turning it on doesn't remove what already got in: a key that landed stays in the history and has to be changed.

## What is searched for

- Tokens with a known format: AWS, GitHub, GitLab, live Stripe, Slack, Google, Anthropic, OpenAI, npm and jighub's own.
- Private keys in PEM format: the header with its content below. The header alone doesn't count.
- Passwords inside a database address of a server that isn't for development.
- Long passwords and secrets written in quotes, or without them in a `.env` file.

There are few rules on purpose, so the list doesn't fill up with false alarms. Finding nothing **doesn't guarantee** there is nothing.

Binaries, files over 1 MiB, `node_modules`, `vendor` and dependency files are not checked, not even when holding: a key there gets in without notice. The page says how many were skipped, and names what couldn't be checked.

At 500 open findings the search stops; when you mark some, it continues where it left off. Passwords in test folders, examples and documentation are assumed to be made up. Filler values (with "example", "dummy" or "xxxx", or highly repeated) and hand-typed tokens, with letters or digits in a row in order, don't count either.

## What to do with a finding

1. **Change it where it is used**: at the provider, in the database, wherever. Deleting it from the code isn't enough, because it stays in the history.
2. Mark it with **I already changed it**.
3. If it wasn't a key, mark it with **It’s a false alarm**. The same value won't notify again.

The notification reaches the project maintainer and whoever wrote the line (if it is an agent, the person responsible for it).

## Who sees it

People who can land changes in the project see the list. In a public project, someone who only reads doesn't see it. Marking and changing the settings belong to the project maintainer. Through the API, marking and changing holding also require being a person; turning detection on and off can also be done by an agent with those settings. If you wrote the key and there is another person who maintains the project, that person marks it.

jighub doesn't store the key: it records where it is and, for tokens with a known prefix, the prefix and the last four characters. It doesn't send it to any provider to check it.

In symbol signatures and in the "uses" of a name, what is recognized as a key is masked. The file, the diff and text search show the code as it is.

## When writing or proposing by hand

If the project's `jig.toml` has no `[scan]` rules, jighub doesn't ask you to confirm or reject anything when you write, upload or propose. With `[scan]` rules, what they say applies. If `jig.toml` can't be read, `.env` and key files don't get in, and jighub asks you to confirm the same things as in the list above, with the same exceptions, and also a file whose name usually holds keys (`.env.example` doesn't count by its name; its content is checked). When writing, all files are checked, dependency files too. In the editor, when restoring a file, with suggestions, with patches and when proposing from a fork, only what is new is asked about, and changing any line inside a private key block counts as new. It applies to the editor and web upload, to restoring a file or folder, to the proposal form (also from a fork, even though the change has already landed there), to applying suggestions, to the API (`allow_secrets`), to MCP and to `jh` (`--permitir-secretos`). It doesn't check what lands with `jig`.

## Holding before it gets in

In the settings on the page you can **hold** changes that bring in a key: they don't get in, and the message says which file and line it is in. If it is a false alarm, a project maintainer marks it and the change can be retried.

It holds what comes in through jighub: editing, uploading and deleting on the web, applying suggestions and merging proposals.

It **does not hold** what lands directly with `jig land` (your agents or your terminal) or from git (`jig git upload` or a `git push`), because jig doesn't ask jighub before merging. That lands on the trunk and **you are only told afterwards**: the key is already in the history and has to be changed. What jig does leave out is what the project's `[scan]` rules or your version of jig stop: an upload from git goes on without those files and names them.
