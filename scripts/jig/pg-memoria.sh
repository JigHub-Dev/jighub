#!/usr/bin/env bash
# Se carga con source antes de pg.sh: . scripts/jig/pg-memoria.sh <nombre> <puerto>. En Linux pone el PostgreSQL de pruebas en
# memoria, si cabe: crear una base por prueba tiene el disco ocupado todo el rato y a algunas se les acaba el plazo. Para que
# quepa, cada copia se borra al terminar su prueba (dbtest) y el WAL es corto. Si no cabe, o en un Mac, no cambia nada.
if (($(df -m --output=avail /dev/shm 2>/dev/null | tail -1) + 0 >= 6144)); then
  export JIGHUB_PG_CARPETA=/dev/shm/jighub-$1 JIGHUB_PG_PUERTO=$2 JIGHUB_PG_WAL=1GB JIGHUB_PRUEBAS_BORRAR=1
fi
