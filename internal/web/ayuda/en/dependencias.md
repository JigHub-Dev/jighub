---
titulo: Dependencies and known vulnerabilities
resumen: What jighub reads from your lockfiles, who sees the vulnerability alerts and how to download the SBOM.
grupo: Conceptos de jig en la web
orden: 17
---

Under **Security**, **Dependencies**, each project shows the packages its lockfiles declare and the known vulnerabilities in the versions it uses. jighub reads the files; it installs and runs nothing from the project.

## What is read

`package-lock.json`, `npm-shrinkwrap.json`, `pnpm-lock.yaml`, `yarn.lock`, `go.mod`, `Cargo.lock`, `poetry.lock`, `uv.lock`, `Pipfile.lock`, `requirements*.txt`, `Gemfile.lock`, `pom.xml`, `*gradle.lockfile`, `composer.lock` and `packages.lock.json`. Those in folders of installed dependencies, caches or test data are not read (`node_modules`, `vendor`, `.venv`, `testdata` and the like).

Only the main trunk is looked at. It is recalculated in the background when a change that touches one of these files lands and when the vulnerability database is updated.

## The package list

It is filtered by name, ecosystem and file. **Declared** is what each manifest asks for, as written (`^1.2`, `>=2,<3`), and in which one; **Version** is the one the project uses according to its lockfile. A “not locked” package is asked for in a manifest but in no lockfile that was read: it is not known which version it uses. Manifests are read when the page opens (up to 40 of 256 KiB). From the [terminal](/ayuda/terminal), `{{terminal}} dependencias paquetes org/proyecto`.

## Licenses

When the lockfile writes each package's license, the list shows it and lets you filter by it, and the SBOM carries it. Only `package-lock.json` (versions 2 and 3) and `composer.lock` write it. jighub does not ask any outside registry: no data does not mean the package has no license. From the [terminal](/ayuda/terminal), `{{terminal}} dependencias paquetes org/proyecto --licencia GPL` (`unknown`: those that do not say it).

## What a file does not say

Not all formats say which dependencies are direct or which are development ones. When they do not say it, jighub leaves it blank: a package without the “indirect” or “development” mark can be one anyway. Under **Lockfiles** you see what each one does not make clear.

- **Without a lockfile**, `build.gradle(.kts)`, the `*.versions.toml` catalog, `.csproj`/`.fsproj`/`.vbproj`, `Directory.Packages.props`, `packages.config`, `Gemfile` and `composer.json` are also read, but only what says an **exact version**: with a range (`^1.2`, `~> 3`, `1.+`) it is not known what is used and it does not show. If its lockfile is next to it, the lockfile rules. Nothing is run: a version that comes out of code is not seen.
- **`pom.xml`** only brings the declared dependencies, not those they drag along (the transitive ones). A vulnerability in a transitive Maven one will not appear. A `gradle.lockfile` does list them.
- **`Pipfile.lock` and the Gradle ones** do not say which are direct.
- **Who requires whom** depends on the format: if it does not record it, there is no chain to show.

## Alerts

jighub compares each version with the OSV vulnerability database. It downloads the whole one of each ecosystem that some project uses (npm, Go, PyPI…) and compares here: the names of your packages do not leave the installation. Each alert carries the severity, since which `@N` jighub saw that version with the vulnerability, which version to upgrade to and in which file it is. **Upgrade to** is the highest of the versions that fix that package's open alerts; if one has no published fix, it says so.

Alerts are seen by those who can land changes in the project. Those who only read do not see them, nor do visitors of a public project. When a critical or high alert appears, the project's maintainer gets a notification.

To fix one, bump the version and land the change: the alert closes on its own. If it does not need fixing, a maintainer can **dismiss** it writing the reason. It stays in the list of dismissed ones, with who did it, and in the audit log; it can be reopened.

If the page says an ecosystem has not been checked yet, no alerts for its packages means nothing. It happens in the first minutes after a project starts using it, while its database arrives, and when the installation has `JIGHUB_OSV=off`. The database of an ecosystem no project uses is removed after seven days.

An archived project is not recalculated: the page shows what was last calculated and the date of the vulnerability database it was compared with. Vulnerabilities published later are not checked.

## When reviewing a change

If a proposal touches a lockfile, its page has the **Dependencies** panel: when you press, it says which packages it adds, removes or changes version and, if you can land changes, which known vulnerabilities it brings and which it fixes. On an `@N`, the **Dependency changes** button does the same, and when comparing two `@N`, **Changed dependencies** gives everything that changed between them (useful for release notes). From the [terminal](/ayuda/terminal), `{{terminal}} dependencias revisar org/proyecto --propuesta N` (or `--cambio @N`, with `--desde @N` for a range). It is information for review: it does not prevent merging.

