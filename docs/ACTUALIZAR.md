# Notas de actualización

Lo que hay que hacer a mano al actualizar una instalación de jighub. Lo demás (migraciones de la base) se aplica solo al arrancar.
Lo más nuevo va arriba.

## La búsqueda en el código pasa al motor (con corte)

La búsqueda de texto ya solo la contesta `jighubd`, hablándole por red (`JIGHUB_JIGD_URL`). Con el `jigd` de jig, o por el
socket (`JIGHUB_JIGD_SOCKET`), no se puede buscar en el código: antes de actualizar, mira cuál usas. Compose, Coolify y Helm ya
van por red. Los pasos para pasar del socket a la red están en `docs/DESPLIEGUE.md`, «Búsqueda de código».

- Quita `JIGHUB_CODE_SEARCH`, `JIGHUB_MAX_INDEXING`, `JIGHUB_SEARCH_INDEX_MB`, `JIGHUB_SEARCH_INDEX_TOTAL_MB` y
  `JIGHUBD_CODE_SEARCH` si los tienes puestos.
- **Con corte.** Se quitan los datos del buscador anterior: sus trabajos pendientes se cancelan y sus tablas (`code_file` y
  `code_index_state`) se borran. Solo guardaban copias de lo que hay en jig. Volver atrás las crea vacías.

## La base y la clave se comprueban al arrancar

No hay que hacer nada: con su base y su clave, jighub arranca como siempre.

- Antes de escribir nada mira que la base y la clave de cifrado sean las de la instalación; si no, se detiene sin cambiar nada y
  dice qué hacer (`docs/DESPLIEGUE.md`, «jighub no sigue al arrancar»).
- Restaurar un respaldo de antes de cambiar la clave de cifrado pide la de entonces en `JIGHUB_SECRET_KEY_ANTERIOR`.
- En una instalación nueva, la primera cuenta se crea con el código que sale en el registro del servidor
  (`jighub admin codigo-registro`). Si tenías un guion que daba de alta al primer dueño por la web, ahora lo necesita.

## Direcciones de los webhooks, cifradas (con corte)

Las direcciones de los webhooks pasan a guardarse cifradas con la clave maestra y la columna en claro queda vacía. Al arrancar,
jighub cifra las que había, comprueba que cada una se descifra igual y solo entonces las borra, todo en una transacción.
No hay nada que correr a mano.

- **Necesita la clave de siempre** (`JIGHUB_SECRET_KEY`, o `secret.key` en la carpeta de datos). Si falta o es otra, jighub no
  arranca y no cambia nada: pon la buena y arranca otra vez. `jighub admin migrar` la necesita igual.
- **Guarda la clave con el respaldo.** Sin ella esos webhooks no se recuperan. La `JIGHUB_SECRET_KEY` del entorno (`.env`,
  `jighub.env`) no va en los respaldos; `secret.key`, sí.
- **Con corte.** `jighub admin migraciones-pendientes` sale con 3. Con Compose o Helm basta la actualización normal, que para
  la versión anterior antes de arrancar esta.
- **Sin marcha atrás** salvo restaurando el respaldo de antes, que tiene las direcciones en claro: trátalo como un secreto. Si
  un respaldo anterior pudo verse, cambia la dirección en el destino (Slack, Discord, Teams) y escríbela de nuevo en jighub.

## Tráfico de los proyectos: las visitas se cuentan de fábrica

Quien administra un proyecto ve en **Tráfico** las visitas de los últimos 14 días: por día, páginas más vistas y dominios desde
los que llegan. A la base solo llegan cifras. No se guardan IP, agente de usuario, cookies ni la cuenta; para contar visitantes
únicos se usa una huella con una sal del día que vive solo en la memoria del proceso.

- No hay que hacer nada: la migración crea las tablas. Para no contar, pon `JIGHUB_TRAFFIC=off`.
- Con varios procesos de jighub las cifras se suman, y la misma persona puede contar como visitante en cada uno.
- Si publicas tu propio texto de privacidad, añade que se cuentan visitas.

