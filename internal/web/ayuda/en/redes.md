---
titulo: Access only from your networks
resumen: How to limit an organization to your company's addresses, and what is inside and outside the limit.
grupo: Cuentas y permisos
orden: 26
---

An organization can accept only the addresses you list: the office, the VPN or your CI's outbound addresses.

## Setting it up

In the organization, **Sign-in & security > Advanced > Networks**. Write one address or range per line:

```
203.0.113.7
198.51.100.0/24
2001:db8::/32
```

Owners change it from the web, confirming it is them. The list has to include the address you are saving
from: if it does not, it is not saved. To remove the limit, leave the list empty.

## What happens outside the networks

Whoever is a member, has a role in one of the organization's projects or administers the installation only sees what is public in it, and
where they used to get in they read “You can’t get in from this network”. Whoever has no tie to it notices nothing: what is public stays
public, and they can comment and propose as before. Other organizations do not change.

It applies to the web, the [API](/ayuda/api), [tokens](/ayuda/tokens), applications, the package registry and
downloads. Attempts from outside are recorded in the audit log, grouped together.

## jig, runners and CI

The address is checked **when the token is requested or renewed**, not on every jig operation: the jig server does not look at
networks. A token already issued stays valid until it expires, a few minutes. Add your runners' and CI's addresses to the list; if
you use CI hosted by a third party, you need the ranges it publishes.

## What it does not cover

- Email and push notifications keep arriving, with their titles.
- SCIM: your identity provider calls it.
- Exporting your own data.

## If you get locked out

If the company's addresses change and no owner can get in, the installation's administration removes the limit
from **Administration, Organizations**, on the organization's page.

If that screen is out of reach too (nobody in the administration can sign in on the web), whoever runs the server removes it
with a command, giving the organization's short name, the one in its address:

```
jighub admin redes-quitar acme
```

With Docker Compose: `docker compose exec jighub /usr/local/bin/jighub admin redes-quitar acme`. It changes only that
organization, applies from the next request without restarting and is recorded in the audit log. The command prints the ranges that
were there, so you can put them back once they are corrected.
