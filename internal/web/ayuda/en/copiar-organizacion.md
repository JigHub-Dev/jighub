---
titulo: Copying settings to another organization
resumen: If you run several organizations, compare them and bring into one what you already set up in another.
grupo: Cuentas y permisos
orden: 31
---

For people who run several organizations (an agency, a company with subsidiaries). You need to be an owner of both.

## Compare

In the organization you want to make like the other one, in its settings: **Security > Security**, **Compare or copy the settings of another of your organizations**, and type the short name of the source one. Nothing changes.

Without opening the web: `jh org config comparar <org> <source>`, `compare_org_settings` through MCP or `GET /api/v1/orgs/{org}/config-compare?from=` in the API. With a token you need `org.security.read` selected.

What is compared:

- **Member privileges**: who creates projects and teams, up to what visibility, the base permission and who gives access to outside people.
- **Security**: two steps or passkey, session length, members and email notifications only from your domains, approval of new access and the highest role for agents.
- **Custom roles**, by name.
- **Teams**, by short name.

## Copy

Only on the web, with your session and after confirming it's you. You check what you want and press **Copy the checked items to** (followed by the organization's name). Each setting is saved as if you changed it in its form, with the same checks: to require two steps you have to comply yourself, to limit to your domains you need a verified one in the destination, and a session limit that yours already exceeds asks you to confirm. If one fails, the others go through and you are told which one failed and why.

The copy **gives nobody anything more**:

- A setting is copied only if it tightens. What would loosen is shown and changed by hand.
- A missing team is created **without people or access**, with its description and its review assignment. It is only nested inside another if that other one is created in the same copy. Existing ones are not touched.
- A missing custom role is created, without assigning it to anyone. One that is already assigned gets no permissions added. If some are removed, its holders lose them and the comparison warns you. A role's base is not changed.
- Nothing is deleted from the destination.

People, access, secrets, single sign-on, domains, tokens, webhooks and [organization rules](/ayuda/reglas) are not copied.

If something changes in either of the two between the comparison and the copy, that change is not applied and shows up again.

The destination's audit log records each setting changed and, in addition, one entry with the source organization.
