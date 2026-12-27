---
titulo: Project templates
resumen: Start a project with another's files, labels and settings.
grupo: Empezar
orden: 3
---

A **template** is a project marked so that others can start from it: with its structure, its `jig.toml` and its labels, without its history.

## Marking a project

Whoever maintains it goes to **Settings > Storage & delete > Archive, transfer or delete** and presses **Use as a template**. The mark gives nobody access. Anyone uses a public template; one that is not public can only be used by someone who can already write to it, the same as for forking.

## Creating from one

1. Open [New project from a template](/nuevo/plantilla).
2. Choose the template and the organization, and type a name.
3. Press **Create project**.

Creating requires the usual: being a maintainer of the organization. The new project counts towards its limits, like any other.

## What is copied

- the files at the tip of the main trunk (`principal`), with their executable bit, in a single `@1`;
- the labels and topics;
- the settings for interaction, proposals, trunks, leaked secrets and who edits the wiki;
- which sections are turned off (issues, wiki and discussions);
- the project image, if one was uploaded. It is its own copy, counted in the new project's storage.

If the template is from **the same organization** you create in, also:

- the values of its properties;
- its automatic references, only if you administer the template.

An agent copies the image only if its token has **Set a project’s image** (`project.image`), it works on the new project and whoever answers for it can. Properties and references require being able to adjust both projects. If any of this cannot be set, the project is still created and you are told what is missing.

The history, issues, proposals, conversations, wiki pages, releases, members and their roles, tokens, task secrets, webhooks, mirror, automations, recurring issues and environments are not copied.

Nor are the `.env`, `.env.*` files (except the example ones), `.envrc` and `.netrc`: when creating you are told which were left out.

## Visibility

- The new project **is born at most as visible as the template**. Its owner decides after that.
- A template that is not public can only be used to create projects of **its own organization**.

## When it will not create

- **There seems to be a secret** in a file: remove it from the template. If it is not a secret, mark it as a false positive in the template's leaked secrets.
- **There are symbolic links**: they cannot be copied.
- **It is too large**: at most 2000 files and about 2.8 MB of content are copied.

If something fails halfway, no half-made project is left: whatever had been written to jig is deleted.

## Through the API

`GET /api/v1/orgs/{org}/templates`, `POST /api/v1/orgs/{org}/projects/from-template` and, to mark one, `PUT` and `DELETE` on `/api/v1/projects/{org}/{project}/template`. See the [API](/ayuda/api).

## From the terminal

`jh proyecto plantillas organizacion` lists them and `jh proyecto crear organizacion/nombre --plantilla organizacion/base` creates from one.

## From an agent

With MCP, `list_project_templates` gives those that can be used in an organization and `create_project_from_template` creates the project. The token needs the permission to create projects.
