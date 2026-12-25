#!/usr/bin/env bash
# [verify] affected de jig.toml: dice qué paquetes probar según lo cambiado desde el último @verde.
# Entrada (stdin): una línea por ruta, «A|M|D<TAB>ruta». Salida (stdout, contrato de jig): ALL, NONE o paquetes como
# ./internal/x, con los que solo dependen del cambio detrás de @dependents. Las explicaciones van por stderr.
# Probar a mano: printf 'M\tinternal/jigd/client.go\n' | bash scripts/jig/afectadas.sh
set -uo pipefail
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/env.sh"
cd "$JIG_ROOT" || exit 1

todo() {
  echo "afectadas: batería completa: $*" >&2
  echo ALL
  exit 0
}

tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT
cat >"$tmp/cambios"

# Sin el Go de templ y sqlc faltan paquetes e importaciones.
bash scripts/generar.sh go >&2 || todo "no pude generar el código"

# Con las etiquetas de los dos sistemas: se puede probar en un Mac o en Linux.
for so in darwin linux; do
  GOOS=$so GOMAXPROCS=3 go list -e -json=ImportPath,Dir,Imports,TestImports,XTestImports,EmbedFiles,TestEmbedFiles,XTestEmbedFiles ./... \
    >"$tmp/paquetes-$so" || todo "go list falló"
done

python3 -I - "$tmp" <<'PY' || todo "no pude clasificar los cambios"
import json, os, re, sys

tmp = sys.argv[1]
root = os.path.realpath(".")


def note(msg):
    print("afectadas: " + msg, file=sys.stderr)


def answer(words):
    print(words)
    sys.exit(0)


def everything(why):
    note("batería completa: " + why)
    answer("ALL")


# directorio relativo -> importaciones y archivos embebidos
pkgs = {}
for so in ("darwin", "linux"):
    text = open(f"{tmp}/paquetes-{so}").read()
    dec, i = json.JSONDecoder(), 0
    while text[i:].strip():
        while text[i].isspace():
            i += 1
        p, i = dec.raw_decode(text, i)
        d = os.path.relpath(os.path.realpath(p["Dir"]), root)
        e = pkgs.setdefault(d, {"path": p["ImportPath"], "imports": set(), "embeds": set()})
        for k in ("Imports", "TestImports", "XTestImports"):
            e["imports"].update(p.get(k) or [])
        for k in ("EmbedFiles", "TestEmbedFiles", "XTestEmbedFiles"):
            e["embeds"].update(os.path.normpath(os.path.join(d, f)) for f in p.get(k) or [])
if not pkgs:
    everything("go list no devolvió paquetes")


def owner(path):
    d = os.path.dirname(path)
    while d:
        if d in pkgs:
            return d
        d = os.path.dirname(d)
    return None


def naming(path):
    """Paquetes cuyas pruebas nombran este archivo."""
    name = os.path.basename(path)
    found = set()
    for d in pkgs:
        for f in os.listdir(d):
            if f.endswith("_test.go") and name in open(os.path.join(d, f), errors="replace").read():
                found.add(d)
    return found


touched = set()  # sus pruebas corren
changed = set()  # además, corren las de quien los importa
web = sdk = False


def touch(d, dependents=True):
    if d not in pkgs:
        everything(f"no encuentro el paquete {d}")
    touched.add(d)
    if dependents:
        changed.add(d)


lines = [l for l in open(f"{tmp}/cambios").read().splitlines() if l]
if not lines:
    everything("no llegó ninguna ruta cambiada")