## La IP del visitante solo se cree de un proxy declarado

Antes, cualquier conexión desde una red privada podía decir su dirección con `X-Forwarded-For`, y quien entraba desde la red
interna se veía con la del proxy. Ahora solo se creen las cabeceras de lo que diga `JIGHUB_TRUSTED_PROXIES`; lo que falte por
declarar hace que todos compartan los frenos por dirección (jighub lo avisa en el registro, con la dirección).

- **Docker Compose**: la red pasa a tener direcciones fijas (`10.213.87.0/24`) y su puerta de enlace queda declarada. Después de
  `deploy/actualizar.sh`, corre una vez `docker compose down && docker compose up -d` (sin `-v`, que borraría los datos) para que
  la red se rehaga. Si usas el perfil de observabilidad, las dos órdenes llevan `--profile observabilidad`: sin él, Prometheus
  y Grafana siguen encendidos en la red vieja y esta no se puede quitar. Si Docker dice que la red se solapa con otra
  (`Pool overlaps`), pon otra en `.env` con `JIGHUB_SUBNET` y su puerta de enlace en `JIGHUB_GATEWAY`. Con el proxy en otra
  máquina, pon su dirección en `JIGHUB_TRUSTED_PROXIES`.
- **Coolify y Helm**: vienen declaradas las redes privadas. Si tu Coolify usa Caddy en vez de Traefik, pon
  `JIGHUB_CLIENT_IP_HEADER=X-Forwarded-For`; detrás de Cloudflare, `CF-Connecting-IP`. En Helm, `X-Real-IP` solo viene
  puesta con `ingress.className` `nginx` o `traefik`. Con otro proxy, comprueba qué cabecera trae la dirección del visitante.

## Solo se atiende el nombre de la dirección pública

jighub contesta `421` a cualquier nombre que no sea el de `JIGHUB_BASE_URL` (o el de los sitios encendidos); las sondas y lo
pedido a `localhost` pasan (`docs/DESPLIEGUE.md`, paso 5).

- **Compose, Coolify o Helm:** compruébalo en tu proxy antes de actualizar, y después con `jighub admin comprobar`.

## Con Docker Compose (instalación en una empresa)

Hay un corte corto: los contenedores se recrean. (Lo de «sin cortes», más abajo, es para quien sustituye el proceso él
mismo, sin contenedores.) Con `lb_try_duration` en tu proxy (`docs/DESPLIEGUE.md`, paso 5) las peticiones esperan en vez de
fallar. **Sin ensayar** la marcha atrás.

**Las imágenes locales se llaman ahora `localhost/jighub/…`** (antes `jighub/…`, que Docker busca en Docker Hub, donde ese nombre
no es nuestro). Si tu `.env` trae `JIGHUB_IMAGE`, `JIGD_IMAGE` o `BACKUP_IMAGE` con `jighub/…`, antepón `localhost/` en el `.env`
nuevo; si no hay un jig nuevo que construir, además `docker tag jighub/jigd:dev localhost/jighub/jigd:dev`.

1. Pon la versión nueva en **otra carpeta** y copia a ella `.env` y `docker-compose.override.yml`. Las versiones publicadas se
   traen con `git clone https://github.com/jighub-dev/jighub.git <carpeta>`. Si quieres lo último del tronco, que puede ir por
   delante de GitHub y no necesita cuenta:

   ```bash
   jig clone https://jighub.dev/jighub-dev/jighub
   jig --server https://jighub.dev --project jighub-dev.jighub-2 export <carpeta> | tee export.log
   sed -n 's/^Exportado \(@[0-9]*\) .*/\1/p' export.log > <carpeta>/VERSION   # el @N que dirá «jighub version»
   ```

   `jighub version` dice de qué se construyó: ese `@N`, o la etiqueta de git si la carpeta es un `git clone`. Si pusiste
   `JIGHUB_VERSION` en `.env` (distinto de `dev`), manda ella.

   Las notas de este archivo que te tocan son las que no estaban en la carpeta anterior:
   `diff <carpeta-anterior>/docs/ACTUALIZAR.md <carpeta>/docs/ACTUALIZAR.md`. Con el mismo
   `COMPOSE_PROJECT_NAME` usa los mismos volúmenes. Conserva la carpeta anterior. El `.env` manda sobre las imágenes de terceros que
   fija `docker-compose.yml` (el de ejemplo trae `S3_IMAGE`): compárala con la de `deploy/.env.example` nuevo.
