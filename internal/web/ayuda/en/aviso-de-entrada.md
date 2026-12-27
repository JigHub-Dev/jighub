---
titulo: Notice on the sign-in screen
resumen: Put a usage notice or some conditions where people sign in and where they create an account.
grupo: Cuentas y permisos
orden: 24
---

## What it is

A text from whoever administers the installation, shown on "Sign in", on "Create an account" and on the single sign-on entry page: who may use the system, that activity is logged, or whom to ask. It isn't accepted or closed: it's always there. To announce something occasional to people who are already signed in, there's the installation notice.

It is plain text, up to 2000 characters, one paragraph per line. Anyone who reaches the sign-in page sees it, so don't put anything internal in it.

## How to set it

Only whoever administers the installation.

- On the server: `jighub admin aviso-entrada poner "Solo personal autorizado."`; with `poner -` it reads several lines from standard input; `jighub admin aviso-entrada quitar`.
- From the terminal: `jh instalacion aviso-entrada`, `jh instalacion aviso-entrada poner "…"` and `quitar`.
- For agents: the MCP tools `instance_signin_notice` and `set_instance_signin_notice`; in the API, `GET` and `PUT /api/v1/instance/signin-notice`.

The legal terms of use, the ones accepted when creating an account, are something else and stay where they were.
