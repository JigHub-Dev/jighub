# Imagen de jighub: un binario de Go con la web y las migraciones dentro. El árbol solo trae fuentes: aquí se genera todo con
# scripts/generar.sh (el front en la etapa de node; templ y sqlc en la de Go).
#
# Multi-arquitectura: las etapas de compilación corren en la arquitectura de quien construye y cruzan a la de destino (sin
# emulación); la final instala paquetes con apt-get, así que para la otra arquitectura sí hace falta QEMU (binfmt) en quien
# construye.
#   docker buildx build --platform linux/amd64,linux/arm64 --build-arg VERSION=1.0.0 -t jighub/jighub:1.0.0 .
FROM --platform=$BUILDPLATFORM node:24-bookworm-slim@sha256:57701ab7c5e907b8a28c043c4ae5dad66156fc2016bc05602f07d688cf2c0202 AS web
WORKDIR /src
COPY go.mod package.json package-lock.json ./
COPY scripts/generar.sh scripts/
RUN bash scripts/generar.sh dependencias
COPY web web
RUN bash scripts/generar.sh web

FROM --platform=$BUILDPLATFORM golang:1.27@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a AS build
ARG TARGETOS=linux
ARG TARGETARCH
# Vacío = 3 para las herramientas y todos los núcleos para jighub; con poca memoria, --build-arg GO_BUILD_JOBS=N.
ARG GO_BUILD_JOBS
WORKDIR /src
COPY go.mod go.sum ./
COPY scripts/generar.sh scripts/
RUN go mod download && bash scripts/generar.sh herramientas
COPY . .
COPY --from=web /src/internal/web/static/dist internal/web/static/dist
COPY --from=web /src/internal/md/temml internal/md/temml
RUN bash scripts/generar.sh go
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH bash scripts/web-sola.sh "${GO_BUILD_JOBS:-3}" -trimpath
# Lo que dirá «jighub version»: VERSION si alguien la puso; si no, la etiqueta de git del árbol (la pasan los guiones de deploy/)
# o su archivo VERSION (un árbol de «jig export», docs/ACTUALIZAR.md). Sin nada de eso, «dev».
ARG VERSION_ARBOL=
RUN v="$VERSION"; if [ "$v" = dev ]; then v="$VERSION_ARBOL"; [ -n "$v" ] || [ ! -f VERSION ] || v="$(head -n1 VERSION | tr -cd '0-9A-Za-z@._-')"; fi; \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build ${GO_BUILD_JOBS:+-p "$GO_BUILD_JOBS"} -trimpath -ldflags "-s -w -X main.version=${v:-dev}" -o /out/jighub ./cmd/jighub
# Los paquetes de jh que la instalación reparte (JIGHUB_JH=true). Sin número de versión (dev) no van.
RUN mkdir -p /out/jh && v="${VERSION#v}" && if printf '%s\n' "$v" | grep -Eqx '[0-9]+(-r[0-9]+)?'; then bash scripts/release/jh.sh "$v" /out/jh; fi


# Debian slim y no distroless: el envío a un repositorio externo necesita `git`, `ssh` y los certificados en el PATH. El usuario es el
# mismo uid (10001) que el de la imagen de jigd.
FROM debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates git openssh-client \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --uid 10001 --create-home --home-dir /home/jighub --shell /usr/sbin/nologin jighub \
 && mkdir -p /data /importaciones && chown 10001:10001 /data /importaciones
LABEL org.opencontainers.image.title="jighub" \
      org.opencontainers.image.description="Plataforma web para proyectos de jig" \
      org.opencontainers.image.source="https://github.com/jighub-dev/jighub"
COPY --from=build /out/jighub /usr/local/bin/jighub
COPY --from=build /out/jh /usr/local/share/jh
# /data: caché de árboles y secret.key; /importaciones: el repositorio temporal de cada envío a git.
# HOME en /tmp (tmpfs con el sistema de archivos en solo lectura): git escribe ahí su configuración.
ENV JIGHUB_ADDR=0.0.0.0:8080 JIGHUB_DATA_DIR=/data JIGHUB_IMPORT_DIR=/importaciones JIGHUB_LOG_FORMAT=json HOME=/tmp
VOLUME ["/data"]
EXPOSE 8080
USER 10001:10001
HEALTHCHECK --interval=15s --timeout=5s --start-period=40s --retries=4 CMD ["/usr/local/bin/jighub", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/jighub"]
