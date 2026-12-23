# Imagen de respaldos y restauración: pg_dump/pg_restore 17 (de la imagen oficial de PostgreSQL), la CLI `jig` (de la imagen de jigd,
# misma base Debian) y `rclone` para copiar los archivos S3 (cualquier S3: RustFS local, R2, B2…). Se construye con el compose, tras la imagen de jigd.
ARG JIGD_IMAGE=localhost/jighub/jigd:dev
FROM ${JIGD_IMAGE} AS jig

FROM postgres:17@sha256:1b1eb5b6a5814539681da4115da7c68dba070af277f94e0a771b05d3b2ff4b3a
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl python3 rclone tini \
 && rm -rf /var/lib/apt/lists/* \
 && mkdir -p /backups
COPY --from=jig /usr/local/bin/jig /usr/local/bin/jig
COPY --chmod=0755 backup.sh restore.sh verificar.sh /usr/local/bin/
VOLUME ["/backups"]
ENTRYPOINT ["tini", "--", "/usr/local/bin/backup.sh"]
CMD ["loop"]
