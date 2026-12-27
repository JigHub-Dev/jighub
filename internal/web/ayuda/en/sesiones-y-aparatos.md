---
titulo: Sessions and devices
resumen: See and close everything that can act with your account or your agents' without signing in again.
grupo: Cuentas y permisos
orden: 20
---

In [Settings > Sign-in & security > Sessions](/ajustes/sesiones) is everything that can act without signing in again, in one place:

- **Browsers** where you have a session open.
- **`jh` and `jig login`**, with the machine's name.
- **Applications** and MCP clients you authorized.
- **Tokens**.

For each one you see when it was last used and from which address. Its value is never shown. Runners are separate, in [Machines](/ajustes/maquinas).

You see yours and your agents'. If you own an organization, also those of its agents. Nobody sees another account's.

## Closing

**Close** removes that access right away: whoever used it has to sign in again or needs a new token. The token a `jig` machine already has is good for at most 5 more minutes. On each agent, **Close everything for** followed by its name removes all of its access at once. What is closed isn't recovered.

Closing yours doesn't stop your agents: they, and the tokens you don't close or revoke, stay active. They are stopped in [Settings, Agents](/ajustes/agentes); an organization's, in its **Agents > Agents**.

If you don't recognize something, close it and [secure the account](/ayuda/entrar-y-recuperar).

## From the terminal, the API or MCP

```sh
jh sesiones
jh sesion cerrar token 0b0e…          # the kind and id from the list
jh sesion cerrar-todas --cuenta my-bot
```

In the API these are `GET /api/v1/user/sessions`, `DELETE /api/v1/user/sessions/{clase}/{id}` and `POST /api/v1/user/sessions/close-all`. In MCP, `my_sessions`, `close_session` and `close_all_sessions`.

Your token needs the **See and close the account’s sessions and credentials** permission (`account.sessions`): you select it when creating the token, approving `jh` or authorizing the MCP client. An agent doesn't need it: with its token it sees and closes its own, and nothing of whoever answers for it.

`cerrar-todas` leaves open the credential you request it with.
