---
titulo: Organization rules
resumen: The minimum an organization asks of all its projects, and what happens to what no longer complies.
grupo: Cuentas y permisos
orden: 25
---

An organization sets a minimum for all its projects. A project can ask for more in its own settings; never for less.

## What can be required

| Rule | Where it is set | Effect |
|---|---|---|
| Maximum visibility: internal or private | Organization | No project is born or moves to anything more open, whether it comes from the web, the API or a fork. |
| Review required | Organization or project | Only a proposal merged by a person who put nothing into it lands on the main trunk. |
| Maximum token lifetime, from 1 to 90 days | Organization or project | A longer-lived token does not work there. The shorter of the two caps is the one that applies. |
| Mandatory second step | Organization > Sign-in & security > Security | Without a passkey or two-step verification its projects do not open. It applies to members and outside collaborators. |
| No pushing to external repositories | Organization | No project sends its code to an outside git ([git push](/ayuda/espejo-saliente)); existing pushes stop. |
| Minimum oks to merge, and whether they drop when a new version comes in | Organization or project | No proposal is merged with fewer. A project can ask for more. |
| Resolved conversations | Organization or project | A proposal with open threads on the diff is not merged. |

Owners change them from the web, confirming it is them: in the organization, **Changes > Rules**; in a project, **Settings > Changes > Rules**. Every change is recorded in the audit log. The [API](/ayuda/api) lets you read them, not change them. In a project, oks and resolved conversations are requested separately, in the Proposals list, **Before merging** (see [Reviewing a proposal](/ayuda/cambios)).

## With review required

- The web editor and file upload create a proposal, also for someone with write permission.
- `jig land`, CI and agents carry no direct landing permission, and `jig start`, `sync` and `resolve` do not work
  in that project either. Upload the change as a proposal from the web or the API.
- The proposal is merged by a person with write permission who has not written or edited it, neither they nor an agent of theirs.
- **Pull from the original** stops; the screen says so before you turn the rule on and in each project.
- Reverting still lands without review when it is the exact revert that the server computes: a broken trunk does not wait. If it
  conflicts, nothing lands; what you fix by hand goes as a proposal. Reverting a revert (also the verifier's) puts
  code back, so it requires a proposal. Reverting a normal change brings back what was there before it, including what landed
  without review before the rule.

The jig permissions already issued last at most 5 minutes.

## What no longer complies

Turning a rule on does not close, delete or revoke anything by itself. The organization's **Changes > Rules** page lists what does not comply:

- **Projects more open than the cap:** they stay that way until an owner closes them. Once closed, they cannot be reopened.
- **Longer-lived personal and agent tokens:** those issued before the rule are valid until their date.
- **Connected applications and machines:** they renew on their own, so they stop working in the organization when the cap's days have passed, counted from when it takes effect. Signing in again restarts the period.
- **SCIM tokens:** valid until their date.

## Revoking what does not comply

The **Changes > Rules** page says how many credentials do not comply and still work. **Revoke non-compliant ones** cannot be undone:

- The tokens of the organization's agents and what only works in it are revoked entirely. If a SCIM token falls, synchronization stops until you set another.
- Those that also work outside stop working here and are unchanged elsewhere.

In a project's **Settings > Changes > Rules**, the same button only cuts off that project. Shortening the cap later does not give anything its time back: what was issued with the rule in place that exceeds the new cap stops working immediately.

Rules only weigh on the organization's projects: a token that also works in another one keeps working there.

## Member privileges

On the same page, owners take away from non-owners what they do not want them to do. It also applies to their agents and tokens. Without touching anything, everything stays as always.

| Privilege | What changes |
|---|---|
| Only owners create projects | No creating, forking, bringing a repository, using a template or receiving a transfer. An organization's agent does not create either. |
| Only owners create teams | Existing teams are still managed the same way. |
| Only owners give access to outsiders | Someone who is not in the organization only gets a project from an owner: not the direct role, not an approved access request, nor another person's pending invitation or link. Those who were already there can only have their role lowered or removed. A member's agent counts as inside. |
| Up to internal, or private only | Someone who is not an organization owner does not create or open a project above that, even if they own the project. Closing it is always possible. |

**Base permission.** Being a member gives, in internal and public projects, the role you have in the organization. Owners can leave it at “contributor at most” or “read at most”: from that moment, writing to or adjusting a project requires direct access or a team's. It does not touch private projects, owners, or access given to a person or a team. A member who falls short because of this rule is told by the API, `jh que-puedo` and MCP that it is because of it; someone who is not in the organization is told nothing. This one does change what people can do in projects that already exist; [Who can do what](/ayuda/quien-puede) shows how it ends up.

They are changed only on the web. An agent reads them with `jh organizacion privilegios <org>`, `GET /api/v1/orgs/{org}/member-privileges` or the `member_privileges` tool.

## History

`GET /api/v1/projects/{org}/{project}/rules/history`, the `rule_history` tool and
`{{terminal}} proyecto historial-reglas <org/project>` say who changed a project's rules (freezes,
review, oks, protected markers and what the organization sets), what they stopped and who skipped them, the most
recent first. Whoever has the project's settings sees it. Protected zones are in `jig.toml`: their history is that
file's.

## Trying a zone before setting it

`GET /api/v1/projects/{org}/{project}/rules/simulate?path=migrations/**&last=200`, the `simulate_zone` tool and
`{{terminal}} proyecto simular-zona <org/project> 'migrations/**'` say which of the last changes on the main trunk
a protected zone with those patterns would have held, and from which agents. They change nothing: the zone is written in `jig.toml`.

Related: [Freeze windows](/ayuda/congelacion), [Permissions, roles and visibility](/ayuda/permisos), [Tokens](/ayuda/tokens).