## Who depends on your project

On the dependencies page, **Who depends on this** shows which other projects, among those you can see, have in their lockfiles what this one publishes, and in which version. Look at it before releasing something that breaks. It is compared by name, so a public package can have the same name. From the [terminal](/ayuda/terminal), `{{terminal}} dependencias dependientes org/proyecto`.

## Across the whole organization

On your organization's page, **Dependency alerts** (`/orgs/ORG/dependencias`) gathers the open alerts of its projects: how many each one has by severity and the most severe first. Only the projects in which you can land changes come in; nothing shows of the others, not in the figures either. From the [terminal](/ayuda/terminal), `{{terminal}} dependencias ORG`; through the API, `GET /api/v1/orgs/{org}/dependency-alerts`, and in MCP, `dependencies` with only the organization.

## Where a package is used

In the organization's dependency alerts, **Where a package is used** (`/orgs/ORG/dependencias/uso`) searches an exact name in the lockfiles of the projects you can read and says in which it is, in which version and in which file. Nothing shows of the others. It does not count what a manifest asks for without a lockfile. From the [terminal](/ayuda/terminal), `{{terminal}} dependencias uso ORG paquete`; through the API, `GET /api/v1/orgs/{org}/dependency-usage?name=`, and in MCP, `dependencies` with the organization and `package`.

## Map across projects

In the organization's dependency alerts, **Map across projects** (`/orgs/ORG/dependencias/mapa`) says who uses whom: which project takes a package or module that another publishes, with the version it asks for and the files that import it. It has a drawing (arrows go from the user to what it uses) and the same information as a table. Only the projects you can read come in, up to 100; nothing shows of the others.

- It is crossed by the package name each manifest declares, so a public package can have the same name.
- Imports are looked at in Go, JavaScript and TypeScript, Python and Rust, up to 60 files per project. “Not checked” means it is not known, not that it is not used.
- It is calculated when you open it by reading the files: nothing is run or stored. What does not fit within the limits is said at the top.

From the [terminal](/ayuda/terminal), `{{terminal}} dependencias mapa ORG`; through the API, `GET /api/v1/orgs/{org}/dependency-map`, and in MCP, `dependencies` with the organization and `map`.

## In which order to land a change

In the map, **Order to land a change** puts first what is used and then what uses it. Choose the project where the change starts and it shows that one and everything that depends on it, directly or indirectly; things in the same step can go at once. If several projects use each other in a circle they come out together and marked as a cycle: you have to land them at once or break it. It is a suggestion, it prevents merging nothing. From the [terminal](/ayuda/terminal), `{{terminal}} dependencias mapa ORG --desde proyecto`; through the API, `?from=proyecto`, and in MCP, `dependencies` with the organization, `map` and `from`.

## Different versions

The map lists the packages that two projects declare differently, with what each asks for, the locked version if it is recorded and the manifest. What is written is compared: `^1.2` and `^1.4` show as different even if today they lock the same version. Links within the tree itself (`workspace:`, paths) do not count.

## SBOM

The **SBOM SPDX** and **SBOM CycloneDX** buttons download the list of the trunk's packages. It does not include the alerts. Whoever can read the code can download it.

You can also request that of an earlier moment: at the end of the page, **SBOM of an earlier @N**, and on each release's page, **This release’s dependencies (SBOM)**. It is put together when requested by reading the files as they were, so it requires being signed in. If some file could not be read or something falls outside the limits (50 files and 32 MiB), the document says so inside. From the [terminal](/ayuda/terminal), `{{terminal}} dependencias sbom org/proyecto --cambio @N` or `--version v1.0`; through the API, `…/dependencies/sbom?change=N` or `?release=v1.0`; in MCP, `dependencies` with `sbom` and `change` or `release`.

## Through the API and for agents

Everything is in the API (`/api/v1/projects/{org}/{project}/dependencies`, see [the API](/ayuda/api)) and in the MCP server, with the `dependencies` and `triage_dependency_alert` tools. The same permissions as on the web apply.

## Limits

Per project: 50 lockfiles, 20 MiB per file, 20,000 packages, 100,000 relations between them and 5,000 open alerts (the most severe are kept). If something is left out, the page says so. The “comes through” chains are counted up to 20 packages.

If a lockfile can no longer be read, the last good reading is kept and its alerts stay open.

## What it does not do yet

It does not open proposals with the update, does not look for licenses outside your files or impose which are allowed, does not analyze whether your code calls the affected function and does not look at trunks other than the main one.
