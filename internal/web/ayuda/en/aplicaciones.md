---
titulo: Applications
resumen: Find, install and remove applications, and list yours in the directory.
grupo: Cuentas y permisos
orden: 24
---

The [application directory](/aplicaciones) gathers programs that work with jighub and that whoever administers this installation has reviewed. There are no payments, ratings or install counts.

## Installing

Installing gives nobody access: it sets the most the application can touch. Each person then authorizes it with their own account, from the application itself, and the application can never do more than that person.

- **On your account**: you choose all your projects or only some.
- **On an organization**: only an owner. You choose the projects, and it is approved for its members. In that organization it can't do more than the permissions you saw when installing, even if it later asks for others.

In the organization, under **Automation > Applications**, an owner decides whether members can use any application or must request it. Requesting one is done from its listing.

## Seeing and removing

[Settings > Machines & keys > Applications](/ajustes/aplicaciones) shows what's installed on your account, what each one can do and when it was last used. "Remove" cuts its access instantly. In an organization, "Remove" leaves the application unable to touch anything of the organization, whoever authorized it, until an owner installs or approves it again.

## Listing yours

1. Register the application under Settings > Machines & keys > Advanced > Developer, with the address of its page.
2. In the application, "Edit listing": what it does, category, help and privacy links, why it asks for each permission and up to 5 screenshots. Screenshots are public: make sure they show nothing private.
3. "Ask for it to be published". It appears once whoever administers the installation approves it.

Changing the name, logo, addresses, permissions or listing takes it out of the directory until it is approved again.

[Connecting CeroDots bots](/ayuda/bots-cerodots) can serve as an example of a clear explanation: what it does, what permissions it needs and what it doesn't do. CeroDots has no listing in the directory.

## Reporting and withdrawing

Each listing has "Report". Whoever administers the installation can withdraw an application from the whole installation: all its authorizations and tokens are revoked, and it can't be authorized again while that lasts.

To read the directory from a program, see the [API](/ayuda/api).
