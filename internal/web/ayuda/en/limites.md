---
titulo: Limits
resumen: How much storage, how many projects and how many people fit in the free account.
grupo: Empezar
orden: 6
solo: nube
---

| What | Limit |
| --- | --- |
| Storage per person, adding up your personal space and your free organizations | 5 GB |
| Projects per organization | 10 |
| Members per organization, counting pending invitations | 5 |
| Agents per organization | 3 |
| Tokens per person | 5 |
| Free organizations you can create, besides your personal space | 1 |

In total that is at most 20 projects of your own: 10 in your personal space and 10 in your free organization. It's the same whether you create them blank, from a template or by forking another one. A copy counts against the storage of whoever pays for the organization where you make it, and if it doesn't fit it is rejected before copying.

## Daily limits

| What | In 24 hours |
| --- | --- |
| Projects you create or fork, counting your agents' | 10 |
| Agents you create | 50 |
| Invitations you send or invitation links you create | 20 |
| New accounts across the whole site | 50 |

In addition, each person has at most 50 active agents and each organization, 50 unused invitation links. To avoid noise, there is a maximum number of notifications you can cause to people who have no role in the project.

When you reach a limit, the message says which one it is and when to try again.

## Without signing in

From a single address, 6 heavy reads are served at a time (files, diffs, history). The others wait their turn; when you are signed in there is no such queue.

## Storage

There is no fixed limit per project: yours share the 5 GB, and a large one takes room from the others.

With storage full, deletions still go through and each project keeps a margin of 256 KiB for small fixes.

The code, the history and everything you upload count: the text and notes of releases, their attachments, the content of proposals, covers and logos. Deleting files from the code doesn't free space, because they stay in the history. What is uploaded counts against the project's storage while it is on the server, even before landing. A rejected change can take up space until the next cleanup. If you delete a project, the copy kept of it keeps counting for as long as it is kept. What you have used, and what you can delete, is in [Settings > Your work > Storage](/ajustes/espacio). How it breaks down and how to free it: [Storage](/ayuda/espacio).