2. Si hay un jig nuevo: `JIG_SRC=/ruta/al/codigo-nuevo deploy/construir-jigd.sh`.
3. `deploy/actualizar.sh`. Anota la línea `backup: listo: /backups/jighub-…` (el respaldo de antes de actualizar) y las órdenes
   «para volver» que imprime: guarda las imágenes en marcha como `localhost/jighub/…:antes-<UTC>`. Si el respaldo falla, no
   actualiza nada. Si al terminar avisa de que no pudo comprobar `JIGHUB_BASE_URL`, la actualización está hecha: míralo desde otra
   máquina.

**Volver atrás** (pierde lo escrito desde el paso 3). Primero las imágenes y después los datos, desde la carpeta anterior; restaurar
sin volver a las imágenes no sirve, porque la versión nueva migraría otra vez. Con jig @275 o posterior el respaldo es además
lo que devuelve a `jigd` la organización de cada proyecto (el nuevo la guarda como grupo y el anterior la borraría):

```bash
# las órdenes «para volver» que imprimió actualizar.sh, una por servicio; por ejemplo:
docker tag localhost/jighub/jighub:antes-<UTC> localhost/jighub/jighub:dev
deploy/restaurar.sh jighub-<UTC del paso 3>
```

**Desde jig 306 no vale cambiar solo las imágenes.** La 306 guarda en el formato 4 en cuanto escribe, y el `jigd` anterior
ya no abre esos proyectos: para volver a una imagen de `jigd` anterior hay que restaurar también el respaldo (los dos pasos
de arriba).

Si corriste `actualizar.sh` más de una vez, usa las órdenes de la primera. Las imágenes `antes-…` se quedan en el servidor: cuando
ya no las quieras, `docker rmi`.

**Con imágenes ya hechas:** cambia `JIGHUB_IMAGE`, `JIGD_IMAGE` y `BACKUP_IMAGE` en `.env` y corre `deploy/actualizar.sh`. Si llegan
como archivo: `docker load -i …`, `deploy/respaldar.sh`, cambia las tres variables y `docker compose up -d --no-build`. Para volver:
las tres variables anteriores y `deploy/restaurar.sh <respaldo>`. Antes de parar nada, `restaurar.sh` dice qué se pierde y pide
escribir `perder desde AAAA-MM-DD HH:MM` (la hora del respaldo).

## Grafana 13 (perfil `observabilidad`)

Grafana pasa de 11.4.0 a 13.4.0 y migra su base al arrancar; no hay marcha atrás sin copia. Si usas el perfil y guardas algo
propio en Grafana (usuarios, paneles hechos a mano), copia antes el volumen `grafana-data`. El panel y la fuente de jighub salen
de archivos y no dependen de él. La subida sobre un volumen de 11.4 se probó en una VM: siguieron el usuario, un
tablero hecho a mano y la alerta y el punto de contacto de Grafana. `rclone`, Prometheus y Alertmanager no piden nada.

## Mientras migra

