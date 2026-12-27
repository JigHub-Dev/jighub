---
titulo: Single sign-on for an organization
resumen: Sign in with your company account, how the provider is connected and what happens to your tokens.
grupo: Cuentas y permisos
orden: 28
---

An organization can connect its company's identity provider (Okta, Entra ID, Keycloak, Google Workspace or another) through **OpenID Connect** or **SAML 2.0**. None is connected until it is set up.

In the cloud this access is not open yet: only the installation's administration sets it up and uses it.

## Signing in

When there is an active connection, the sign-in screen shows **Sign in with SSO**. You type your work email and jighub takes you to your company's provider. The organization can also hand out its own sign-in address.

- In a company's installation, the connection can create your account and add you to the organization the first time, with the role it sets and never as owner. Without that automatic sign-up, only people who are already members get in.
- In the cloud, if you already had an account, it leaves you an invitation that you accept yourself.
- If you already have an account with that email and it isn't linked, first sign in as usual and then use **Sign in with SSO**. jighub asks you before linking them: whoever administers your company's access will be able to get into your account in that organization.
- If you have [two-step verification](/ayuda/entrar-y-recuperar), you may be asked for the code here too.

A session that starts with single sign-on usually opens only that organization's things. For your settings and everything else, sign in with your passkey or however you always do. In a single-company installation it can open the whole account.

## Connecting it (owners)

In the organization's settings, **Security > Security**, the **Single sign-on** section.

1. **Domains.** Add the domain of the work email addresses (for example ejemplo.com), create in its DNS the TXT record the page shows and press **Verify**.
2. **Connection.** Choose OpenID Connect or SAML, copy into your provider the address jighub gives you and fill in what the provider hands you.
3. **Test and activate.** Do a test sign-in, which creates no accounts or sessions, and activate the connection.
4. **Require single sign-on**, if you want. Members only open the organization's things with a session that came in through the provider less than the hours you set ago. To turn it on, your own session has to have signed in that way.

If the requirement is turned on, your tokens, applications and terminal sessions don't work in that organization until [you authorize them](/ayuda/tokens).

Tokens and organization agent sessions opened before requiring it can no longer get into it (a credential already handed to `jig` is good for at most 5 more minutes). Owners see them in **Security > Security** and can [remove their access](/ayuda/tokens) entirely.

## Role and team by group

On the connection screen, **Provider groups**, an owner says what someone who arrives with a group gets: a role (reader, contributor or maintainer), a team or both. If several rules give a role, the highest applies; if none does, the connection's one.

- It applies **when joining** the organization. Someone who is already a member doesn't get their role changed or get added to or removed from teams; to keep it up to date use SCIM.
- A group never makes anyone an owner, opens nothing outside the organization and doesn't remove the person's two-step verification.
- Your provider has to send the groups: in OIDC, the `groups` claim of the id_token; in SAML, an attribute such as `groups` or `memberOf`. If it uses another name, type it in that same section.
- The test sign-in says which groups arrived and what each would give.

## When someone can't sign in

At the bottom of the connection screen are the **Rejected sign-ins** of the last 30 days: at which step each one stopped, the full reason and what to check. Organization owners see them. Everything is also recorded in the audit log (`sso.login.failed`).

## Checking the state without going to the web

`jh seguridad identidad acme` shows the connection (active, tested, what expires, what each provider group gives, rejected sign-ins) and SCIM synchronization (the provider's last call, people, teams and tokens). Through the API, `GET /api/v1/orgs/{org}/identity`; through MCP, `identity_status`. Owners only; a token or an agent needs **`org.security.read`** selected. Changing anything is done on the web.

## Before something expires

An active connection breaks when the client secret (OIDC), the provider's signing certificate or the SP's (SAML) expires. jighub warns the owners 30 days before, in Notifications and by email, and again when it expires. The connection screen says so at the top.

The date of the certificates comes from them. The provider doesn't give that of the secret: type it in the connection.

## Joiners and leavers from your directory (SCIM)

In **Security > Security**, **SCIM provisioning**, an owner creates a token so the identity provider can add and remove people and manage the organization's teams. The token is shown only once and always expires. SCIM doesn't appoint owners or remove them. Removing someone takes the person out of the organization, but doesn't delete their account or what they wrote. If adding a large group is cut off halfway, jighub finishes filling it by itself within a few minutes, without re-adding anyone the provider removed in the meantime.

Related: [Permissions, roles and visibility](/ayuda/permisos), [Organization rules](/ayuda/reglas).
