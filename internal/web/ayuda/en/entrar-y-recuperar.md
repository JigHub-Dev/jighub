---
titulo: Signing in, second step and recovering your account
resumen: Passkeys, two-step verification, recovery codes and what to do if you cannot sign in.
grupo: Cuentas y permisos
orden: 19
---

## How you sign in

jighub has no passwords. You sign in with a **passkey**: your browser or password manager keeps it, and asks for your fingerprint, your face or a PIN to use it. Depending on the installation, you can also sign in with GitHub, with Google or with your organization's [single sign-on](/ayuda/inicio-de-sesion-unico).

In [Settings > Sign-in & security > Security](/ajustes/seguridad) you add and remove passkeys, and link GitHub or Google where available. It is a good idea to have two passkeys in different places, for example your computer and your phone or a security key.

## Two-step verification

It is turned on in [Settings > Sign-in & security > Two-step](/ajustes/dos-pasos) and needs an authenticator app on your phone. jighub asks for the app's code when you sign in with GitHub, Google or a recovery link. With a passkey it does not ask, because the passkey already counts as two factors.

1. Press **Turn on two-step verification**.
2. Scan the QR code, or type the key into your app.
3. Type the 6-digit code the app shows.
4. Save the ten **recovery codes**. They are not shown again and each one works only once.

On the same page you generate new codes, which cancel the previous ones, or turn verification off. If an organization of yours requires two-step and you have no passkey, you cannot turn it off.

After several wrong codes in a row, jighub blocks the app code for a while and notifies you. Recovery codes and your passkeys keep working.

An organization can [require the second step](/ayuda/reglas) to open its projects.

## If you cannot sign in

On the sign-in screen, press **I can’t sign in**.

- If you have another passkey, or you linked GitHub or Google, sign in with that.
- If you lost the passkey and the installation sends email, type your account's email. You get a code, valid for 10 minutes, and a link, valid for 24 hours and only once. With either you create a new passkey. If you turned on two-step, you are also asked for the app code or a recovery code.
- With no email, or no access to it, ask whoever administers the installation for a one-time link. It is valid for 15 minutes. In the cloud, write to support. Every time one is created for your account you get a security notification, also by email if you have an address: if you did not ask for it, talk to the administrator.
- If you lost your phone and also the recovery codes, only the installation's administration can remove two-step verification.

Recovering the account closes your other sessions. It does not delete the previous passkeys: remove under Security those you no longer have. Nor does it by itself revoke your [tokens](/ayuda/tokens) or machines: if someone could have seen them, secure the account.

## If someone may have got into your account

In [Settings > Sign-in & security > Security](/ajustes/seguridad), **Secure the account** closes the other sessions and, if you choose it, removes a passkey. To change your only passkey, add the new one first. The box **Also revoke tokens, machines and applications** comes checked: it cancels your tokens and your agents', the `jig login` and terminal sessions, the runners you registered and the applications you authorized. CI, scripts and machines that use them stop working until you create new tokens or connect them again. It does not touch other people's things or the tokens of an organization's agents.

The same box appears in [Sessions](/ajustes/sesiones) when closing all the others. Signing out of a session does not disconnect `jig login`.

## Confirming it is you

Almost nothing asks for it. Only what changes how you get into your account (passkeys, two-step verification, providers, email, closing it), what creates a credential (tokens, application secrets, a machine or an agent at `/dispositivo`), what cannot be undone (deleting forever, transferring a project, changing who owns an organization), SSO and making someone an administrator. The confirmation is valid for 2 hours, and signing in with your passkey already counts.

## Your data and deleting the account

In [Settings > Account & data > Your data](/ajustes/datos) you download a file with what jighub keeps about you. It includes the questions your agents asked and what you answered to others'; not what someone else answered to yours.

**Deleting your own account is not available yet.**

Related: [Security log](/ayuda/registro-de-seguridad), [Permissions, roles and visibility](/ayuda/permisos).
