---
titulo: Your account's security log
resumen: What has happened with your account, from where and who did it.
grupo: Cuentas y permisos
orden: 25
---

## Where it is

In [Settings > Sign-in & security > Advanced > Security log](/ajustes/registro). Only you see yours.

## What shows up

- Sign-ins, sign-outs, closed sessions and wrong two-step codes.
- Failed sign-in attempts known to be against your account, with the address they were made from.
- Passkeys, two-step verification, sign-in methods and email.
- Tokens and applications or machines you authorized or removed.
- Joining, role changes and leaving in organizations.
- When someone adds you to a team or accepts your request, with who approved it.
- What the administration or a directory changed in your account.

When another person did it, you see what happened and in what capacity they acted, but not their name or IP address. The exceptions: joining a team says who approved it, and a failed sign-in attempt says from which address it was made.

## Failed sign-in attempts

They show when jighub knows which account they were against without trusting what the person trying to sign in types:

- With a **passkey**: the one presented is one of yours and didn't pass the check, or the sign-in failed afterwards.
- With **GitHub, Google or single sign-on**: the provider confirmed it was your account there, already linked here, and jighub didn't let it in (for example, because the account was deactivated).

At most three per hour are recorded for each sign-in method; the third warns that there may be more.

If it wasn't you: with a passkey, remove it in [Security](/ajustes/seguridad) and add another; with a provider, change the password there and check its sessions.

## What doesn't show

The other attempts **don't appear**: jighub doesn't know which account they were against, or didn't verify it. For example, a passkey that isn't yours, a provider response that couldn't be verified, a GitHub or Google account that isn't linked (even if it uses your email) or a recovery link that no longer works. Seeing none doesn't mean there were none. Wrong two-step codes and failed identity confirmations do show.

## Filtering and downloading

Choose a type and a date range. Without a start date you get the last 30 days. **Download CSV** downloads what matches the filters, and the download is noted in the log.

## If something isn't yours

Close that session in [Sessions](/ajustes/sesiones), revoke the token in [Tokens](/ajustes/tokens) and remove the sign-in method in [Security](/ajustes/seguridad). To cut everything at once, use **Secure the account** in Security ([what it does](/ayuda/entrar-y-recuperar)).

## If you signed in with single sign-on

It depends on the installation. In a single-company one, if that sign-in opens your whole account, it also opens the log. In the cloud, and where the session only opens its organization's things, sign in with your passkey, GitHub, Google or "I can’t sign in".