jighub migra la base **antes** de abrir su puerto: hasta que termina no contesta `/salud` ni `/listo`, y el proxy da 502 o 503.
Tarda según lo pendiente y el tamaño de la base; cada migración que encuentra una tabla ocupada puede esperar casi un minuto y
medio. Solo entonces el registro dice `migraciones: una tabla está ocupada; se reintenta`; si no, puede no decir nada. La causa
más común es una transacción larga, como la de un respaldo en curso: no actualices a la hora del respaldo.

- **Helm.** `kubectl get pods` enseña `jighub-0` en `1/2 Running` (jigd en marcha, jighub sin estar listo), y mientras tanto
  tampoco se llega a jigd por el Service. Míralo con `kubectl logs jighub-0 -c jighub -f` y espera: el chart da **una hora**
  antes de reiniciarlo. Si usas `helm upgrade --wait`, añade `--timeout 65m` (el de Helm son 5 minutos); con
  `--rollback-on-failure` o `--atomic`, un plazo corto volvería a la versión anterior a media migración.
- **Si pasa de la hora**, Kubernetes lo reinicia: las migraciones terminadas quedan y sigue por la que iba. Solo si una sola
  tarda más de una hora no avanza: sube `failureThreshold` de la `startupProbe` (cada unidad son 10 s) con
  `kubectl edit statefulset jighub` y borra el pod (`kubectl delete pod jighub-0`). También hay que borrarlo si ya se reiniciaba
  en bucle con un chart anterior: Kubernetes no sustituye solo un pod que no llegó a estar listo.
- **Si el pod se reinicia antes**, mira el error con `kubectl logs jighub-0 -c jighub --previous`. Cuando es una tabla que no se
  libera, dice cómo encontrar la transacción que la retiene.
- **Compose y Coolify.** Docker no reinicia un contenedor por estar `unhealthy`: sigue migrando. `deploy/actualizar.sh` espera
  `/listo` 5 minutos y, si no llega, dice que la actualización no terminó y cómo volver. Antes de volver, mira
  `docker compose ps` y `docker compose logs jighub`: si `jighub` sigue en marcha, sin reinicios ni error, espera a que `/listo`
  responda.

## Actualizar sin cortes

La versión nueva arranca en otro puerto junto a la vieja, contra la misma base; cuando `/listo` responde 200, el proxy cambia y la
vieja se apaga. Para que eso sea correcto hay que cumplir lo de abajo.

### Migraciones compatibles

Antes de actualizar, con el binario **nuevo** y las mismas variables del servicio:

```bash
jighub admin migraciones-pendientes
```

No escribe nada en la base. Sale con **0** si no hay pendientes o todas sirven para la versión en marcha (también en una instalación
vacía), con **3** si alguna obliga a parar la versión en marcha (lista cada motivo con su archivo y línea) y con **1** si no pudo
mirarlo. Como red, un jighub que arranca con una migración incompatible pendiente se niega a aplicarla mientras otro siga atendiendo.

Al arrancar migra un solo proceso (candado en PostgreSQL); los demás esperan. Para no dejar en cola detrás de ella las
peticiones de la versión anterior, cada migración (también las de la cola) espera como mucho 1,5 s por un bloqueo de tabla y lo
reintenta cada segundo durante casi un minuto y medio. Si aun así no puede, el arranque falla y dice cómo encontrar la
transacción que retiene la tabla; lo ya aplicado queda, y al arrancar otra vez sigue donde estaba.

Una migración **nueva** tiene que servir para la versión anterior; `internal/migcheck` lo comprueba en las pruebas. Lo que no sirve
(borrar o renombrar columnas o tablas, cambiar tipos, `NOT NULL` sin `DEFAULT`, restricciones o índices únicos nuevos en tablas que
ya existían, índices sin `CONCURRENTLY` en tablas grandes, etc.) se hace así:

1. **En dos versiones (expandir y contraer).** La versión N añade lo nuevo sin quitar nada (columna admitiendo nulos o con
   `DEFAULT`, tabla nueva), escribe en los dos sitios y lee del nuevo con el viejo de respaldo. La versión N+1, cuando N ya no corre,
   borra lo viejo o aprieta la restricción; esa migración lleva encima de la sentencia `-- jighub:compatible: <por qué>`.
