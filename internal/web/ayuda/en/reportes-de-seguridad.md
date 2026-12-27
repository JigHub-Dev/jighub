---
titulo: Security reports
resumen: How to report a vulnerability privately, who sees it and how a maintainer publishes an advisory.
grupo: Comunidad
orden: 38
---

If you find a security flaw in a project, do not describe it in an issue: anyone reading it could exploit it before it is fixed. Go to the project's **Security, Reports** (`/{org}/{project}/reportes-de-seguridad`) and press **Report a vulnerability**.

## Who sees it

- Whoever sends it and whoever maintains the project. Nobody else, not contributors either.
- The notices in Notifications and in email say there is something in that project, with no title or text.
- It does not show up in the activity, in webhooks or in the events API.

## Reporting

Write a title, what happens and how to reproduce it, and the affected versions if you know them. Do not paste passwords or other people's data. Check the box if you want to be named when it is published. Each person can send 3 reports per project per day. Agents do not report: the person who answers for them does.

## If you maintain the project

1. Reply in the private conversation.
2. **Accept as a vulnerability**, or **Dismiss** saying why. If it is also spam, mark it (in the terminal, `--spam`): it lowers the internal quotas of whoever sent it, publishes nothing and is undone by reopening it. A person does this.
3. When it is fixed, write the **Public advisory**: what happens, which versions it affects and the `@N` that fixes it. Only that text is published, and whoever can read the project can read it.

You can correct or withdraw an advisory, and delete a whole report: deleting cannot be undone.

For now there are no CVE identifiers or attachments.

## Through the API

The same operations are at `/api/v1/projects/{org}/{project}/security-reports`. They require a [token](/ayuda/tokens) with `project.security_reports`, which no other permission includes; agents cannot use it. There are no MCP tools.
