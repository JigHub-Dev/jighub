---
titulo: Freeze windows
resumen: Dates when a trunk accepts no changes, who can skip them and what is really stopped.
grupo: Conceptos de jig en la web
orden: 19
---

Before a release, during holidays or during a campaign, you can close the door to changes between two dates. Reading,
commenting and reviewing go on as usual: what you can't do is get changes in. About proposing, see "What it stops and what it doesn't".

## Setting a window

In the project, **Settings > Changes > Freeze window**. A person who administers the project sets it. You say:

- **What gets frozen**: the whole project or a single trunk.
- **From and to**, always in UTC. Without "From", it starts now. It lasts at most 92 days.
- **The reason**, which whoever finds the door closed will see.
- **Who can skip it**: up to 20 people who can already land changes in the project.

With **Repeat every week**, when one ends the next is set at the same time (UTC), for example every Friday at 18:00 until
Monday. It lasts at most 6 days, and removing it ends the series. To get something in just once, use a pass.

There is room for 20 unfinished windows. A window can't be edited: remove it and set another.

Without the web: `{{terminal}} congelaciones <org/project>` and `list_freezes` show them; `{{terminal}} congelacion crear|quitar`,
`create_freeze` and `end_freeze` set and remove them with the token of a person who administers the project. An agent
account can see them, but not set them, remove them or request a pass.

## The whole organization

An owner can freeze all projects at once: in the organization, **Changes > Freeze window**
(`/orgs/{org}/congelacion`). You choose each whole project or only its main trunk. In each project it shows as one more
window, with its passes, and it can't be removed from there: it is removed as a whole from the organization. A project that is created, unarchived or
arrives while it lasts gets it within about a minute. There is room for 10 unfinished ones.

`GET /api/v1/orgs/{org}/freezes`, `list_freezes` with `org` and `{{terminal}} org congelaciones <org>` show them.
They can also be set and removed without the web: `POST /api/v1/orgs/{org}/freezes` and `DELETE …/freezes/{id}`, `create_freeze` and `end_freeze` with
`org`, and `{{terminal}} org congelacion crear|quitar`. The token has to be an owner's, not restricted to projects and with
"organization-wide freeze windows" selected. An agent account can't.

## Skipping it

The people chosen as exceptions open a **pass** on the window's page, with a reason. The pass lasts one hour and applies
to what they do with their account: the web, the API and `jig`. It doesn't apply to their agents. The reason and what lands with the pass are
recorded in the audit log.

A person who can land changes and isn't an exception **requests a pass** with their reason: on that page, with `freeze_pass_request` or
with `{{terminal}} congelacion pedir-pase <org/project> <id> --motivo "…"`. Another person who administers the project approves or rejects it
on the web (if the freeze is organization-wide, an owner). Requesting it lets nothing in; if it is
approved, the pass lasts one hour. Whoever requested it can withdraw it and gets a notification with the answer.

## What it stops and what it doesn't

It depends on whether your installation's jig enforces the windows. The **Freeze window** page says which case is yours.

### When jig enforces the windows

jighub passes each window to jig and jig enforces it: the web, the API and `jig` are stopped, over the network and over the local socket, whether
for the whole project or a single trunk. jig's verifier doesn't revert on a frozen trunk either: it opens an incident that
waits for a person and shows on **Home**.

In a whole-project window, the short trunks of proposals stay open only if your installation's jig knows how to
leave them out: new versions can be uploaded, but not merged. With one that doesn't, jig closes them too and until it ends
no versions can be uploaded (commenting and reviewing are still possible); to keep proposing, freeze only `principal`. The **Freeze window** page says
which case is yours. After updating jig, the windows already set pick this up by themselves within about a minute.

While a trunk is frozen it can't be closed either, nor the project deleted.

If jig doesn't answer when you set, remove or open a pass, the window shows as **Not applied in jig** and is retried by itself; meanwhile
the web and the API already respect it. A removed one that jig hasn't confirmed may still stop `jig`.

Exceptions go by the identity jig knows each account by, so over the local socket, where it can't tell them apart,
passes don't work: to let something in you have to remove the window.

### With an older jig

| Where it comes in | Whole project | A single trunk |
|---|---|---|
| jighub web and API: edit, upload, merge, revert, suggestions, approve | Stopped | Stopped |
| `jig` from another machine, over the network | Stopped | Stopped if the installation's jig tells trunks apart; if not, you are only warned |
| `jig` over the server's local socket | Not stopped | Not stopped |
| Reverts that jig's verifier makes on its own | Not stopped | Not stopped |

With a jig that tells trunks apart, the permission names only those that aren't frozen. With an older one the permission is per
project and a single-trunk window can't deny it without closing the others too: the window's page says which of
the two cases is yours, and if you need it to stop `jig`, freeze the whole project. A permission handed out just before the start
is good for up to 5 minutes. If your installation talks to jig over its local socket, `jig` is not stopped in any case, and the
window's page says so.

With an older jig the short trunks of proposals are not frozen: versions can still be uploaded. What you can't do is
merge them.

"Merge when it passes" stays requested and merges when the window ends.

## If something gets in anyway

When a change lands on a frozen trunk, `principal` or another one (over the local socket, with a jig that doesn't enforce the window or
with a permission handed out just before), the project maintainer sees it in **Notifications** as "Skipped rules" and it is recorded in the
audit log. If there was an open pass at that moment, it is only recorded in the audit log. Nothing is reverted automatically.

## Through the API

`GET /api/v1/projects/{org}/{project}/freezes` lists the windows (`jig_pending`: jig doesn't have it yet; `removing`: removed and
not yet confirmed in jig; `proposals_open`: it covers the whole project and allows uploading proposal versions); `POST` sets one (`weekly` repeats it every week) and `DELETE …/freezes/{id}` removes it. The pass
is opened and approved only on the web. What a window stops answers 403 `cannot_land_now`. See [the API](/ayuda/api).