2. **Un índice en una tabla grande** va solo en su archivo con `-- +goose NO TRANSACTION` y `CREATE INDEX CONCURRENTLY`, precedido
   de `DROP INDEX CONCURRENTLY IF EXISTS` (un intento cortado deja el índice inservible) y de `SET lock_timeout = 0`. Es el único
   caso en que una migración cambia ese plazo: `TestPlazoDeBloqueo` (`internal/migcheck`) rechaza otra sentencia sin plazo o con
   más de 1,5 s.
3. **Si no hay otra, con corte avisado.** La sentencia lleva `-- jighub:corte: <por qué>`. Se avisa, se para la versión en marcha, se
   arranca la nueva y no hay marcha atrás sin restaurar el respaldo.

La marca `-- jighub:compatible:` vale solo para la sentencia que va debajo.

En modo cloud jighub no arranca con una tabla sin clasificar, salvo cuando la base tiene migraciones que su binario no trae (la
migró una versión posterior): entonces admite las tablas nuevas, siempre que las que tienen `org_id` tengan la RLS forzada y su
política. Así la versión anterior puede reiniciarse o volver. Una tabla que ya no existe sigue impidiéndolo: borrarla es incompatible. También
lo impide que una tabla global gane `org_id` o RLS: por eso añadir `org_id` a una tabla que ya existía cuenta como corte.

Las mismas reglas valen para lo que una versión deja escrito y la otra lee: un tipo de trabajo nuevo de la cola, o un campo nuevo en
sus argumentos, puede tocarle a la versión anterior mientras conviven (falla y River lo reintenta). La primera actualización desde una
versión sin esto no tiene la red del candado: esa conviene hacerla mirando antes `migraciones-pendientes` o con corte.

`TestEsquemaAlActualizar` (`internal/db`) comprueba en cada verificación que instalar de cero y actualizar desde la última versión
publicada, con datos de muestra, dejan el mismo esquema (una migración nueva puede tener un número menor que otra ya publicada y
aplicarse entonces en otro orden). También falla si una migración publicada cambió.

### Dos procesos a la vez

Lo que corre en segundo plano (vigilante de jigd, notificaciones, correos, mantenimiento) lo hace **un solo proceso**, el que tiene
el candado de líder en PostgreSQL; el otro solo refresca sus páginas en vivo. La cola (River) reparte los trabajos entre los dos y
no duplica los periódicos. Las claves de firma se comparten por la base: las dos versiones publican el mismo JWKS.

Con dos procesos se duplican las conexiones a PostgreSQL. Cada uno abre como mucho su pool (`JIGHUB_DB_MAX_CONNS`), 4 de la cola, la
conexión con la que la cola espera avisos, una para los cerrojos fijos (líder, «en marcha», migrar, correo, limpieza y avisos
al teléfono; las versiones anteriores a este cambio abrían cinco) y dos tandas de `max(2, pool/4)` cerrojos de trabajo. Aparte
cuentan 3: el respaldo, el vigilante y el ensayo semanal.

Haz la cuenta con el `max_connections` de tu PostgreSQL: con el pool por omisión (24), dos procesos son 38 + 38 + 3 = 79
conexiones. La carpeta `JIGHUB_DATA_DIR` tiene que ser la misma para los dos.

### Pasos que debe seguir quien actualiza

1. `jighub admin migraciones-pendientes` con el binario nuevo (si sale 3, actualizar con corte).
2. Arrancar la versión nueva con otro `JIGHUB_ADDR` y esperar a que `GET /listo` responda 200 con su `version`. `/listo` mira base,
   jigd y cola, y da 503 mientras el proceso se apaga. Úsalo para decidir el cambio, **no** como sonda activa del proxy: un reinicio
   de jigd dejaría sin servidor a todo el sitio.
