---
titulo: Organizations with many people
resumen: Search, filter and download the list, and add or change many members at once.
grupo: Cuentas y permisos
orden: 23
---

## Searching and filtering

In **Who can > Members** you can search by name or username and filter by role and by people or agents. The filter box appears when there are more than ten members.

## Adding several at once

Below the form for adding, **Add several at once** (or **Invite**, where adding means inviting): paste the usernames, up to 100, and choose reader, contributor or maintainer. These are accounts that already exist.

It is the same as adding them one by one, with their limits: in the cloud each person can send 20 invitations in 24 hours and an organization can have 50 unanswered, and the plan's quota rules. When it finishes you are told who didn't get in and why. If what runs out is the quota, the remaining ones are not attempted.

## Changing many at once

In **Who can > Members**, check the boxes (or **Select all N in the list**, which respects the filter) and choose what to do **With selected**:

- Give them a role: reader, contributor or maintainer.
- Remove them from the organization. You need to check "Yes, remove the selected ones" and confirm it's you.
- Add them to a team or remove them from it.

An owner decides role and removal. Teams are decided by whoever administers them, and only if they already have what the team gives. At most 200 accounts go at once.

Each account gets the same treatment as if you changed it alone: those managed by your company's directory can't be removed from here, and every change is recorded in the audit log. Owners and your own account don't change role or leave in bulk, and nobody is made an owner in bulk. When it finishes you are told whom it wasn't applied to and why.

It can only be done on the web: changing members is for people.

## One team across many projects

On a team's page, **Change access to several projects**: check the projects and choose reader, contributor or maintainer, or remove the access given to the team. Only projects whose access you decide are listed, and what the team inherits from a parent team is changed in the parent. The owner role isn't given in bulk. Web only, like each project's access.

## Downloading the list

**Download CSV** downloads the members shown with the filter applied: username, name, type, role, since when and their teams. Any member can download it, because it is what the screen already shows, and it is recorded in the audit log. Deactivated accounts aren't included.

Outside the web:

```
jh organizacion miembros acme --csv > miembros.csv
jh organizacion miembros acme --papel maintainer --csv
```

In the API it is `GET /api/v1/orgs/{org}/members-export`, with `q`, `role` and `kind`. In MCP, `list_members` with `csv`. All require `org.read`.
