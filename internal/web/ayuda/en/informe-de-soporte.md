---
titulo: Diagnosing the installation and asking for help
resumen: The support report says what is wrong and how to fix it, without secrets or personal data.
grupo: Empezar
orden: 23
---

For whoever administers the installation. When something doesn't work, this report puts in a single text what you need to
fix it or to have someone else help you.

## What it contains

- The jighub version and the machine (system and processors).
- The settings. For those that aren't numbers or switches it only says whether they are set.
- The checks, each `BIEN`, `AVISO` or `MAL` with what to do: settings, master key, folders, disk,
  backups, version, database and migrations, signing key, discarded jobs, jigd, email and public address
  with its certificate.
- The database size, how many accounts, organizations and projects there are, and the state of the queues.
- The health checks that were muted or had their alerts changed, so you know why one didn't arrive.
- What takes up space: each folder of the data folder, the largest database tables and what jig stores adding up
  all projects. This is what to look at when the disk fills up.
- The warnings and errors the server has written to its log since it started: the text of each message, how many times
  and when the last one was, without the data that goes with it. They don't appear in the terminal report, which runs separately.

It contains no passwords, keys or tokens, email addresses, names of people or projects, code or the text of job
errors (that is read on the server with `jighub admin colas`). It does contain the installation's address and that
of the servers it uses (email, for example). Read it before sending it.

## Where you get it

- In **Administration**, under "Support report": view it or download it.
- On the server: `jighub admin diagnostico > diagnostico.txt`. It works even if jighub doesn't start.
- From the terminal: `jh instalacion soporte > soporte.txt`.
- For agents: the MCP tool `instance_support_report` or `GET /api/v1/instance/support`.

Away from the server you need to be the person who administers the installation, with an unrestricted token. Each time it is generated
from the web or the API it is recorded in the audit log.

## Is everything there?

After restoring a backup, moving the installation or a disk problem, check that nothing is missing: that jig has
each project's repository and that the release and package files are there. In **Administration**, "Check that the
repositories and files listed in the database are there"; from the terminal, `jh instalacion integridad`. It gives identifiers,
not names. On the server, `jighub admin integridad` also says which project or file it is, and with `--sumas`
compares the content of each file. It changes nothing.

A missing code download of a release is only a warning: it is prepared again from the release.

It also warns about leftovers: release or package files on disk that the database doesn't list and projects in jig that jighub
doesn't know. Nothing has been lost and nothing is deleted on its own. Without names, for a file the identifier of its project is given.

If the installation is large and the check doesn't finish in time, start it without waiting with
`jh instalacion integridad --fondo` and look at the result later with `jh instalacion integridad --ultima`.

## Does email go out?

In **Administration**, "Send me a test email" checks the mail server, sends a message to your account's
address and says what fails and how to fix it. From the terminal, `jh instalacion probar-correo`; on the server,
`jighub admin comprobar --correo you@example.com`.

## Jobs that gave up

An email, a webhook or another background job that uses up its attempts is discarded. In **Administration**, "Background
jobs" counts them and "Retry discarded jobs" puts them back in the queue; do it once the cause is
fixed. From the terminal, `jh instalacion trabajos` and `jh instalacion reintentar-trabajos [--tipo T]`. The error of each
one is read on the server with `jighub admin colas`.

## Who can sign in

For an access review, the **Sign-ins** tab of Administration shows what each account signs in with and filters by second step or days without activity. In **Administration**, Accounts, "Sign-in list (CSV)": each account, whether it administers, its
second step, sessions, tokens and last activity, without email addresses or full names. It accepts `?sin-segundo-paso=1`,
`?administran=1` and `?sin-actividad=90`. From the terminal, `jh instalacion cuentas`; on the server,
`jighub admin cuentas`.

## Only what is wrong

To review only what is wrong from the server, `jighub admin comprobar`; it exits with an error if something is `MAL`. What
jighub watches by itself is in [Installation checks and alerts](/ayuda/avisos-de-la-instalacion).