for line in lines:
    op, sep, path = line.partition("\t")
    if not sep:
        everything(f"línea que no entiendo: {line!r}")
    embedders = [d for d, p in pkgs.items() if path in p["embeds"]]

    if path in ("go.mod", "go.sum", "jig.toml", "scripts/generar.sh", "sqlc.yaml") or path.startswith("scripts/jig/"):
        everything(path)
    if path.startswith("sdk/go/"):
        sdk = True
        touch("cmd/sdkgen", False)  # compara el SDK con lo que genera
        continue
    if path.startswith(("sdk/typescript/", "sdk/python/")):
        touch("cmd/sdkgen", False)  # compara lo generado; las pruebas de esos SDK no las corre la batería
        continue
    if path.startswith("internal/db/testdata/publicada/"):
        touch("internal/db", False)  # la subida desde la publicada; cambia al publicar cada versión
        continue
    if path.startswith(("motor/", "scripts/dev/")):
        continue  # módulos y guiones que la batería no prueba
    if path.startswith("web/") or path in ("package.json", "package-lock.json"):
        web = True
        touch("internal/web")
        touch("internal/web/static", False)
        if path.startswith("web/src/"):
            touch("internal/highlight", False)  # sus pruebas leen las hojas de estilo
        if path in ("package.json", "package-lock.json", "web/build.mjs"):
            touch("internal/md")  # temml
        continue
    if path.startswith("migrations/"):
        for d in ["internal/migcheck", "internal/db", *naming(path)]:
            if d != "internal/web":
                touch(d, False)
        if path.endswith(".go"):
            touch("migrations", False)
        continue

    if path == "internal/terminal/red.go":
        touch("cmd/sdkgen", False)  # compara su lista de creaciones con la de los SDK
    web = web or path.startswith("internal/web/")
    if path.startswith("internal/web/vistas/"):
        touch("internal/web")  # las pruebas de las vistas viven en internal/web
    # La paridad de ajustes (internal/config/paridad_test.go) lee las formas de instalar, la guía y todo internal/ y cmd/.
    if path in ("docker-compose.yml", ".env.example", "docs/DESPLIEGUE.md") or path.startswith(
        ("deploy/coolify/", "deploy/helm/")
    ) or path.startswith(("internal/", "cmd/")) and path.endswith(".go") and not path.endswith("_test.go"):
        touch("internal/config", False)
    if embedders:
        for d in embedders:
            touch(d)
        continue
    if path == "docs/diseno/RLS-INVENTARIO.md":
        touch("internal/rls", False)  # TestInventarioDocumentado lo lee
        continue
    in_web = path.startswith("internal/web/")
    if not in_web and (path.endswith(".md") or path.startswith("docs/") and not path.endswith(".go") or path == "LICENSE"):
        continue
    d = owner(path)
    if d is None:
        if path.startswith(("deploy/", ".github/", ".claude/")) or path in (
            "Dockerfile", "docker-compose.yml", "Makefile", "README", ".env.example", ".gitignore", ".dockerignore", ".ignore",
        ):
            continue  # nada de la batería los lee
        everything(f"no sé clasificar {path}")
    if path.endswith(".go") and os.path.dirname(path) != d:
        everything(f"{path}: paquete borrado o desconocido")
    touch(d, not path.endswith("_test.go"))
    if path.startswith("internal/store/queries/"):
        touch("internal/rls", False)  # sus pruebas leen las consultas
    if path.startswith(("internal/", "cmd/")) and path.endswith(".go") and not path.endswith("_test.go"):
        touch("internal/pintor", False)  # su prueba revisa las importaciones de todo internal/ y cmd/

targets = {pkgs[d]["path"] for d in changed}
dependents = {d for d, p in pkgs.items() if p["imports"] & targets} - touched

if not web and "internal/web" in touched | dependents:
    touched.discard("internal/web")
    dependents.discard("internal/web")
    note("internal/web se salta: depende del cambio, pero no se tocó la web")
elif not web and (touched or dependents or sdk):
    note("internal/web se salta: no se tocó la web")

words = sorted("./" + d for d in touched) + (["./sdk/go"] if sdk else [])
if dependents:
    words += ["@dependents", *sorted("./" + d for d in dependents)]
if not words:
    note("nada que probar")
    answer("NONE")
answer("\n".join(words))
PY
