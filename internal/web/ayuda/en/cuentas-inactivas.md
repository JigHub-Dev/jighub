---
titulo: Inactive accounts
resumen: See who has not signed in for a while and deactivate those accounts, in bulk or automatically, without deleting anything.
grupo: Cuentas y permisos
orden: 24
---

## What counts as activity

The last time the person or their agents were seen: a session, a token, a passkey, an authorized application (jig, MCP), a sign-in with a provider or a test machine of theirs that is still connected. Someone who signed up recently counts from their sign-up, and someone who was reactivated, from their reactivation.

## What deactivating does

The same as deactivating an account in Administration: it cuts off their sessions, tokens, applications and machines, and those of their agents. Nothing is deleted and they remain in their organizations. You reactivate it in Administration, the **Accounts** tab; on coming back they have to sign in again and create their tokens again.

## Which ones stay

Neither in bulk nor automatically are the accounts that administer the installation, or those that are the only active owner of an organization, ever deactivated.

## How to do it

Only whoever administers the installation. The minimum is 30 days.

- On the server: `jighub admin inactivas --dias 180` shows who they are; `jighub admin inactivas automatico 180` turns it on and `jighub admin inactivas automatico apagado` turns it off.
- From the terminal: `jh instalacion inactivas --dias 180`, `jh instalacion inactivas desactivar --dias 180` and `jh instalacion inactivas automatico 180`.
- For agents: the MCP tools `instance_inactive_accounts`, `disable_inactive_accounts` and `set_inactive_accounts_policy`; in the API, `GET /api/v1/instance/inactive-accounts`, `POST …/disable` and `PUT …/policy`.

Automatic deactivation runs once an hour, is off by default, and each run is recorded in the audit log.

## Deactivating a single account

To cut off one particular account (someone leaving, a stolen access), regardless of its activity:

- On the web: **Administration**, the **Accounts** tab.
- On the server, also if you cannot get into the web: `jighub admin cuentas desactivar <user>` and `jighub admin cuentas reactivar <user>`. The audit log records it as the system. A test machine connected at that moment does not get the immediate notice that the web does send.
- From the terminal: `jh instalacion cuentas desactivar <user>` and `jh instalacion cuentas reactivar <user>`.
- For agents: the MCP tool `set_account_disabled`; in the API, `POST /api/v1/instance/accounts/{handle}/disable` and `…/enable`.

A suspended account is not reactivated this way: the suspension is lifted in Moderation.
