---
titulo: Automatic references
resumen: Show JIRA-123, or your ticket system's number, as a link in a project.
grupo: Conceptos de jig en la web
orden: 18
---

If your team tracks tickets in another system, the project can link them by itself. You define a prefix, such as `JIRA-`, and an
address with `<num>` where the number goes, such as `https://ejemplo.atlassian.net/browse/JIRA-<num>`. From then on `JIRA-123` is
shown as a link to `https://ejemplo.atlassian.net/browse/JIRA-123`.

## Where it is configured

In the project, **Settings > Automation > Advanced > References**. Whoever administers the project (maintainers and owners) changes it, and each change is recorded
in the audit log. Each reference is changed in place, without removing it. The [API](/ayuda/api) allows it too, as do the terminal
(`jh referencias lista|crear|editar|borrar`) and the MCP tools `list_autolinks`, `set_autolink` and `delete_autolink`.

## The organization's

An owner of the organization defines in the organization's **Automation > Advanced > References** those that apply to all its projects; before saving
they're asked to confirm their identity. If a project has one with the same prefix, in it the project's wins. When a
project is transferred, the previous organization's stop applying. Someone outside the organization sees the links in its public
projects, but not the list. They're also changed over the API, the terminal (`jh referencias crear|editar|borrar ORG …`) and MCP,
with an owner's credential that has `org.defaults` checked and isn't limited to projects.

## Where they show

In issues, proposals, comments, reviews, the reasons and notes of changes and the page of each
release of that project (title and notes). Also in the reasons in Trunk, in histories, in Compare, in Search and in
"Pull new changes". Where the whole row is already a link (multi-project lists, "Notifications"), in the releases feed and in
files, such as a README, the text comes out without a link. It also applies to what was written before adding the reference.

## What gets linked

- The prefix, ignoring case, followed by a number: `JIRA-123` or `jira-123`, not `XJIRA-123`.
- Nothing inside code or another link.
- In a comment or a description, to write it without a link put it as code or write `JIRA\-123`.
- In one text at most 200 are linked.

## What is accepted

- Up to 20 references per project and 20 per organization.
- Prefixes of 2 to 20 unaccented letters, numbers, hyphen or underscore, starting with a letter and not ending in a number.
- `https://` or `http://` addresses of up to 500 characters, without username or password and with `<num>` outside the server's
  name.

jighub never visits those addresses: it only sets the link.
