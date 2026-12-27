---
titulo: Access review
resumen: What has gone unused for a while in the organization, and how to remove it in one go.
grupo: Cuentas y permisos
orden: 23
---

## What shows up

Two lists in one, for organization owners:

- **Accounts** (people and agents) with access here that have gone unused for the number of days you choose (90 if you do not say otherwise, from 30 to 365).
- **Credentials** of the organization: its agents' tokens and sessions, CI policies, installed applications, runners and directory tokens.

Something just granted is not included, even if it has not been used yet.

## What counts as use

The date is the most recent one jighub has recorded: a session, a known device, a passkey, a sign-in with a provider, a token, an authorized application or an API request, anywhere in the installation, and what the account did in this organization (audit log and conversation).

Reading is not recorded organization by organization: a person who uses jighub daily elsewhere does not appear here even if they have not looked at anything in this organization. If there is no date at all, it says **No use recorded**.

## Removing

Check what is no longer needed, review the confirmation list and remove. Each thing goes its usual way:

- A member leaves the organization, with their projects, what belongs here in their tokens and their runners.
- An outside collaborator loses their roles.
- A credential stops being valid.

It is recorded in the audit log. If one cannot be removed, it says why and the rest carry on.

From here you cannot touch owners, yourself, or whoever manages the directory (SCIM). That is changed in **Who can > Members** or at the identity provider. Nor someone with a duty (security or billing): remove it first in **Who can > Advanced > Duties**. If an account has a custom role, the row says so before you remove it.

## Agents

An agent with the `org.access.review` permission checked, and whose owner is an organization owner, can see the review and remove unused accounts. It cannot give anyone access or remove something that was used within the period. Credentials are removed by a person.

## Reminder

Every three months, if something is unused, owners get a notification. It is turned off and on at the bottom of the review page.
Turning it off belongs to a person: an agent can turn it on, but not off (not through `jh`, MCP or the API either).

## From elsewhere

| Where | How |
|---|---|
| Web | Organization > Who can > **Who can do what**, **Review what has gone unused for a while** |
| `jh` | `jh accesos revisar acme`, `jh accesos retirar acme --claves C1,C2 --confirmar`, `jh accesos recordatorio acme --apagar` |
| MCP | `access_review`, `retire_unused_access`, `set_access_review_reminder` |
| API | `GET` and `POST /api/v1/orgs/{org}/access-review`, `PUT …/access-review/reminder` |

## Which version each account uses

Whoever administers the installation sees, in `jh instalacion cuentas` (MCP `instance_accounts`, API `GET /api/v1/instance/accounts`, field `clients`), the last version of `jh` and of `jig` each account came in with, and the day. It helps to know whom to warn before removing something old.

The program itself says its version. **no version** (in `jh`, `no version`) means it did not say: an old `jh`, or `jig`, which does not send it yet. Only the last one per program is kept for each account, with no IP or history. It appears in your data download and is deleted with the account.
