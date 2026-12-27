---
titulo: Project properties
resumen: Your organization's own data, such as team or criticality, to classify projects and filter their list.
grupo: Cuentas y permisos
orden: 29
---

An organization can define its own properties, give them a value in each project and filter its project list by them.

## Defining them

Owners define them in the organization, **General > Advanced > Properties**. Each one is:

- **Text:** any one-line value is typed, such as the team name.
- **List:** you choose among the values you set, such as `alta`, `media` and `baja`.

Up to 20 properties are allowed, with names up to 40 characters (no colon), 50 values per list and values up to 100 characters.

The type can't be changed later. Removing a value from a list or deleting a property deletes that data from the projects that had it.

## Default value and required properties

- **Default value:** new projects are born with it, however they are created (also from a template or by
  forking). It doesn't change existing ones or those that arrive by transfer. In a list it has to be one of its values.
- **Required:** when editing a project it can't be left empty. It doesn't prevent creating projects: those that don't have it yet
  show in the list with "Missing:" and the property's name.

## Setting them and filtering

Whoever administers a project and belongs to the organization gives them a value in the project's **Settings > Who can > Advanced > Properties**. An archived project can't be changed.

In the organization's project list you can filter by one or several, also by those with no value ("No
value"). Every change is recorded in the audit log.

## Who sees them

Only people in the organization. Someone who sees a project because it is public, or because they collaborate on it without belonging to the organization, doesn't
see them. The filter and its suggestions come only from the projects you can read.

A project transferred to another organization doesn't take its values with it.

## Through the API

`GET /api/v1/orgs/{org}/properties` lists them; `GET` and `PATCH` on `/api/v1/projects/{org}/{project}/properties` read and set
values; `GET /api/v1/orgs/{org}/projects?property=equipo:pagos` filters, and `?property=equipo:` gives those that don't have it. See
the [API](/ayuda/api).