3. Cambiar el proxy al puerto nuevo. jigd tiene que pedir las claves (`/.well-known/jwks.json`) por la dirección estable, no por el
   puerto de una instancia.
4. Mandar `SIGTERM` a la versión vieja. Deja de tomar trabajos, suelta el liderazgo, cierra los flujos en vivo (las páginas
   reconectan solas en un segundo y vuelven a pedir lo que muestran; quien consume el flujo de eventos de un proyecto recupera lo
   perdido con `Last-Event-ID`) y espera las peticiones y los trabajos en curso
   hasta `JIGHUB_DRAIN_TIMEOUT` (30s). Lo que no termine se corta: los trabajos vuelven a la cola y gastan un intento. Una segunda
   señal la mata. En systemd, `TimeoutStopSec=90`.

### Lo que no sobrevive al cambio

- Los contadores de límites de peticiones (por IP, ceremonias, códigos, token, API por organización) están en memoria y empiezan de
  cero. Las sesiones, las ceremonias de passkeys y las pruebas DPoP están en la base y siguen valiendo.
- Una importación de issues lanzada desde la web corre en memoria: se corta y hay que volver a lanzarla. No conviene actualizar con
  una en curso.
- Las pestañas abiertas siguen pidiendo los archivos estáticos de la versión con la que cargaron: cada versión guarda los suyos en
  `JIGHUB_DATA_DIR/estaticos` (30 días) y la nueva los sirve. Una versión anterior a esto no los guardó.

### jigd

jigd es uno solo. Mientras se reinicia, jighub espera hasta 15 s: repite las lecturas y las escrituras que es seguro repetir; las
demás fallan. Actualizar jig sigue siendo un corte de unos segundos.

### Topes de lo pesado

Por proceso; durante una actualización puede haber el doble. Para un servidor de 4 GB que solo aloja valen los valores por omisión.

