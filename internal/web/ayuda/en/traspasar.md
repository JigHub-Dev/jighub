---
titulo: Transferring a project
resumen: Move it to your personal space or to another organization.
grupo: Cuentas y permisos
orden: 27
---

A project can change owner without losing its history, its issues, proposals, discussions, wiki or releases. It's in **Settings > Storage & delete > Archive, transfer or delete, Transfer**.

## Who can

A person with their session who is **owner of the organization** that has it and who can also **create projects in the destination** (your personal space, or an organization where you're a Maintainer or Owner). It asks you to confirm it's you and type the project's name.

## Asking another person or organization

If you can't create projects there, on the same screen type the name of the person or organization and request the transfer. You need to be an owner of the organization that has it, confirm it's you and type the project's name.

- The request is answered by the person, or an owner of the organization, from **Organizations**.
- Until they accept they gain no access. They see the origin, the name, who asks, with what visibility it would arrive and how many things are kept or deleted, without their names.
- To accept they confirm they are who they say. Everything is checked again (also that you're still an owner) and the same transfer is done. Whoever accepts becomes Owner of the project.
- It expires after 7 days. You can cancel it earlier. There's only one pending per project.
- There are caps: 10 requests a day, 3 a day to the same destination, and a 30-day wait if they reject it.

## Who keeps access

- **Those who lose it** are those who got it through the previous organization: its membership, its teams and that organization's agents.
- **Those who keep it** are those who had it given person by person, unless the destination has them blocked.
- Whoever transfers it stays as Owner of the project.
- Pending invitations to the project are cancelled.

The screen shows both lists before confirming.

## What is removed and has to be set up again

Task secrets, assigned runners, CI identity policies, project webhooks, mirror, SSH key, automations, recurring issues, what was set to "merge when it passes" and website (it's turned off). That organization's labels that were applied become project labels.

## What governs from that moment

The destination's rules: maximum visibility, allowed networks, single sign-on and review. An **internal project arrives private**. It counts against the destination's project and storage quota.

## The old address

It takes whoever can see the project to the new one; others get a response as if it didn't exist. It stays reserved: nobody can create another project there. If the project comes back, it recovers its address. The project's name in jig doesn't change, so `jig` folders and commands keep working.

## When it can't be done

- It's archived.
- It isn't public and has forks, or it's a copy of a project that isn't public.
- It has published packages.
- There is a migration, a task, an upload or a proposal merge not finished.
- The administration has it closed, or one of the two organizations.
- The destination already uses that name, or has no quota left.

It's recorded in the audit log of both organizations and their owners are notified.
