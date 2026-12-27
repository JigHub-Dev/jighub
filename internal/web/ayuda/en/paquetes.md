---
titulo: Packages
resumen: Publish and install npm, Cargo, PyPI, container and file packages from a project.
grupo: Conceptos de jig en la web
orden: 17
---

A project publishes **packages** and others install them. There are five formats: npm, Cargo (Rust), PyPI (Python), containers and loose files, and all are used with the usual tool. The name is unique in the organization and each version says which project and which `@N` it came from.

A project's are in **Trunk, Packages**. The whole organization's, in its **General > Packages**.

## Your installation's commands

`jh paquete como organizacion/proyecto` writes what you have to copy to publish and install, with this installation's address, and says whether your token can publish. Over MCP, `list_packages` with `how=true`. `jh paquete ver` and `get_package` also give the command to install the latest version.

## The token

Create a token in Settings > Machines & keys > Tokens. To install, **Install packages** is enough; to publish you need **Publish and withdraw packages**. A read-only token never publishes, nor does the land one. Keep it in the `JIGHUB_TOKEN` variable, not in a project file.

## Publishing from CI

Don't keep any token in CI. In the project's CI identity create a policy with the **Publish and withdraw packages** permission and, in the job, exchange its identity for a token that lives minutes. It's the example the policy itself gives, with one more line, `audience`:

```
TOKEN=$(curl -sSf https://your-jighub/oauth/token \
  -d grant_type=urn:ietf:params:oauth:grant-type:token-exchange \
  -d subject_token_type=urn:ietf:params:oauth:token-type:jwt \
  -d audience=https://your-jighub/registry \
  -d jighub_org=organizacion -d jighub_project=my-project \
  --data-urlencode "subject_token=$OIDC" | jq -r .access_token)
export JIGHUB_TOKEN=$TOKEN
```

That token only works for that project's packages, and only publishes if the policy allows it.

## npm

In `.npmrc` (change the address and the organization):

```
@organizacion:registry=https://your-jighub/registry/npm/
//your-jighub/registry/npm/:_authToken=${JIGHUB_TOKEN}
```

In `package.json`:

```
{ "name": "@organizacion/my-package", "version": "1.0.0",
  "jighub": { "project": "my-project" } }
```

Then, `npm publish`, `npm install @organizacion/my-package` and `npm dist-tag`. Without `"jighub"`, a `repository` pointing to the project works, or the package being named like it. With `"tx": 12` inside `"jighub"` you say which change it comes from; otherwise, the tip at the moment of publishing is recorded.

## Rust (Cargo)

In `.cargo/config.toml` (for a private project, the address ends in `/privado/`):

```
[registries.organizacion]
index = "sparse+https://your-jighub/registry/cargo/organizacion/privado/"
credential-provider = "cargo:token"
```

The token goes in `CARGO_REGISTRIES_ORGANIZACION_TOKEN`. Then, `cargo publish --registry organizacion`, `cargo add my-crate --registry organizacion` and `cargo yank`. The crate belongs to the project `repository` says in `Cargo.toml`, or the one named like it.

## Python (PyPI)

```
UV_PUBLISH_TOKEN="$JIGHUB_TOKEN" uv publish --publish-url 'https://your-jighub/registry/pypi/organizacion/' dist/*
pip install --index-url "https://__token__:${JIGHUB_TOKEN}@your-jighub/registry/pypi/organizacion/simple/" my-package
```

`twine upload` also works, with `__token__` as the user. Packages from a public project install without a token. Use `--index-url`, not `--extra-index-url`: with two indexes, `pip` may pick from pypi.org a package with the same name. The package belongs to the project `[project.urls] jighub` says, or the one named like it.

## Files

```
curl -f -X PUT -H "Authorization: Bearer $JIGHUB_TOKEN" --data-binary @app.tar.gz \
  "https://your-jighub/registry/generic/org/project/name/1.0.0/app.tar.gz?tx=12"
```

Each version carries one file. With the `X-Checksum-Sha256` header jighub checks that it arrived whole.

To take a project's with you: `jh paquete bajar organizacion/proyecto --en carpeta` downloads the file of each current version, checks its SHA-256 and leaves them in `formato/nombre/versión/`. Repeating it only downloads what's missing. With `--paquete nombre`, only that one; with `--version 1.2.0` (or a tag, such as `latest`), only that one.

## Containers

You use `docker` without installing anything else. The image is called `your-jighub/organizacion/nombre:etiqueta`, with a single name after the organization:

```
echo "$JIGHUB_TOKEN" | docker login your-jighub -u token --password-stdin
docker build --label jighub.project=my-project -t your-jighub/organizacion/nombre:1.0.0 .
docker push your-jighub/organizacion/nombre:1.0.0
docker pull your-jighub/organizacion/nombre:1.0.0
```

The first push has to say which project it belongs to: with the `jighub.project` label or by naming the image like the project. A tag with a version number (`1.0.0`, `v2.1.0-rc1`) never moves to another image; the others (`latest`, `1`, `1.2`) do move. Each layer is stored and counted once per image. A layer takes at most 2 GiB, and across all versions of an image, also 2 GiB of distinct layers.

## Versions

A published version **is not overwritten**. A maintainer of the project can **withdraw** it: the file is deleted and there remains the mark that that number was already used, forever. They can also ask to keep only the latest ones; those with a tag aren't touched.

**What an agent removes isn't deleted: it goes to the project's trash.** The version stops being offered (`latest` moves to another and npm marks it as deprecated), but whoever names it by number or tag can still download it, and the number stays used. It's restored with `jh quitado` (or the API and MCP); permanently removing it is for a person. 
**Publishing doesn't delete either.** With a cap on versions, the ones left over when publishing go to that same trash, whether an agent or a person publishes. They're restored the same way, and with a tag they stay; without it, the next publication sends them there again. While in the trash they still take up space.

When saving the number of versions to keep, those left over at that moment are permanently deleted if a person does it; if an agent lowers it, they go to the trash. That's why, with a number a person set, an agent can't remove or move a tag if doing so would leave a version outside the cap.

With npm: `npm unpublish @organizacion/my-package@1.0.0`. For files: `DELETE` on the address without the file name.

## Who sees them

The same people who see the project. If the project is private, whoever can't see it gets a response as if the package didn't exist.

If the installation's administrators close a project (by moderation or by suspending its account), its packages are neither served nor accepted, not even for its members.