| Variable | Por omisión | Qué limita |
|---|---|---|
| `JIGHUB_MAX_IMPORTS` | 3 | Envíos a git y migraciones a la vez (de cada tipo) |
| `JIGHUB_GIT_PUSH_MIRROR` | on; en la nube off | `off` apaga enviar el tronco a un repositorio git externo; los destinos guardados se pueden seguir apagando. Las direcciones internas siguen la regla de `JIGHUB_WEBHOOKS_ALLOW_PRIVATE` |
| `JIGHUB_MIGRATE` | on (también en la nube) | `off` apaga migrar desde GitHub o GitLab (`/migrar`, reanudar y su trabajo). En los dos, un valor que no se entiende impide arrancar, salvo en la nube, donde cuenta como `off` |
| `JIGHUB_IMPORT_MAX_MB` | 1024 | Tamaño de un repositorio clonado (0, sin tope) |
| `JIGHUB_OSV` | on | Descarga cada día la base pública de fallos conocidos de OSV, entera por cada ecosistema que usa algún proyecto (no se envía nada de ningún proyecto); la que nadie usa se quita a los siete días. `off`: no se descarga nada |
| `JIGHUB_OSV_URL` | `https://osv-vulnerabilities.storage.googleapis.com` | De dónde se descarga `<url>/<ecosistema>/all.zip`; puede ser un espejo propio en la red interna |
| `JIGHUB_OSV_MAX_MB` | 1024 | Tope de cada descarga y de lo que ocupan las tablas de todos los ecosistemas; el que no cabe conserva lo anterior |
| `JIGHUB_OSV_DB_MAX_MB` | 2048 | Tope de lo que ocupan en disco las tablas de OSV, medido en la base antes de cada tanda; al pasarlo queda lo anterior. En el disco de PostgreSQL deben quedar 2 GiB libres |
| `JIGHUB_SYMBOLS_MAX_MB` | 256 | Código de cada proyecto que entra al índice de símbolos, por orden de ruta (además, como mucho 50.000 archivos). Lo que queda fuera se cuenta en la página de símbolos, la API y el MCP |
| `JIGHUB_SEARCH_VISITOR_SECONDS` | 2 | Segundos que dura como mucho una búsqueda de código sin sesión (hasta 10). Pasado, se enseña lo encontrado como resultado parcial |
| `JIGHUB_SEARCH_VISITOR_WAIT_SECONDS` | 5 | Segundos que una búsqueda sin sesión hace cola antes de un 503 con `Retry-After` (hasta 60). Conviene al menos el doble del anterior más uno |
| `JIGHUB_SEARCH_VISITOR_QUEUE` | 64 | Búsquedas sin sesión que pueden esperar turno (hasta 1000), una por dirección; con la cola llena, la siguiente recibe el 503 |
| `JIGHUB_PURGA` | `contar` | `borrar` elimina de verdad los comentarios que borró quien los escribió hace más de 30 días (y deja vaciarlos antes desde Ajustes → Espacio y borrado → Avanzado → Texto eliminado; lo ajeno pide dos personas). Con `contar` no se elimina nada: el trabajo de cada hora solo anota cuántos serían, y al arrancar tras restaurar un respaldo lo que diga la lista de lo eliminado tampoco se borra (se avisa y queda en cuarentena; un proyecto con textos eliminados queda cerrado entero). Si el esquema no guarda quién borró cada texto, se queda en `contar` y lo registra. Lo borrado así no vuelve: antes de ponerlo, mira cuántos anota `contar` |
| `JIGHUB_SPOOL_DIR` | `<datos>/recepcion` | Dónde esperan los cuerpos grandes mientras llegan; en disco, no en tmpfs (se vacía al arrancar) |
| `JIGHUB_HEAVY_MEMORY_MB` | 0 | Memoria que se reparten los trabajos pesados (0: el 70 % de `GOMEMLIMIT`, o el 45 % del `MemoryMax`, o 350; y nunca más de lo que dejan las memorias, los cuerpos y los pintores dentro del 75 % del `MemoryMax`: 192 con 768 y con 896 MB). Mínimo 192: con menos, se avisa al arrancar y se usa 192 |
| `JIGHUB_PROPOSAL_MAX_FILES` | 200 | Archivos que admite una propuesta. Las tres variables `JIGHUB_PROPOSAL_*` solo suben el tope (menos que el de fábrica deja el de fábrica) y valen igual en la web, la API, MCP y `jh`. Máximo duro: 1000 |
| `JIGHUB_PROPOSAL_MAX_FILE_KB` | 1024 | Tamaño de cada archivo de una propuesta, en KiB. Máximo duro: 8192, y no más que el total |
| `JIGHUB_PROPOSAL_MAX_MB` | 8 | Contenido total de una propuesta, en MiB. Máximo duro: 32, y nunca más de lo que se puede armar con la memoria de lo pesado (una propuesta aparta 32 MiB más diez veces su tamaño: con 192 MB de `JIGHUB_HEAVY_MEMORY_MB` caben 11 MiB). Si queda por debajo de lo pedido, se avisa al arrancar. Con él crecen el cuerpo que admite la API y lo que guarda una versión (el doble). Los formularios de la web siguen en 4 MiB y `/mcp` en 13 MiB: algo más grande va por la API, por `jh` o desde un derivado |
| `JIGHUB_MAX_RELEASE_BUILDS` | 1 | Versiones empaquetándose a la vez |
| `JIGHUB_MAX_DOWNLOADS` | 4 | Descargas de código a la vez en toda la instalación (además, 3 por proyecto y la cuarta parte por persona, contando sus agentes) |
| `JIGHUB_DOWNLOAD_MAX_MB` | 512 | Tamaño de una descarga de código |
| `JIGHUB_CODE_JOBS` | 2 por núcleo, 6 como poco | Consultas pesadas de código a la vez (búsquedas, símbolos, diffs, comparaciones, peso, dependencias…) en toda la instalación |
| `JIGHUB_CODE_JOBS_PER_ACCOUNT` | la mitad de la anterior, 3 como poco | De ellas, por cuenta, contando sus agentes y tokens. Con muchos agentes en una misma organización conviene subir las dos |
| `JIGHUB_CODE_JOB_SECONDS` | 45 | Plazo de cada consulta pesada de código (en la API nunca pasa de 60) |

