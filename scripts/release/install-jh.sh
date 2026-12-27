#!/bin/sh
# Instalador de jh, el programa de terminal de jighub: un solo ejecutable en ~/.local/bin. Sin sudo y sin tocar tu shell.
#
#   curl -fsSL https://<servidor>/<ruta>/install-jh.sh | sh
#   curl -fsSL https://<servidor>/<ruta>/install-jh.sh | sh -s -- --update
#
# JH_VERSION        versión a instalar (por omisión, la escrita abajo)
# JH_DOWNLOAD_BASE  dirección de los paquetes (por omisión, la escrita abajo)
# JH_BIN_DIR        carpeta donde queda jh (por omisión, ~/.local/bin)
# JH_UPDATE=1       igual que --update: reemplaza un jh que ya esté y sea distinto
set -eu

# Las rellenan, en la copia publicada, el corte (la versión) y quien publica (la dirección: https://<servidor>/descargas/jh).
JH_DEFAULT_VERSION=''
JH_DEFAULT_BASE=''

say() { printf '%s\n' "$*"; }
die() {
    printf 'jh: %s\n' "$*" >&2
    exit 1
}

cleanup() {
    [ -z "${tmp:-}" ] || rm -rf "${tmp:?}"
    [ -z "${staged:-}" ] || rm -f "${staged:?}"
}

fetch() { # url archivo
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL "$1" -o "$2" || die "no se pudo descargar $1"
    elif command -v wget >/dev/null 2>&1; then
        wget -q -O "$2" "$1" || die "no se pudo descargar $1"
    else
        die "hace falta curl o wget"
    fi
}

sha256_of() { # archivo
    if command -v shasum >/dev/null 2>&1; then
        shasum -a 256 "$1" | awk '{print $1}'
    elif command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$1" | awk '{print $1}'
    else
        die "hace falta shasum o sha256sum para comprobar la descarga"
    fi
}

# Todo dentro de main: una descarga cortada del guion no ejecuta nada.
main() {
    update=${JH_UPDATE:-0}
    for arg in "$@"; do
        case $arg in
            --update) update=1 ;;
            *) die "opción desconocida: $arg (solo --update)" ;;
        esac
    done

    system=$(uname -s)
    case $system in
        Darwin) os=macos ;;
        Linux) os=linux ;;
        MINGW* | MSYS* | CYGWIN*) die "Windows no está soportado de forma nativa. Instala WSL2 (wsl --install) y ejecuta este instalador dentro de WSL2." ;;
        *) die "sistema no soportado: $system (macOS o Linux)" ;;
    esac
    machine=$(uname -m)
    case $machine in
        arm64 | aarch64) arch=arm64 ;;
        x86_64 | amd64) arch=x86_64 ;;
        *) die "arquitectura no soportada: $machine (arm64 o x86_64)" ;;
    esac

    bin=${JH_BIN_DIR:-}
    if [ -z "$bin" ]; then
        [ -n "${HOME:-}" ] || die "HOME no está definido"
        bin=$HOME/.local/bin
    fi
    version=${JH_VERSION:-$JH_DEFAULT_VERSION}
    [ -n "$version" ] || die "esta copia no trae versión: define JH_VERSION"
    printf '%s\n' "$version" | grep -Eqx '[0-9]+(-r[0-9]+)?' || die "JH_VERSION no vale: $version"
    base=${JH_DOWNLOAD_BASE:-$JH_DEFAULT_BASE}
    [ -n "$base" ] || die "esta copia no trae servidor de descarga: define JH_DOWNLOAD_BASE=<URL>"
    base=${base%/}
    [ ! -d "$bin/jh" ] || die "$bin/jh es una carpeta"

    tmp=
    staged=
    trap cleanup EXIT
    trap 'exit 129' HUP
    trap 'exit 130' INT
    trap 'exit 143' TERM
    tmp=$(mktemp -d "${TMPDIR:-/tmp}/jh-install.XXXXXX") || die "no se pudo crear una carpeta temporal"

    name=jh-$os-$arch.tar.gz
    say "Descargando $name (versión $version)..."
    fetch "$base/$version/$name" "$tmp/$name"
    fetch "$base/$version/$name.sha256" "$tmp/$name.sha256"
    want=$(awk 'NR == 1 { print $1 }' "$tmp/$name.sha256")
    got=$(sha256_of "$tmp/$name")
    [ -n "$want" ] && [ "$want" = "$got" ] || die "el sha256 de $name no coincide; no se instaló nada"

    mkdir "$tmp/x"
    tar -xzf "$tmp/$name" -C "$tmp/x" jh || die "el paquete $name no trae jh"
    [ -f "$tmp/x/jh" ] && [ ! -L "$tmp/x/jh" ] || die "jh del paquete no es un archivo normal"

    case $base in
        */descargas/jh) server=${base%/descargas/jh} ;;
        *) server='<dirección de tu jighub>' ;;
    esac
    if [ -e "$bin/jh" ] || [ -L "$bin/jh" ]; then
        if [ "$update" != 1 ] && ! cmp -s "$tmp/x/jh" "$bin/jh"; then
            printf 'jh: ya hay otro %s/jh; no se toca. Para reemplazarlo:\n  curl -fsSL %s/jh/install.sh | sh -s -- --update\n' "$bin" "$server" >&2
            exit 3
        fi
    fi

    mkdir -p "$bin"
    # Se copia al lado del destino para que el mv sea atómico.
    staged=$bin/.jh.new.$$
    cp "$tmp/x/jh" "$staged"
    chmod 755 "$staged"
    mv -f "$staged" "$bin/jh"

    say "Instalado jh (versión $version) en $bin/jh."
    run=jh
    case ":${PATH:-}:" in
        *":$bin:"*) ;;
        *)
            # Con la orden escrita: quien acaba de instalar no tiene por qué saber dónde va el PATH de su shell.
            shown=$bin
            case $bin in "${HOME:-/nada}"/*) shown="\$HOME/${bin#"$HOME"/}" ;; esac
            case ${SHELL:-} in
                */zsh) rc='~/.zshrc' ;;
                */bash)
                    rc='~/.bashrc'
                    # En macOS la terminal abre bash como sesión de entrada, que no lee ~/.bashrc. Crear ~/.bash_profile
                    # donde ya hay ~/.profile dejaría de leer este.
                    if [ "$os" = macos ]; then
                        rc='~/.bash_profile'
                        [ -f "${HOME:-}/.bash_profile" ] || [ ! -f "${HOME:-}/.profile" ] || rc='~/.profile'
                    fi
                    ;;
                *) rc='~/.profile' ;;
            esac
            case ${SHELL:-} in
                */fish) add="fish_add_path \"$shown\"" ;;
                *) add="echo 'export PATH=\"$shown:\$PATH\"' >> $rc && export PATH=\"$shown:\$PATH\"" ;;
            esac
            say "$bin no está en el PATH. Para escribir solo «jh», ejecuta:"
            say "  $add"
            run=$bin/jh
            ;;
    esac
    say "Ahora entra: $run entrar $server"
}

main "$@"
