# Imagen de `jigd` y `jig` (Linux). jig todavía no publica imágenes: aquí se compilan desde su código, que sale de jig mismo:
#
#   jig export --project jig ./jig-src        # carpeta nueva, vacía
#   docker build -f deploy/jigd/Dockerfile -t localhost/jighub/jigd:dev ./jig-src  --build-context deploy=deploy/jigd
#
# (o `deploy/construir-jigd.sh`, que hace los dos pasos). Cuando jig publique su imagen, basta apuntar JIGD_IMAGE a ella.
FROM rust:1-bookworm@sha256:ee8a3230f0354f37138a93947f3e75893448215e160623e125340aa2da114b1d AS build
RUN apt-get update && apt-get install -y --no-install-recommends cmake clang pkg-config && rm -rf /var/lib/apt/lists/*
WORKDIR /src
COPY . .
# Vacío = todos los núcleos; con poca memoria, --build-arg CARGO_BUILD_JOBS=N.
ARG CARGO_BUILD_JOBS
# El @N de jig (C si es de un tronco de versión): jigd lo dice en «ping». Sin pasarlo, no dice ninguno.
ARG JIG_BUILD_TX
# rust-toolchain.toml del código de jig fija la versión; rustup la instala sola.
RUN cargo build --locked --release --workspace --bin jig --bin jigd \
 && mkdir -p /out && cp target/release/jig target/release/jigd /out/

FROM debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl git tini \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --uid 10001 --create-home --shell /usr/sbin/nologin jig \
 && mkdir -p /data /importaciones && chown jig:jig /data /importaciones
COPY --from=build /out/jig /out/jigd /usr/local/bin/
COPY --from=deploy entrypoint.sh /usr/local/bin/jigd-entrypoint
RUN chmod 0755 /usr/local/bin/jigd-entrypoint
USER jig
ENV JIG_HOME=/data/home
VOLUME ["/data"]
EXPOSE 7080
HEALTHCHECK --interval=15s --timeout=5s --start-period=60s --retries=4 CMD ["jigd-entrypoint", "healthcheck"]
ENTRYPOINT ["tini", "--", "jigd-entrypoint"]