Conviene además poner `GOMEMLIMIT` y un `MemoryMax` de systemd a cada unidad, contando con las dos a la vez.

## Direcciones del inicio de sesión único

Las rutas `/sso/{nombre-de-la-organización}/…` pasan a ser `/sso/{ref}/…`, donde `{ref}` es un identificador aleatorio de la
organización. Las anteriores no responden. Quien ya tuviera una conexión configurada tiene que registrar las nuevas en su proveedor de
identidad; hasta entonces nadie de esa organización puede entrar por SSO.

Las nuevas están, con un botón para copiarlas, en **Organización → Entrar y seguridad → Seguridad → Inicio de sesión único**:

| Conexión | Qué registrar en el proveedor |
|---|---|
| OIDC | Dirección de retorno: `{JIGHUB_BASE_URL}/sso/{ref}/callback` |
| SAML | entityID y metadatos del SP: `{JIGHUB_BASE_URL}/sso/{ref}/saml/metadata`. ACS: `{JIGHUB_BASE_URL}/sso/{ref}/saml/acs` |

También cambia la **dirección de entrada** que se reparte al equipo o se pone como acceso en el proveedor
(`{JIGHUB_BASE_URL}/sso/{ref}/entrar?clave=…`): copia la nueva de la misma pantalla.

Si la organización **exige** SSO, un dueño puede entrar por otra vía (passkey, GitHub o Google) y, desde la pantalla «Esta
organización exige inicio de sesión único», abrir los ajustes de SSO para copiar las direcciones o dejar de exigirlo. Un dueño que solo
entra por SSO necesita un enlace emitido en el servidor: `jighub admin enlace <usuario>`.

## Antes de desplegar la comparación con jig

La primera comparación juzga por fecha las filas que ya existen: la que tenga en jig un proyecto creado más de 10 s después del
alta en jighub queda en duda (privada y sin tokens). Puede ser un falso positivo (un proyecto restaurado copiándolo o
importándolo, o registrado antes de existir en jig), así que se mira antes, sin cambiar nada.

1. Las altas, con el usuario dueño de la base (el de la aplicación solo ve las de una organización):

   ```sql
   SELECT o.slug, p.slug, p.jigd_project, (extract(epoch FROM p.created_at) * 1000)::bigint AS alta_ms
   FROM projects p JOIN organizations o ON o.id = p.org_id ORDER BY p.jigd_project;
   ```

2. Por cada `jigd_project`, contra el mismo `jigd`: `jig project show <nombre> --json`, campo `created_unix_ms`.
3. Revisar las filas con `created_unix_ms > alta_ms + 10000`. Si es el mismo proyecto, tras desplegar
   **no hay cómo enlazarlo después** (la fila no tiene huella con qué demostrarlo, y un proyecto de jighub es para siempre de
   un solo proyecto de jig). Si alguna queda en duda y es el mismo proyecto, no actualices y abre antes una tarea en jighub.

## Equipos que el proveedor de identidad llenó sin enlazar (equipos anidados)

Poner un padre a un equipo que llena el proveedor de identidad pide ser dueño de la organización, porque quien entre por
ahí hereda los accesos del padre. Un equipo que SCIM llenó **antes** de esta versión sin enlazarlo a un grupo no cuenta
como conectado hasta que el proveedor vuelva a meter a alguien. Antes de colgar un equipo así de otro, comprueba quién lo
llena.

