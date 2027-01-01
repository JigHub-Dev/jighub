# Desplegar e instalar jighub

Qué está **probado** y qué **no** va marcado en cada sección; al final hay una lista de lo que solo puede hacer una persona
(tener un dominio, crear el servidor, crear cuentas).

**¿Vas a instalarlo en el servidor de tu empresa?** Ve a la sección 3: es la guía completa, paso a paso. La 2 es la variante con Coolify en un VPS.

| Pieza | Estado |
|---|---|
| Imagen de jighub (Go estático sobre Debian slim con `git`, uid 10001, `HEALTHCHECK`) | Probada en arm64, con importación desde git de punta a punta. amd64: solo comprobada la compilación cruzada del binario; la etapa final ejecuta `apt-get`, así que construir para otra arquitectura necesita QEMU. |
| `docker-compose.yml` completo (jighub, PostgreSQL, jigd por red, S3 local, respaldos) y perfil `observabilidad` | Probado de cero con `deploy/instalar.sh`: dueño con passkey, proyectos creados e importados, respaldo, borrado de volúmenes, restauración, `actualizar.sh` y aviso entregado por webhook (Docker 29, arm64). |
| Imagen de jigd (Linux) | Construida desde el código de jig con `deploy/construir-jigd.sh`. jig todavía no publica la suya. |
| Plantilla de Coolify (`deploy/coolify/docker-compose.yml`) | Validada con `docker compose config` (quitando `exclude_from_hc`, que solo entiende Coolify). **No se ha desplegado en un Coolify real.** |
| Helm | `helm lint --strict` y `helm template` en verde con los valores por omisión y con todo activado; manifiestos validados contra los esquemas de Kubernetes 1.31 y las reglas con `promtool`. **Sin instalar en un clúster** (`deploy/helm/jighub/README.md`). |

## Qué hay en cada forma de instalar

| | Compose y Coolify | Helm |
|---|---|---|
| Avisos al teléfono | `JIGHUB_PUSH=true` | `push: true` |
| Expresiones regulares en la búsqueda | `JIGHUB_REGEX=true` | `regex: true` |
| Pedir un respaldo desde la web | sí, en un minuto | sí con `backup.enabled`, en 5 minutos |
| Copia externa (`OFFSITE_*`) y latido del respaldo (`BACKUP_HEARTBEAT_URL`) | en `.env` | en `backup.extraSecret` |
| Restauración de prueba semanal | sí (`BACKUP_ENSAYO_DIAS`) | sí con `backup.enabled` y un usuario con `CREATEDB` |
| Archivos por proyecto | `JIGHUB_MAX_FILES` (15 000) | `maxFiles` (15 000) |
| Subidas grandes de git de una en una | sí | sí |
| Servir `jh` (`/jh/install.sh`) | `JIGHUB_JH=true` | `jh: true` |
| Avisos de la instalación por webhook y latido (`JIGHUB_ALERT_WEBHOOK_URL`, `JIGHUB_HEARTBEAT_URL`; llevan token) | en `.env` (Coolify: variables del recurso) | en el Secret `existingSecret` |
| Imágenes en los issues (`JIGHUB_ISSUE_IMAGES`) y foto de perfil (`JIGHUB_FOTO_SUBIDA`) | en `.env` | `issueImages: true` y `jighubEnv` |
| Color de sintaxis en los cambios (`JIGHUB_DIFF_COLOR`) | en `.env` | `jighubEnv` |
| Fallos de dependencias y visitas (`JIGHUB_OSV`, `JIGHUB_TRAFFIC`; encendidos) | en `.env` | `jighubEnv.JIGHUB_OSV` y `traffic` |
| Enviar a un git externo y migrar (`JIGHUB_GIT_PUSH_MIRROR`, `JIGHUB_MIGRATE`) | en `.env` | `jighubEnv` |
| Red interna (`JIGHUB_IMPORT_ALLOW_PRIVATE`, `JIGHUB_IMPORT_ALLOW_HTTP`, `JIGHUB_WEBHOOKS_ALLOW_PRIVATE`, `JIGHUB_SSO_ALLOW_PRIVATE`) | en `.env` | `import.allow*` y `jighubEnv` |
| Portada que explica jig, organizaciones abiertas y proyectos de jigd (`JIGHUB_LANDING_JIG`, `JIGHUB_OPEN_ORG_CREATION`, `JIGHUB_SYNC_ALL_PROJECTS`) | en `.env` | `jighubEnv` |
| DPoP exigido (`JIGHUB_REQUIRE_DPOP`) | sí (`.env` lo cambia) | sí |

Cualquier otro ajuste (`.env.example` los explica) va en `.env` o en `jighubEnv` de Helm. La prueba
`internal/config/paridad_test.go` falla si el código lee una variable nueva que falte en alguna de esas formas.

Sin probar en un clúster: lo de Helm solo se ha comprobado con `helm template`.

## Qué corre

```
                     Internet ── proxy con TLS (Caddy, Traefik…) ───── jighub:8080  (web, API, emisor de tokens; jigd no se publica)
   compose interno:   jighub ──HTTP+JWT/DPoP──► jigd        jighub ──► db (PostgreSQL 17)        backup ──► db, jigd, jighub-data, s3
                      jigd ──GET /.well-known/jwks.json──► jighub              (jigd valida los tokens con las claves públicas de jighub)
```

| Servicio | Imagen | Datos (volumen) | Límites por omisión |
|---|---|---|---|
| `jighub` | `localhost/jighub/jighub` (este repo, `Dockerfile`; Debian slim con `git`, uid 10001) | `jighub-data` (`/data`: caché de árboles) e `importaciones` (`/importaciones`, compartido con jigd) | 768 MB, 1 CPU, 256 procesos, solo lectura, sin capacidades |
| `jigd` | `localhost/jighub/jigd` (`deploy/jigd/`) | `jigd-data` (`/data/home` almacén, `/data/work` carpetas) | 1 GB, 2 CPU, 512 procesos |
| `db` | `postgres:17` | `pgdata` | 1,5 GB, 2 CPU |
| `s3` | `rustfs/rustfs:1.1.0` | `s3-data` | 512 MB, 1 CPU |
| `backup` | `localhost/jighub/backup` (`deploy/backup/`) | `backups` (o la ruta de `BACKUP_PATH`) | 512 MB |

Notas de diseño:

- **MinIO ya no publica imágenes** (dejó de hacerlo en 2025). El S3 local es RustFS (Apache-2.0, API S3) y las copias usan `rclone`,
  que habla con cualquier S3. jighub **todavía no guarda archivos de usuarios en S3**: el servicio está reservado para ellos y los
  respaldos ya lo incluyen. En producción puede apuntarse a Cloudflare R2 o Backblaze B2 cambiando solo variables.
- jighub llega a jigd por `http://jigd:7080` dentro de la red del compose; los tokens (JWT RFC 9068, Ed25519, 5 min, DPoP) van igual.
  Hacia fuera, quien termina TLS es el proxy (Traefik de Coolify, Caddy o Cloudflare Tunnel): `jigd` corre con `behind_proxy = true`.
- **Enviar a un repositorio externo.** jighub arma cada envío en `/importaciones` (`JIGHUB_IMPORT_DIR`), un volumen solo suyo; la imagen
  trae `git` y `ca-certificates`. `JIGHUB_IMPORT_MAX_MB`, `JIGHUB_IMPORT_ALLOW_PRIVATE` y `JIGHUB_IMPORT_ALLOW_HTTP` (por omisión
  solo HTTPS a direcciones públicas). El código se trae desde la computadora con `jig git upload`, con jigd abierto por red.
- jigd solo **valida** tokens, con las claves públicas que jighub sirve en `/.well-known/jwks.json`.
  `deploy/jigd/entrypoint.sh` genera `jigd.toml` desde variables en cada arranque y, por omisión (`JIGD_JWKS_MODE=file`), baja ese JWKS por la red
  interna (`http://jighub:8080/…`, hasta 180 s de espera porque jigd no arranca sin claves) a un archivo que jigd lee con `jwks = "file://…"`, y lo
  refresca cada minuto (así una rotación llega sola). Sirve igual con `localhost` en HTTP que con un dominio. Con `JIGD_JWKS_MODE=url` jigd baja el JWKS él
  mismo por HTTPS (`jwks = "https://<jighub>/.well-known/jwks.json"`, la vía directa de jig) y no arranca si jighub aún no responde.
- **Agentes y CLI `jig`.** Dentro del servidor, `docker compose exec jigd jig …` (socket Unix del volumen `jigd-data`). Desde
  otras máquinas, por red con `jig login` y `jig clone https://…`, si el proxy publica las rutas de la sección 3 (`docs/PROTOCOLO.md`
  de jig, «El cliente `jig` por red»).
- **Clonar sin cuenta** no está disponible con estas formas de instalar: su contenedor de jigd (`deploy/jigd/entrypoint.sh`)
  escribe siempre `public_reads = false` y no hay variable que lo cambie.

## 1. Probar en local (un comando)

Requisitos: `bash`, `curl`, `python3` (con él `instalar.sh` crea `.env`) y Docker con los complementos Compose v2 y `buildx` (Docker Desktop, Docker Engine o, en macOS, una VM de Lima: `limactl create --name=docker template:docker`
y `docker.lima` en lugar de `docker`; los scripts lo detectan y le pasan a la VM las variables de la instalación). La VM de Lima monta `$HOME`
de solo lectura: el árbol (y `JIG_SRC`, si lo das) deben estar dentro, y ahí `BACKUP_PATH` no puede ser una carpeta de macOS. Con poca memoria,
limita la compilación con `CARGO_BUILD_JOBS=3` (jigd) y `GO_BUILD_JOBS=3` (jighub). Para construir la imagen de jigd hace falta además el `jig` del equipo
(`~/.jig/bin/jig`) para exportar su código.

```bash
deploy/instalar.sh                                       # http://localhost:8080
deploy/instalar.sh --url http://localhost:18080 --port 18080   # si el 8080 ya está ocupado
```

Hace, en orden: crea `.env` con secretos nuevos (`POSTGRES_PASSWORD`, `S3_SECRET_KEY`, `JIGHUB_SECRET_KEY`, `JIGHUB_METRICS_TOKEN`; permisos 600;
si `.env` ya existe no lo toca), construye la imagen de jigd si no existe (la primera vez compila jig en release: unos 3 a 5 minutos), construye jighub,
arranca todo y espera a `/listo`. Termina diciendo qué falta:

Los guiones de `deploy/` miran antes lo que necesitan (Docker y Compose, `.env`, puertos, sitio en disco, imágenes) y, si algo
no está, dicen qué hacer sin haber cambiado nada. Con un `.env` que ya existe, `instalar.sh` no acepta opciones que digan otra
cosa que él: se cambia el `.env`. Si no hay `.env` pero quedan datos de una instalación anterior, tampoco crea uno nuevo.

> Falta crear al dueño: abre `http://localhost:8080/registro?codigo=…` y registra tu passkey.

**El primer dueño** se registra en el navegador, con passkey (Touch ID, llave o gestor de contraseñas); con eso el registro se cierra
y se entra por `/entrar`. Mientras no haya ninguna cuenta, `/registro` pide un **código de instalación** que solo ve quien tiene el
servidor: sale en el registro de jighub al arrancar (la línea «todavía no hay ninguna cuenta», campo `código`), y
`docker compose exec jighub /usr/local/bin/jighub admin codigo-registro` da la dirección que ya lo lleva. En un servidor al que lleguen otras personas, créalo antes desde la terminal (sección 3, paso 4). Si pierdes
la passkey:

```bash
docker compose exec jighub /usr/local/bin/jighub admin enlace      # enlace de un solo uso, vale 15 minutos
```

Las passkeys están ligadas al host de `JIGHUB_BASE_URL`: abre jighub siempre con esa dirección, y no la cambies después sin
asumir que hay que registrar passkeys nuevas (con el enlace de arriba).

Para ver un proyecto de prueba servido por el jigd del compose:

```bash
docker compose exec jigd sh -c 'mkdir -p /tmp/demo && echo "# Demo" > /tmp/demo/README.md && jig import /tmp/demo --project demo'
```

jighub registra los proyectos de jigd (`JIGHUB_SYNC_ALL_PROJECTS`) y aparecen en `/proyectos`.

## 2. Producción con Coolify en un VPS

La variante con [Coolify](https://coolify.io) en un VPS, con un DNS delante (aquí, Cloudflare). **La plantilla no se ha
desplegado en un Coolify real.** Cambia `jighub.empresa.com`, `<IP>` y `<tu-organización>` por los tuyos.

### Paso 1 · El dominio

Un nombre propio, con HTTPS, en el registrador que prefieras. Elígelo antes de crear cuentas: las passkeys quedan ligadas a él.

### Paso 2 · El VPS

- Ubuntu 24.04 LTS, mínimo 2 CPU y 4 GB; recomendado **4 CPU y 8 GB y 80 GB de disco** (jigd guarda los almacenes de los proyectos y
  los respaldos viven en el mismo disco, o en otro si lo montas). Coolify pide, como mínimo, 2 CPU, 2 GB y 10 GB.
- Cualquier proveedor sirve. Acceso SSH con llave, sin contraseña. Cortafuegos del proveedor: 22, 80 y 443
  (y 8000 solo mientras terminas de configurar Coolify).
- Anota la IP pública.

### Paso 3 · DNS

Registro `A`: `jighub.empresa.com` → IP del VPS. `jigd` no se publica con esta plantilla: jighub llega a él por dentro.
Con Cloudflare, empieza con la nube **gris** (solo DNS) hasta que Coolify obtenga el certificado (Let's Encrypt, HTTP-01);
después puedes activar el proxy (nube naranja) con **SSL/TLS: Full (strict)**. Las conexiones SSE de jighub mandan un latido
cada 15 s, por debajo del tiempo de inactividad de Cloudflare. *(Cómo se comporta la cadena Cloudflare → Traefik no se ha
comprobado aquí.)*

### Paso 4 · Instalar Coolify

En el VPS, como root (el instalador oficial de Coolify v4; guarda `/data/coolify/source/.env`, tiene las claves de Coolify):

```bash
curl -fsSL https://cdn.coollabs.io/coolify/install.sh | bash
```

Abre `http://<IP>:8000`, crea la cuenta de administrador (en cuanto puedas, ponle dominio propio a Coolify y cierra el 8000).
Añade el servidor local («localhost») y deja Traefik como proxy.

### Paso 5 · Imágenes

Coolify no compila nada en el VPS: usa imágenes de un registro. Este repositorio no publica imágenes: constrúyelas en tu
máquina y súbelas al tuyo. `<registro>` es, por ejemplo, `ghcr.io/<tu-organización>`, y antes hace falta `docker login`.

```bash
JIG_SRC=/ruta/al/codigo-de-jig PUSH=1 deploy/construir-jigd.sh <registro>/jigd:0.1.0
docker buildx build -t <registro>/jighub:0.1.0 --build-arg VERSION=0.1.0 --push .
docker buildx build -t <registro>/jighub-backup:0.1.0 --build-arg JIGD_IMAGE=<registro>/jigd:0.1.0 --push deploy/backup
```

*(Sin ensayar contra un registro.)* Si las imágenes son para otra arquitectura que la de tu máquina, añade `--platform`
(y `PLATFORMS=…` en `construir-jigd.sh`). Si el paquete del registro es privado, en Coolify, **Keys & Tokens → Registries**,
añade el registro con un token de solo lectura.

### Paso 6 · Crear el recurso en Coolify

1. **Projects → New → Docker Based → Docker Compose Empty**, y pega `deploy/coolify/docker-compose.yml`.
2. **Environment Variables** (Coolify marca en rojo las requeridas):
   - `JIGHUB_IMAGE=<registro>/jighub:0.1.0`, `JIGD_IMAGE=<registro>/jigd:0.1.0`, `BACKUP_IMAGE=<registro>/jighub-backup:0.1.0`
   - `JIGHUB_SECRET_KEY` = salida de `openssl rand -base64 32`. **Guárdala fuera del VPS.**
   - Opcionales: `JIGHUB_SIGNUP`, `JIGHUB_ORG_SLUG`/`JIGHUB_ORG_NAME`/`JIGHUB_ORG_VISIBILITY` (`private` por defecto; `public` para que la organización de la instalación nazca pública), OAuth de GitHub y Google, SMTP, `OFFSITE_*` (ver más abajo).
   - Coolify genera `SERVICE_PASSWORD_POSTGRES`, `SERVICE_PASSWORD_S3` y `SERVICE_PASSWORD_METRICS`.
3. **Domains**: solo el servicio `jighub` → `https://jighub.empresa.com:8080` (el puerto después del dominio es el del contenedor; los
   visitantes siguen entrando por 443). Coolify rellena `SERVICE_URL_JIGHUB`, que la plantilla usa como `JIGHUB_BASE_URL`. A
   `jigd` no le pongas dominio.
4. **Deploy**. Cuando `jighub` salga sano, corre en la terminal del contenedor `jighub admin codigo-registro`, abre la
   dirección que da y crea al dueño. O sin pasar por la web:
   `jighub admin crear-dueno <usuario>`.

Sin dominio todavía, Coolify genera uno `sslip.io` para probar. **Las passkeys quedan ligadas a ese host**: al cambiar de dominio
hay que registrarlas de nuevo (con `jighub admin enlace`, que se corre desde la terminal del contenedor en Coolify).

### Actualizar en Coolify

Antes de actualizar, lee `docs/ACTUALIZAR.md`: lo que haya que hacer a mano está ahí.

Cambia las tres etiquetas de imagen y vuelve a desplegar. jighub migra la base al arrancar (goose y River; lo que no sirva para la versión
anterior lo dice `jighub admin migraciones-pendientes`, ver `docs/ACTUALIZAR.md`). Antes de
actualizar, fuerza un respaldo: terminal del contenedor `backup` → `backup.sh once`.

## 3. Instalar en el servidor de tu empresa (docker compose)

Un servidor, una empresa. **Probado** (VM limpia, arm64): `.env` propio, `deploy/instalar.sh`, Caddy con el certificado de una
autoridad propia, dueño creado por terminal, `jig login`, `push`, `clone` y `land` por red, actualizar, restaurar en un servidor
vacío y lo de «Si algo se rompe» (salvo TOTP y SSO). **Sin ensayar:** un nombre público con Let's Encrypt, las imágenes ya hechas,
la copia externa y amd64.

### Paso 1. Lo que necesitas

- Un servidor Linux. Recomendado 4 CPU, 8 GB y 80 GB de disco; **mínimo 2 CPU** (hay servicios con límite de 2 y Docker no arranca
  uno que pida más de las que hay).
- Docker Engine 23 o posterior con los complementos `compose` (2.1.1 o posterior) y `buildx`
  ([cómo instalarlo](https://docs.docker.com/engine/install/)), más `git`, `bash`, `curl`, `openssl` y,
  para que `instalar.sh` cree el `.env`, `python3`. Tu usuario, en el grupo `docker` (equivale a ser root).
- Un nombre DNS (aquí `jighub.empresa.com`) y un certificado que los navegadores acepten. **No `http://`** fuera de `localhost`. Las
  passkeys quedan ligadas a ese nombre. **Usa un nombre**, aunque sea interno: con solo una IP no hay passkeys (ver «Con una IP en
  vez de un nombre»).
- Puertos 80 y 443 para el proxy; 8080, 7080 y 9001 libres en `127.0.0.1`.
- Salida a internet para construir (Docker Hub, `proxy.golang.org`, `registry.npmjs.org`, `crates.io`, `static.rust-lang.org`,
  `deb.debian.org`) y para bajar las de PostgreSQL 17, RustFS y rclone que fija `docker-compose.yml`.
- El código de jighub y, para `jigd`, o las imágenes ya hechas o el código de jig:

  ```bash
  git clone https://github.com/jighub-dev/jighub.git   # la carpeta de la instalación: aquí corren las órdenes de esta guía
  git clone https://github.com/jighub-dev/jig.git      # solo para construir jigd
  ```

Las imágenes que se construyen aquí se llaman `localhost/jighub/…`: ningún registro público sirve ese nombre, así que Docker no
puede bajar otra cosa en su lugar. No uses nombres `jighub/…`: los buscaría en Docker Hub, donde ese espacio no es nuestro.

### Paso 2. El archivo `.env`

Una sola vez, dentro de la carpeta de jighub (no muestra los secretos en pantalla):

```bash
cp deploy/.env.example .env && chmod 600 .env
{
  echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)"
  echo "S3_SECRET_KEY=$(openssl rand -hex 24)"
  echo "JIGHUB_SECRET_KEY=$(openssl rand -base64 32)"
  echo "JIGHUB_METRICS_TOKEN=$(openssl rand -hex 24)"
} >> .env
```

No repitas el bloque: añadiría secretos nuevos al final, ganarían esos y PostgreSQL ya no aceptaría la contraseña. Después cambia
estas líneas del `.env` **antes del primer arranque**:

| Variable | Valor |
|---|---|
| `JIGHUB_BASE_URL` | `https://jighub.empresa.com`, sin barra final. No la cambies después. |
| `JIGD_PUBLIC_URL` | La misma. Sin ella `jig` no puede entrar desde otras máquinas. |
| `JIGHUB_ORG_SLUG`, `JIGHUB_ORG_NAME` | Tu organización. Cambiar el `SLUG` más tarde crea otra organización vacía. |
| `BACKUP_PATH` | Una carpeta en otro disco, por ejemplo `/mnt/respaldos/jighub`. |
| `OFFSITE_*` | Copia de cada respaldo a un S3 fuera del servidor (recomendado). |
| `JIGHUB_TRUSTED_PROXIES` | Solo si el proxy no corre en este servidor: su dirección. Para el de aquí ya viene (la puerta de enlace de la red, `10.213.87.1`). |
| `JIGHUB_SUBNET`, `JIGHUB_GATEWAY` | Solo si `10.213.87.0/24` choca con una red tuya o hay dos instalaciones en la máquina. |
| `JIGHUB_SSO_ALLOW_PRIVATE`, `JIGHUB_WEBHOOKS_ALLOW_PRIVATE` | `true` solo si el proveedor de acceso (SSO) o los webhooks están en la red interna. |
| `JIGHUB_SMTP_*` | Correo, por un puerto con STARTTLS (587) o por el 465 (TLS desde el inicio). Sin correo no hay avisos por correo ni alta o recuperación por correo; las invitaciones de la administración sirven por enlace. |

`deploy/instalar.sh` también sabe crear el `.env` (`--url`, `--jigd-url`, `--bind`, `--port`), pero arranca en el acto, sin dejarte
poner lo demás.

**Lo que Compose no pasa.** A jighub solo le llegan las variables que `docker-compose.yml` nombra (entre ellas, las de
`deploy/.env.example`); las demás, puestas en `.env`, se ignoran sin avisar. Cualquier otra del `.env.example` de la raíz se añade
en `docker-compose.override.yml`, junto al otro (se carga solo):

```yaml
services:
  jighub:
    environment:
      JIGHUB_AGENTS_PER_PERSON: "50"
```

### Paso 3. Construir y arrancar

Con el código de jig en una carpeta, por ejemplo una copia de https://github.com/jighub-dev/jig (si el servidor tiene un
`jig` con el proyecto `jig`, sobra `JIG_SRC`):

```bash
JIG_SRC=/ruta/al/codigo-de-jig deploy/instalar.sh
curl -fsS http://127.0.0.1:8080/listo
```

Compila jigd (con poca memoria, delante `CARGO_BUILD_JOBS=3 GO_BUILD_JOBS=3`), construye jighub y los respaldos, arranca y espera
hasta 300 s. Se puede repetir: no toca un `.env` que ya existe.

**Con imágenes ya hechas**, sin el código de jig: pon en `.env` `JIGHUB_IMAGE`, `JIGD_IMAGE` y `BACKUP_IMAGE`, entra en el registro
(`docker login <registro>`) o cárgalas (`docker load -i <archivo>`) y corre `deploy/instalar.sh`: baja las que falten y no
construye encima de ellas. Solo construye las que se llamen `localhost/…`.

### Paso 4. Crear al dueño, antes de publicar

```bash
docker compose exec jighub /usr/local/bin/jighub admin crear-dueno ana "Ana Pérez"
```

Esto cierra `/registro` (que mientras no haya cuentas pide el código de `jighub admin codigo-registro`). Imprime un enlace de un solo uso que vence en 15
minutos y solo abre con el proxy ya puesto (paso 5). Para sacar otro: `… jighub admin enlace ana`. La página que abre se titula
«Recuperar tu cuenta», también la primera vez: pulsa **Recuperar mi cuenta** y después registra tu passkey en
**Ajustes → Entrar y seguridad → Seguridad**. El dueño queda como `owner` de la organización de la instalación (`JIGHUB_ORG_SLUG`).

Antes, `crear-dueno` no lo dejaba en la organización: mandaba como administrador de la instalación pero no salía en la lista de
miembros ni recibía lo que va a las dueñas. En una instalación así, una vez:

```bash
docker compose exec jighub /usr/local/bin/jighub admin reparar-dueno ana
```

Sin usuario toma la primera cuenta, y no la añade si la organización ya tiene dueña: en ese caso hay que escribir el usuario. A quien ya
es miembro no le cambia el rol.

### Paso 5. El proxy con TLS

`jighub` (8080) y `jigd` (7080) solo escuchan en `127.0.0.1`. `jigd` sale por **el mismo nombre que jighub** (`jig clone` solo sigue a
un servidor del mismo origen). Con Caddy en el mismo servidor ([cómo instalarlo](https://caddyserver.com/docs/install)), copia
`deploy/Caddyfile.ejemplo` a `/etc/caddy/Caddyfile`, cambia el nombre y recarga con `sudo systemctl reload caddy`. Es este:

```
{
	log default {
		format filter {
			wrap json
			fields {
				request>uri regexp "(?i)((?:/|%(?:25)*2f)invitacion(?:/|%(?:25)*2f)+|(?:[?&]|%(?:25)*(?:3f|26))(?:t|token|access_token|clave|invitacion|code|state|codigo|user_code|secret|pase|k)(?:=|%(?:25)*3d)|jh_(?:pat|agt|oat|ort|oac|ocs|scim|inv|dvc)_)[^?#&]+" "${1}***"
				request>headers>Referer delete
				request>headers>Hx-Current-Url delete
			}
		}
	}
}

jighub.empresa.com {
	@abierto {
		method GET
		path /v1/health /v1/auth-info /v1/tip
	}
	@eventos {
		method GET
		path /v1/events
		expression `{query}.matches("^project=[A-Za-z0-9_.-]+&types=land_entered(&trunk=[A-Za-z0-9_.%-]+)?$")`
	}
	handle @eventos {
		reverse_proxy 127.0.0.1:7080 {
			header_up -Cookie
			flush_interval -1
			lb_try_duration 30s
			lb_try_interval 200ms
		}
	}
	@operaciones {
		method POST
		path /v1/trunk_tree /v1/trunk_records /v1/trunk_blobs /v1/trunk_history /v1/blob_missing /v1/blob_put /v1/land /v1/log /v1/show /v1/diff /v1/cat /v1/tree /v1/blame /v1/why /v1/ping /v1/history_base /v1/push_state /v1/runner_claim /v1/runner_heartbeat /v1/job_tree /v1/blob_get /v1/runner_result /v1/verify_status /v1/runs /v1/verify_now
	}
	handle @abierto {
		reverse_proxy 127.0.0.1:7080 {
			header_up -Cookie
			lb_try_duration 30s
			lb_try_interval 200ms
		}
	}
	handle @operaciones {
		reverse_proxy 127.0.0.1:7080 {
			header_up -Cookie
			lb_try_duration 30s
			lb_try_interval 200ms
		}
	}
	# Leen la historia git entera o retienen memoria en jigd: git_mirror, de uno en uno; git_bundle, cuatro a la vez. No
	# quitarlos: sin ellos basta pedir muchas a la vez para agotar la memoria de jigd (no cubre a quien pide y cuelga). Cada uno escribe 127.0.0.1:7080 de otra
	# forma porque Caddy cuenta las peticiones en curso por el texto de la dirección. git_index no se publica.
	@git_mirror {
		method POST
		path /v1/git_mirror
	}
	handle @git_mirror {
		request_body {
			max_size 256KiB
		}
		reverse_proxy [::ffff:127.0.0.1]:7080 {
			header_up -Cookie
			request_buffers 256KiB
			unhealthy_request_count 1
			lb_try_duration 20s
			lb_try_interval 100ms
			transport http {
				max_conns_per_host 1
			}
		}
	}
	@git_bundle {
		method POST
		path /v1/git_bundle
	}
	handle @git_bundle {
		request_body {
			max_size 64KiB
		}
		reverse_proxy [::ffff:7f00:1]:7080 {
			header_up -Cookie
			request_buffers 64KiB
			unhealthy_request_count 4
			lb_try_duration 20s
			lb_try_interval 100ms
			transport http {
				max_conns_per_host 4
			}
		}
	}
	# jig git upload con la historia convertida en la máquina (jig 305). Lo que pida crear un proyecto no pasa.
	@historia {
		method POST
		path /v1/history_missing /v1/history_put /v1/history_apply
	}
	handle @historia {
		# La vista previa de history_missing (--dry-run) lleva el principio de cada archivo, 3 MiB por petición como mucho; jigd corta en 4.
		request_body {
			max_size 5MiB
		}
		@crea vars_regexp {http.request.body} `\\|"new"\s*:\s*true`
		route {
			respond @crea 403
			reverse_proxy 127.0.0.1:7080 {
				header_up -Cookie
				lb_try_duration 30s
				lb_try_interval 200ms
			}
		}
	}
	# jig git upload (jig @299) y jig push: historia a un proyecto que ya existe. Con `new: true` jig crearía uno que jighub no conoce.
	@subida {
		method POST
		path /v1/git_bundle_put /v1/git_bundle_apply /v1/history_pack /v1/push_apply
	}
	handle @subida {
		request_body {
			max_size 3MiB
		}
		@a_existente {
			vars_regexp {http.request.body} `"new"\s*:\s*false`
			not vars_regexp {http.request.body} `\\|"new"\s*:\s*true`
		}
		handle @a_existente {
			reverse_proxy 127.0.0.1:7080 {
				header_up -Cookie
				lb_try_duration 30s
				lb_try_interval 200ms
			}
		}
		handle {
			respond 403
		}
	}
	handle {
		reverse_proxy 127.0.0.1:8080 {
			header_up X-Real-IP {remote_host}
			lb_try_duration 30s
			lb_try_interval 200ms
		}
	}
}
```

- `lb_try_duration` hace que Caddy retenga hasta 30 s las peticiones mientras `jighub` o `jigd` se recrean al actualizar, y
  solo repite lo que es seguro repetir (una escritura, únicamente si no llegó a conectar). Sin eso, cada actualización da 502.
- `jig verify` funciona por la red con `verify_status` y `runs` (los lee quien tiene un rol en el proyecto) y `verify_now` (la pide
  quien lo mantiene). Entregar un resultado, `runner_result`, es solo de un runner registrado. Cancelar una verificación se hace en
  jighub; descartar un resultado o aceptar reglas nuevas, en la máquina del servidor.
- **No publiques `jigd` entero.** Las demás rutas administran, crean o borran proyectos, o gastan disco fuera de cuota. El mismo
  Caddyfile está en [`deploy/Caddyfile.ejemplo`](../deploy/Caddyfile.ejemplo).
- Con `new: true`, `git_bundle_apply`, `history_apply` y `push_apply` crearían un proyecto (`history_missing`, `history_put` e
  `history_pack` lo preparan):
  piden `all:create`, que jighub no da a ninguna persona ni agente, y el proxy además lo niega. Se crea en jighub y se sube
  a ese proyecto vacío, que admite su historia entera de una vez.
  El Ingress de Helm trae `proxy-body-size: 3m` para ingress-nginx (`ingress.annotations`); con otro controlador, deja pasar
  al menos 3 MiB: las partes de `blob_put`, `git_bundle_put` y `history_put` son de 2,7 MiB, y los lotes de `history_pack`, de 3 MiB como mucho.
- El navegador manda la sesión web también a `/v1/*`: `header_up -Cookie` la quita. El Ingress de Helm **no la quita** (la API de
  Ingress no sabe; la anotación de ingress-nginx viene desactivada). `jigd` la ignora, pero le llega.
- Caddy pide el certificado solo si el nombre es público y 80 y 443 están abiertos. En una red interna, `tls <certificado> <clave>` con
  uno de tu autoridad; las máquinas con `jig` entran con `jig login … --ca <pem>`.
- jighub cree la IP del visitante solo del proxy declarado en `JIGHUB_TRUSTED_PROXIES`. Si al
  entrar por el proxy el registro avisa de cabeceras desde una dirección sin declarar, es la que falta ahí.
- **El proxy pasa el `Host` tal cual llega** (Caddy y Traefik ya lo hacen; en nginx, `proxy_set_header Host $http_host`).
  jighub contesta `421` a cualquier nombre que no sea el de `JIGHUB_BASE_URL`, con su puerto, o el de los sitios encendidos.
  Pasan las sondas (`/salud`, `/salud/vivo`, `/listo`, `/metrics`, `/.well-known/jwks.json`) y lo pedido a `localhost` o `127.0.0.1`.
- Con otro proxy (nginx, sin probar) hace falta lo mismo, que añada `X-Forwarded-For`, sin un tope de cuerpo menor que el de jighub y sin búfer en las respuestas.
- Las direcciones de jighub pueden llevar enlaces personales. El bloque `log default` del principio los tapa en lo que anota
  Caddy; el Ingress de Helm apaga el registro de accesos de ingress-nginx para jighub, que ya anota cada petición. Con otro
  proxy o controlador, si anota las direcciones, que tape lo mismo o no las anote.
- Si el proxy está en otra máquina, `JIGHUB_BIND` y `JIGD_BIND` a la IP interna de este servidor (o `0.0.0.0`) y cierra los puertos
  en el cortafuegos de la red: `ufw` no filtra los puertos que publica Docker.

Comprueba desde otra máquina (la segunda la contesta `jigd`: `{"issuer":"https://jighub.empresa.com"}`):

```bash
curl -fsS https://jighub.empresa.com/listo
curl -fsS https://jighub.empresa.com/v1/auth-info
```

### Paso 6. Tu equipo

- **Personas:** en **Organización → Quién puede → Miembros → Invitar por enlace**.
- **Máquinas con agentes:** necesitan la CLI `jig` instalada (`curl -fsSL https://jighub.empresa.com/install.sh | sh`; para Linux
  arm64 no hay paquete y el propio instalador dice cómo compilarlo). Después `jig login https://jighub.empresa.com` y
  `jig clone https://jighub.empresa.com/<organización>/<proyecto>`.
- **Traer un proyecto que ya tienes:** en **Nuevo proyecto** deja marcada «Voy a subir un repositorio que ya tengo»; la página que
  sale trae las órdenes (`jig push … --dry-run` y `--confirm`). Así subido queda **enlazado**: solo recibe `jig push`, y un
  `jig land` desde un `jig clone` se rechaza. Si de ahora en adelante se trabaja ahí, quien es dueño lo desenlaza en
  **Ajustes → Espacio y borrado → Archivar, traspasar o borrar** (sin vuelta atrás).
- **Acceso:** en un proyecto privado, estar en la organización no basta: **Ajustes → Quién puede → Acceso**, en cada proyecto.
- `jigd` solo aloja: las pruebas de los proyectos corren en tus propios runners.

### Paso 7. Antes de darlo por hecho

Revisa la instalación; `--correo` manda además un mensaje de prueba:

```bash
docker compose exec jighub /usr/local/bin/jighub admin comprobar --correo tu@ejemplo.com
```

Mira los ajustes, la clave maestra, las carpetas y el disco, los respaldos, la versión, la base (versión, migraciones,
cuentas, clave de firma, trabajos descartados), `jigd`, el correo y que la dirección pública llegue a jighub con un
certificado válido. No cambia nada. Cada línea sale como `BIEN`, `AVISO` o `MAL`
con lo que hay que hacer, y la orden termina con error si algo está `MAL`. Sirve igual cuando algo deja de funcionar.

`deploy/respaldar.sh`, `deploy/respaldar.sh list`, y guarda **fuera del servidor** `.env` y `docker-compose.override.yml`. Restaurar:
sección 4; si algo se rompe (disco lleno, base perdida, `.env` o clave perdidos): «Si algo se rompe», en la misma sección.
Actualizar y volver atrás: `docs/ACTUALIZAR.md`, «Con Docker Compose».

### Si algo falla

Primero, `jighub admin comprobar` (paso 7).

| Síntoma | Qué pasa y qué hacer |
|---|---|
| `define POSTGRES_PASSWORD en .env` (o `JIGHUB_SECRET_KEY`) | `.env` sin secretos, por ejemplo copiado del de ejemplo sin rellenar. Si nunca arrancó, borra `.env` y repite el paso 2. |
| `jighub no quedó listo en 300s` | `curl http://127.0.0.1:8080/listo` dice qué falta; `docker compose logs jighub jigd`. |
| jigd: `no pude bajar las claves` | jighub no arrancó: mira su registro. |
| `password authentication failed` | `POSTGRES_PASSWORD` cambió tras el primer arranque; PostgreSQL solo la toma al crear la base. Repón la anterior. |
| `El puerto … ya está ocupado` o `port is already allocated` | Cambia `JIGHUB_PORT`, `JIGD_PORT` o `S3_CONSOLE_PORT` en `.env`; antes de la primera instalación, repite como dice el mensaje. |
| `Poco sitio en …` | `docker builder prune` y `docker image prune`, o un disco mayor. Se piden unos 8 GB libres para construir jigd, 5 para lo demás (4 al actualizar) y 2 con imágenes ya hechas; `JIGHUB_MIN_LIBRE_GB=0` salta la comprobación. |
| `No hay .env, pero sí datos de una instalación anterior` | Copia el `.env` de esa instalación. Con secretos nuevos la base no se abre. |
| `no sigo: la base de datos no tiene ninguna cuenta` | La base no es la de esta instalación. «jighub no sigue al arrancar», abajo. |
| `no sigo: … la clave … no abre nada` o `no hay clave` | La clave de cifrado no es la de esta instalación. «jighub no sigue al arrancar», abajo. |
| `range of CPUs is from …` | El servidor tiene menos de 2 CPU. |
| `no space left on device`, también al hacer `docker compose exec` | Disco lleno. «Si algo se rompe», en la sección 4. |
| La web da 503 y `docker compose ps -a` enseña `db` en `Exited` | Si el disco se llenó, libera sitio. Después `docker compose up -d`. |
| El navegador no deja crear la passkey | Entras por `http://`, con un certificado no aceptado o por una dirección distinta de `JIGHUB_BASE_URL`. Con una IP no hay passkeys (abajo). |
| `la dirección pública … es una IP y no hay ningún proveedor` | Pon un nombre en `JIGHUB_BASE_URL` o configura GitHub (abajo). |

### jighub no sigue al arrancar

Antes de escribir nada, jighub mira que la base y la clave de cifrado sean las de la instalación. Si no lo son, se detiene sin
cambiar nada y su registro (`docker compose logs jighub`) dice qué ha visto:

- **La base no tiene ninguna cuenta y la carpeta de datos es de una instalación que ya las tenía.** Revisa `JIGHUB_DATABASE_URL`
  y el volumen de PostgreSQL; si la base se perdió, restaura («La base de datos», sección 4). Para empezar una instalación nueva
  a propósito: `docker compose run --rm jighub admin empezar-de-cero --confirmar` y `docker compose up -d`.
- **Hay cosas cifradas y la clave no abre ninguna, o no hay clave.** Repón la `JIGHUB_SECRET_KEY` (o el `secret.key`) de antes.
  Si la estabas cambiando, o restauraste un respaldo anterior a un cambio, pon la de antes en `JIGHUB_SECRET_KEY_ANTERIOR`
  (`docs/ROTAR-CLAVES.md`). Si se perdió para siempre, «Se perdió la clave de cifrado», sección 4.

Las órdenes `jighub admin` que escriben con la clave (`migrar`, `rotar-claves`, `claves renovar`, `crear-dueno`) miran lo mismo.
Con Helm o Coolify, donde no se puede abrir una terminal en un contenedor que no arranca, la orden se corre en una copia del pod o
del servicio con los mismos volúmenes y variables *(sin probar)*; en Kubernetes:
`kubectl debug jighub-0 --copy-to=jighub-orden --same-node --container=jighub -- /usr/local/bin/jighub admin <orden>`,
`kubectl logs jighub-orden -c jighub` y `kubectl delete pod jighub-orden`.

## Con una IP en vez de un nombre

**Recomendado: un nombre**, aunque sea interno (`equipo.local`, o uno de tu DNS), con su certificado: tienes passkeys y no hace
falta nada de fuera. Con `JIGHUB_BASE_URL=https://192.168.1.10` **no hay passkeys** (WebAuthn pide un nombre de dominio):

- Sin GitHub ni SSO, **jighub no arranca**: nadie podría entrar (Google solo cuenta con la IP local, `127.0.0.1`).
  `deploy/instalar.sh` y `deploy/actualizar.sh` lo dicen antes de tocar nada.
- El proveedor que sirve es GitHub (`JIGHUB_GITHUB_CLIENT_ID` y `JIGHUB_GITHUB_CLIENT_SECRET`). Google no admite direcciones IP
  como dirección de retorno, y el SSO se configura desde dentro, así que no sirve para estrenar.
- Con un certificado de tu propia autoridad, repártela a los navegadores y a `jig login --ca`.
- El dueño: `jighub admin crear-dueno <usuario>` y abrir el enlace. `/registro` no sirve.
- Activa la verificación en dos pasos (Ajustes → Entrar y seguridad → Seguridad): es lo que protege el enlace y la confirmación de los cambios
  sensibles sin passkeys.

Los sitios web de los proyectos piden su propio nombre de dominio.

## Cambiar la dirección pública

No hay una orden para esto. Evítalo: cambian las passkeys (hay que registrarlas otra vez), las sesiones, las direcciones de retorno
de SSO y GitHub, y cada equipo tiene que repetir `jig login` y `jig clone`. Si aun así hace falta (**sin ensayar**: pruébalo
antes en una copia), haz un respaldo, cambia `JIGHUB_BASE_URL` y `JIGD_PUBLIC_URL` en `.env` y el nombre en el proxy, y recrea
los servicios con `docker compose up -d`. Después:

1. `jighub` vuelve a decir a `jigd`, en un minuto, la organización de cada proyecto (lleva la dirección dentro): no edites
   `server.json` ni la base. Las excepciones de runners (`runner allow`) van por la dirección y se vuelven a dar.
2. Cada persona entra con un enlace (`docker compose exec jighub /usr/local/bin/jighub admin enlace <usuario>`), registra una
   passkey nueva y borra la vieja.
3. Cambia la dirección de retorno en tu proveedor de SSO y en la aplicación de GitHub o Google.
4. En cada equipo: `jig login https://<nueva>`, `jig clone` otra vez y vuelve a registrar los runners.

## Sitios web de los proyectos

Apagados de fábrica. Cada proyecto puede publicar una carpeta en `https://<proyecto>--<organización>.<dominio de sitios>`.
Antes de encenderlos hace falta:

1. **Un dominio aparte.** Ni el de jighub, ni un subdominio suyo, ni otro con el mismo dominio registrable: sirve páginas
   escritas por cualquiera. jighub no arranca si no lo es.
2. **DNS comodín:** `*.<dominio de sitios>` (A o CNAME) hacia el servidor.
3. **Certificado comodín** de `*.<dominio de sitios>`. Let's Encrypt solo lo da con el reto DNS-01 (un registro TXT que pone
   tu proveedor de DNS); vale también el que te dé tu proveedor o el certificado de origen de Cloudflare si va delante.
4. Para una instalación abierta a cualquiera, pide antes que el dominio entre en la
   [Public Suffix List](https://publicsuffix.org): sin eso un sitio puede poner cookies que reciban los demás.

**Docker Compose (sección 3).** Pon `JIGHUB_SITES_DOMAIN=paginas-ejemplo.net` en `.env`, `docker compose up -d jighub` y
añade al Caddyfile del paso 5:

```
*.paginas-ejemplo.net {
	tls /etc/caddy/sitios/cadena.pem /etc/caddy/sitios/clave.pem
	reverse_proxy 127.0.0.1:8080 {
		header_up X-Real-IP {remote_host}
	}
}
```

Solo eso: a ese dominio no se le publican las rutas de `jigd`.

**Coolify** *(sin probar)*. Añade `JIGHUB_SITES_DOMAIN` a las variables del recurso. En el proxy (Traefik) hace falta un
resolutor de certificados con reto DNS (documentación de Coolify, «Wildcard SSL») y estas etiquetas en el servicio `jighub`,
con tu dominio y el nombre de tu resolutor:

```
traefik.http.routers.sitios.rule=HostRegexp(`^[a-z0-9-]+\.paginas-ejemplo\.net$`)
traefik.http.routers.sitios.entrypoints=https
traefik.http.routers.sitios.tls.certresolver=letsencrypt
traefik.http.routers.sitios.tls.domains[0].main=*.paginas-ejemplo.net
traefik.http.routers.sitios.service=sitios
traefik.http.services.sitios.loadbalancer.server.port=8080
```

**Helm** *(sin probar en un clúster)*. `sites.domain` y `sites.tlsSecret` (un Secret TLS con el comodín, por ejemplo de
cert-manager con un emisor DNS-01). Sin `sites.domain` no cambia nada.

Para apagarlos en Compose, Coolify o Helm: quita la variable (o `sites.domain`) y su bloque del proxy. Si el bloque se
queda, jighub contesta `421` a lo que llegue por ese dominio (paso 5).

## Primer arranque en la nube (`JIGHUB_MODE=cloud`)

Para atender a varias empresas. Los requisitos se comprueban al arrancar y el registro dice cuál falta.
Probado en local: los pasos de abajo, un respaldo y su restauración (la base vuelve a nombre del rol de la
aplicación). Sin probar: Coolify, una base externa y un proxy TLS real delante.

Todo esto va **antes** de que jighub arranque por primera vez: si arranca como `single` con el superusuario, las tablas nacen
suyas y hay que empezar con la base vacía otra vez. Por eso no uses `deploy/instalar.sh` para la nube.

1. **`.env` a mano.** `cp deploy/.env.example .env && chmod 600 .env`; rellena `POSTGRES_PASSWORD`, `S3_SECRET_KEY`,
   `JIGHUB_SECRET_KEY` (`openssl rand -base64 32`), `JIGHUB_METRICS_TOKEN`, `JIGHUB_BASE_URL` (con `https://`) y
   `JIGD_PUBLIC_URL`. Añade `JIGHUB_APP_DB_PASSWORD=` con el resultado de `openssl rand -hex 32` (hexadecimal: va dentro de una
   dirección). Si no tienes la imagen de jigd, constrúyela con `deploy/construir-jigd.sh`.
2. **Base vacía cuyo dueño sea el rol de la aplicación**, sin superusuario ni `BYPASSRLS`:

   ```bash
   docker compose up -d --wait db
   docker compose exec db psql -U jighub -d jighub -c 'CREATE ROLE jighub_app LOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE'
   docker compose exec db psql -U jighub -d jighub            # dentro: \password jighub_app  (la de JIGHUB_APP_DB_PASSWORD)
   docker compose exec db psql -U jighub -d postgres -c 'ALTER DATABASE jighub OWNER TO jighub_app'
   ```

3. **Sobrescribir `JIGHUB_MODE` y `JIGHUB_DATABASE_URL`.** Los dos `docker-compose.yml` del repositorio traen
   `JIGHUB_MODE: single` y el superusuario `jighub`. Con `docker compose`, crea junto a ellos `docker-compose.override.yml`
   (se carga solo, también desde los scripts de `deploy/`):

   ```yaml
   services:
     jighub:
       environment:
         JIGHUB_MODE: cloud
         JIGHUB_DATABASE_URL: postgres://jighub_app:${JIGHUB_APP_DB_PASSWORD}@db:5432/jighub?sslmode=disable
     restaurar:
       environment:
         BACKUP_APP_ROLE: jighub_app
   ```

   En Coolify no hay archivo aparte: antes del primer despliegue cambia esas dos líneas en el compose que pegaste, añade
   `BACKUP_APP_ROLE: jighub_app` al servicio `restaurar` y define `JIGHUB_APP_DB_PASSWORD`. jighub fallará hasta que hagas el
   paso 2 desde la terminal del contenedor `db`; después vuelve a desplegar.
4. `docker compose up -d --build` y, al cabo de unos segundos, `curl -fsS http://127.0.0.1:8080/listo` (con tu `JIGHUB_PORT` si lo
   cambiaste). No uses `--wait`: el contenedor de un solo uso `s3-init` termina y compose lo da por fallo. Si `/listo` no llega,
   `docker compose logs jighub` dice qué requisito falta.

Además:

- **Conexión directa o un agrupador en modo sesión**, nunca en modo transacción (PgBouncer `transaction`, el puerto 6543 de
  Supabase): la organización de cada petición es un ajuste de la sesión y se mezclaría entre peticiones. El arranque no lo detecta.
- **Respaldos y restauración con otro rol.** `pg_dump` con el rol de la aplicación falla por la seguridad por filas forzada. El
  servicio `backup` sigue usando el superusuario `jighub`, que jighub ya no usa; `restaurar` recrea la base a nombre de
  `BACKUP_APP_ROLE` (sin esa variable la aplicación se quedaría sin acceso a sus tablas). Prueba una restauración antes de
  tener clientes.
- **Con una base externa** (Helm, un PostgreSQL gestionado) vale lo mismo: base vacía del rol de la aplicación y respaldos con un
  superusuario o un rol `BYPASSRLS`.

## Cuánto se guardan los registros

`jighub admin retencion` dice y cambia los plazos de la auditoría y del historial de
entregas de webhooks. La auditoría no se borra nunca si no se pide.

## Variables

Los comentarios de las principales están en [`deploy/.env.example`](../deploy/.env.example). Las que cambian el comportamiento (con Docker
Compose, las que `docker-compose.yml` no nombra se añaden con el override de la sección 3, paso 2; puestas solo en `.env` se ignoran):

| Variable | Qué hace |
|---|---|
| `JIGHUB_BASE_URL` | Origen público. Fija el Relying Party de las passkeys y el `iss` de los tokens. |
| `JIGD_PUBLIC_URL` | Lo que ven los clientes de jigd; `audience` de los tokens y `htu` de DPoP. Dentro del compose `http://jigd:7080`. |
| `JIGHUB_SECRET_KEY` | Cifra las claves de firma y las demás credenciales de la base, incluidas las direcciones de los webhooks. Sin ella los respaldos de la base no recuperan los tokens ni esos webhooks. Cómo cambiarla: `docs/ROTAR-CLAVES.md`. |
| `JIGHUB_SECRET_KEY_ANTERIOR` | Solo mientras se cambia la de arriba sin parar: la de antes, que sigue abriendo y verificando. |
| `JIGHUB_SIGNUP` | `invite`, `open` o `closed`. |
| `JIGHUB_SIGNUP_DOMAINS` | si se pone, solo quien demuestre un correo de esos dominios (exactos, separados por comas) abre una cuenta por su cuenta. No toca las invitaciones de la administración, el SSO ni SCIM. |
| `JIGHUB_SMTP_ADDR`, `_USER`, `_PASS`, `_FROM` | Correo saliente (STARTTLS, p. ej. `smtp.ejemplo.com:587`). Necesario para el alta y la recuperación por correo. Prueba la entrega creando una cuenta desde fuera. |
| `JIGHUB_ACCESS_CODES_PER_DAY` | Techo de códigos por correo al día (40 en cloud; una cuarta parte reservada para recuperar). No lo pongas por encima de `JIGHUB_MAIL_DAILY_LIMIT`. |
| `JIGHUB_MAIL_RESERVE` | Envíos del día que los correos de avisos no pueden gastar, para altas, recuperación y seguridad (dos quintos de `JIGHUB_MAIL_DAILY_LIMIT`: 24 de 60). |
| `JIGHUB_IMG_PER_HOST_PER_MINUTE` | Imágenes externas que se descargan por dominio y minuto, con 64 MiB de tope (120 en cloud; 0 en single: sin tope). |
| `JIGHUB_WEBHOOK_PER_HOST_PER_MINUTE` | Entregas de webhooks a un mismo destino por minuto; las demás esperan (60 en cloud; 0: sin tope). |
| `JIGHUB_WEBHOOK_PER_DAY` | Intentos de entrega al día por dueño de organizaciones; lo que pasa queda anotado como fallido y se puede reenviar (2000 en cloud; 0: sin tope). |
| `JIGHUB_MAIL_GROUP_MINUTES` | Ventana que junta varios avisos en un correo y mínimo entre dos a la misma persona (10; 0, sin espera). |
| `JIGHUB_MAX_ACCOUNTS` | Tope de cuentas de persona para las altas (0 o vacío: sin tope). Las suspendidas y las borradas no ocupan plaza. |
| `JIGHUB_SIGNUPS_PER_DAY` | Tope de altas en 24 h para toda la instalación (50 en cloud; 0, sin tope; sin tope en single). Lo que queda se ve en /admin. |
| `JIGHUB_UPDATE_CHECK_URL` | De dónde se pregunta si hay una versión nueva; vacía (por omisión), apagado y sin ninguna petición. Ver «Aviso de versión nueva». |
| `JIGHUB_ALERT_WEBHOOK_URL` | Dirección a la que también se mandan los avisos de la instalación (`POST` con JSON). Suele llevar un token. Ver «Correo cuando algo falla». |
| `JIGHUB_HEARTBEAT_URL` | Dirección de un monitor de latidos que jighub pide cada minuto. Vacía: apagado. Ver «Correo cuando algo falla». |
| `JIGHUB_PROJECT_CREATION` | `all` (por defecto) o `admin`: solo la administración crea proyectos y hace llegar código o corridas a jig. Otro valor no arranca. |
| `JIGHUB_DISK_FULL_FILE` | archivo cuya existencia frena toda escritura menos entrar, borrar y administrar (lo pone y lo quita quien vigile el disco). Vacío: sin freno. |
| `JIGHUB_DIFF_COLOR` | `1` colorea la sintaxis en la vista de cambios (apagado por defecto). |
| `JIGHUB_REGEX` | `1` admite expresiones regulares en la búsqueda de código y en «quién puso o quitó» (apagado por defecto). Encenderlo después de medir la memoria con los límites de la instalación. |
| `JIGHUB_TRAFFIC` | `on` (por defecto) u `off`. Cuenta las visitas a las páginas de cada proyecto (14 días, «Tráfico»): solo cifras, sin IP, navegador, cookies ni cuenta. `off`: no se anota nada. |
| `JIGHUB_PUSH` | `on` activa los avisos en el teléfono (Ajustes → Avisos → Teléfono; apagado por defecto). Salen cifrados por el servicio de avisos del navegador (Google, Mozilla, Apple o Microsoft), así que el servidor necesita salida https a ellos. La clave VAPID sale de `JIGHUB_SECRET_KEY` la primera vez y queda guardada cifrada: cambiar esa clave no obliga a activar otra vez los dispositivos (`docs/ROTAR-CLAVES.md`). No lo enciendas en la misma subida que lo trae: mientras se sustituye, la versión anterior atiende la cola y no conoce el envío. |
| `JIGHUB_FOTO_SUBIDA` | `1` deja subir foto de perfil (apagado por defecto: salen las iniciales). |
| `JIGHUB_ISSUE_IMAGES` | `1` deja pegar, arrastrar o elegir imágenes en la descripción y los comentarios de issues (apagado por defecto). Se guardan en la base de datos y cuentan en el espacio de quien las sube. |
| `JIGHUB_METRICS_TOKEN` | Si existe, `/metrics` exige `Authorization: Bearer`. |
| `COMPOSE_PROJECT_NAME` | Nombre del proyecto de compose (prefijo de contenedores y volúmenes: `jighub_pgdata`…). Por omisión `jighub`; el compose ya no lo fija con `name:`, así que dos instalaciones en la misma máquina solo necesitan otro nombre, otro `.env` y otros puertos. Los scripts de `deploy/` lo exportan con ese valor por omisión; con `docker compose` a mano lo lee de `.env`. En una instalación existente no lo cambies: crearía volúmenes vacíos. (`deploy/coolify/docker-compose.yml` conserva su `name:`: Coolify gestiona el proyecto.) |
| `BACKUP_PATH` | `backups` (volumen) o una ruta absoluta del anfitrión, mejor en otro disco. |
| `OFFSITE_*` | Copia externa de cada respaldo a un S3 (R2, B2…). |
| `JIGHUB_LOG_FORMAT` | `json` en la imagen; `text` en desarrollo. |
| `JIGHUB_DB_MAX_CONNS` | Tope de conexiones del pool a PostgreSQL (24 por omisión, más hasta 4 de la cola; la base admite 100 en total: suma réplicas y herramientas). La cola y los bucles de fondo se recuperan solos si la base se cae. |

`.env` y los secretos nunca entran a jig ni a Git (`.gitignore`). El único archivo de variables versionado es `.env.example`.

### Aviso de versión nueva

Apagado por omisión. Con `JIGHUB_UPDATE_CHECK_URL`, jighub pide esa dirección como mucho una vez al día (también si falla o
se reinicia) y la portada de `/admin`, `jighub admin comprobar` y `diagnostico` dicen si hay una versión posterior a la que
corre. No se manda nada de la instalación: es un `GET` de la dirección tal cual, sin parámetros, cookies ni `User-Agent`, y la
versión propia se compara aquí. El otro lado ve, como cualquier servidor, la IP de salida y la hora.

La dirección es `https://` (o `http://` para un espejo interno), sin usuario, parámetros ni fragmento. Tiene que contestar 200,
sin redirecciones, en menos de 10 s y con menos de 16 KB:

```json
{"version": "1396-r27", "notas": "https://ejemplo.net/jighub/1396-r27"}
```

`version` son números separados por `.`, `-r` o `@` (`1396-r27`, `v1396@27`, `1800`, `1.2.3`), en la misma numeración que
`jighub version`; `notas` es un enlace `https://`. Una compilación `dev` no se compara.

## 4. Respaldos y restauración

**Qué se respalda**, cada día a `BACKUP_HORA` (03:17 UTC por omisión) y en el primer arranque si no hay ninguno, en una carpeta
`jighub-<UTC>` autónoma con `MANIFEST.sha256`:

| Archivo | Contenido | Cómo |
|---|---|---|
| `jighub.pgdump` | la base de PostgreSQL (cuentas, passkeys, claves de firma cifradas, índice, conversación…) | `pg_dump --format=directory --compress=zstd:3`: un archivo por tabla, y el de una tabla que no cambió es un enlace duro; comprobado con `pg_restore --list` |
| `jigd/jig-backup-…` | el almacén de jigd: todos los proyectos con su historia | `jig backup` (consistente **sin parar jigd**; verifica cada blob por hash BLAKE3) |
| `jighub-data.tar.gz` | datos de jighub (menos la caché de árboles, que se reconstruye) | `tar` |
| `jighub-archivos/` | versiones publicadas, paquetes y archivos de las ejecuciones | archivo a archivo; lo que no cambió es un enlace duro |
| `s3/` | los archivos del S3 local | `rclone sync` |

Se conservan `BACKUP_KEEP` (14) en el servidor; las copias externas no se podan, así que las viejas se quitan a mano o con una regla del bucket. Con `OFFSITE_ENDPOINT`/`OFFSITE_BUCKET`/`OFFSITE_ACCESS_KEY`/`OFFSITE_SECRET_KEY` cada respaldo se copia además a un
S3 externo (**recomendado: un bucket en otro proveedor**, como Cloudflare R2 o Backblaze B2; un respaldo en el mismo disco no protege del disco). Con `BACKUP_HEARTBEAT_URL`
(healthchecks.io o similar) te enteras si dejan de hacerse.

Un proyecto que jig no puede copiar (un contenido dañado, un archivo que falta) no deja sin respaldo a los demás: el respaldo se hace, ese
proyecto va como estaba en la copia anterior y `INFO.txt` lo nombra. No se anota como bueno, así que jighub avisa hasta que se arregle, y
la poda no se lleva lo último bueno de ese proyecto. `jighubd --check` dice qué tiene.

**Fuera de los respaldos, y debes guardarlo tú:** `.env` (sobre todo `JIGHUB_SECRET_KEY`, `POSTGRES_PASSWORD`, `S3_SECRET_KEY`). Sin esa
`JIGHUB_SECRET_KEY` los webhooks de un respaldo no se recuperan (su dirección va cifrada con ella). Los respaldos
contienen datos sensibles (la base y el almacén de código): trátalos como secretos.

```bash
deploy/respaldar.sh            # respaldo ahora
deploy/respaldar.sh list       # los que hay
```

**Restaurar borra lo actual:** la base se elimina y se crea de nuevo, y los datos de jighub y los archivos de S3 se pisan; solo el
almacén de jigd queda aparte. Si lo de ahora te importa, haz antes `deploy/respaldar.sh`. Nombra siempre el respaldo: `latest` es el
más nuevo que tenga usuarios (salta los de una instalación vacía), y puede ser ese que acabas de hacer.

**Siempre pide confirmación.** Antes de parar o tocar nada dice qué se pierde y desde qué hora (la del nombre del respaldo, en UTC) y
espera que escribas `perder desde AAAA-MM-DD HH:MM`; con otra cosa, o sin respuesta, no cambia nada.

```bash
deploy/respaldar.sh list
deploy/restaurar.sh jighub-20261221T031700Z      # --solo db|jigd|datos|s3 para una parte
```

**Proyectos borrados después del respaldo.** Antes de pedir la frase se enseñan los que volverían. Quedan cerrados (nadie los
ve) hasta que quien administra decide en **Administración → Borrados restaurados**: borrarlos o salvar uno. Para recuperar uno ya
al restaurar: `--salvar <identificador> --por <tu usuario>` (igual con `restore.sh` en Coolify y Helm).

**La clave va con el respaldo.** jighub no arranca sobre una base restaurada que su clave no abre. Para un respaldo de antes de
cambiar la clave de cifrado, pon además la de entonces en `JIGHUB_SECRET_KEY_ANTERIOR` y después corre
`jighub admin rotar-secreto` (`docs/ROTAR-CLAVES.md`).

Con un nombre mal escrito, un respaldo que no pasa su verificación, sin las imágenes, sin sitio para otra copia del almacén de
jigd o sin confirmar, no para nada. Si algo falla después, `jighub` y `jigd` se quedan parados: si fue la verificación del
respaldo (no se tocó nada), `docker compose up -d`; si ya había empezado a restaurar, corrige la causa y repite la orden antes de
arrancar nada.

Para jighub y jigd y el programador, verifica `MANIFEST.sha256` (si algo no cuadra, no toca nada), **recrea** la base y la restaura
(`pg_restore --clean` no sirve con las tablas particionadas), mueve el hogar de jigd a `home.previo-<fecha>` y lo restaura con `jig restore`
(que vuelve a verificar cada blob y exige la misma punta que anotó el respaldo), repone los datos y el S3, y arranca todo de nuevo.
El hogar anterior de jigd queda con el sufijo `.previo-…` hasta que lo quites tú.

**En un servidor nuevo:** copia la carpeta de jighub, `.env` y `docker-compose.override.yml`; consigue
las imágenes (`JIG_SRC=… deploy/construir-jigd.sh` y `docker compose build jighub backup`, o las ya hechas); **no corras `instalar.sh`**
(no hace falta: `restaurar.sh` levanta lo que necesita); deja la carpeta del respaldo en `BACKUP_PATH` y corre `deploy/restaurar.sh` con su
nombre. El proxy y su certificado no van en el respaldo: ponlos como en la sección 3, paso 5. Para traer la copia del S3 externo:

```bash
docker compose run --rm --no-deps -e R=jighub-20261221T031700Z --entrypoint sh backup -c '
  export RCLONE_CONFIG_OFFSITE_TYPE=s3 RCLONE_CONFIG_OFFSITE_PROVIDER=Other RCLONE_CONFIG_OFFSITE_ENDPOINT="$OFFSITE_ENDPOINT" \
    RCLONE_CONFIG_OFFSITE_ACCESS_KEY_ID="$OFFSITE_ACCESS_KEY" RCLONE_CONFIG_OFFSITE_SECRET_ACCESS_KEY="$OFFSITE_SECRET_KEY"
  rclone copy "offsite:$OFFSITE_BUCKET/$R" "/backups/$R"'
```

Para ver qué respaldos hay fuera, cambia la última línea por `rclone lsf "offsite:$OFFSITE_BUCKET"`.

**Probado de punta a punta en local:** `instalar.sh` desde cero; dueño (sembrado en la base: la passkey necesita un navegador) y
proyecto `demo` servido por jigd; archivo de prueba en S3; `respaldar.sh`; `docker compose down -v` (se pierden todos los
volúmenes salvo `BACKUP_PATH` en el anfitrión); `restaurar.sh latest` sobre un servidor vacío. Resultado: la misma clave de firma
en `/.well-known/jwks.json`, el mismo usuario, el proyecto `demo` en `@1` con su README servido por la web, el archivo S3
recuperado y `/listo` en 200.

### Si algo se rompe

Primero `df -h`, `docker compose ps -a` y `jighub admin comprobar` (sección 3, paso 7). Las órdenes, en la carpeta de la
instalación.

#### Disco lleno

Con el disco lleno, `docker compose exec` contesta `no space left on device` (así que `admin comprobar` no sirve todavía),
PostgreSQL puede pararse (`/salud` dice `"db":"caída"` y la web da 503) y, si Docker intenta levantarlo sin sitio, **no vuelve a
intentarlo**. Reiniciar no libera sitio.

Dónde se ve antes de eso: `/salud` y `/listo` traen `"disco"` (`ok`, `casi lleno` desde el 80 %, `lleno` desde el 95 %) con
`que_hacer`, sin cambiar de código, y lo mismo sale en `/admin` y en los avisos. Mide el disco de `JIGHUB_DATA`. El de PostgreSQL
o el de jigd, si son otros, no se ven desde jighub: solo se dice `lleno` cuando PostgreSQL contesta que no le queda disco, así que
vigílalos aparte.

1. Libera sitio: `docker builder prune`, `docker image prune`, respaldos viejos de `BACKUP_PATH` (deja al menos uno bueno fuera
   del servidor) o amplía el disco.
2. `docker compose up -d`. Liberar sitio no basta: esto levanta lo que quedó parado.
3. Comprueba con `curl -fsS http://127.0.0.1:8080/salud` y `admin comprobar`.

No hace falta restaurar nada si la base arranca.

#### La base de datos

- **Parada:** `docker compose up -d db` y, si no se queda en pie, `docker compose logs db`. jighub vuelve solo.
- **Perdida o dañada** (no arranca, o el volumen se borró): con una base vacía y la carpeta de datos de antes, jighub no arranca
  («jighub no sigue al arrancar», sección 3). Elige el respaldo
  con `deploy/respaldar.sh list` y restaura con `deploy/restaurar.sh <nombre>`. Si el volumen está dañado y PostgreSQL no
  arranca, quítalo antes, **solo con un respaldo comprobado**: `docker compose down && docker volume rm jighub_pgdata`.

Lo escrito después del respaldo se pierde, también los `jig login` hechos desde entonces: en esas máquinas se repite.

#### Se perdió el `.env`

- **Tienes copia:** ponla en la carpeta y `docker compose up -d`.
- **No hay copia, pero los contenedores siguen** (`docker compose down` no se ha corrido; vale aunque estén parados): los valores
  están en ellos. Esto rehace el `.env` sin sacarlos por pantalla; después añade a mano lo demás que habías cambiado (correo,
  `OFFSITE_*`, puertos) y corre `docker compose up -d`:

  ```bash
  cp deploy/.env.example .env && chmod 600 .env
  sacar() { docker inspect "jighub-$1-1" --format '{{range .Config.Env}}{{println .}}{{end}}' | grep "^$2="; }
  {
    sacar db POSTGRES_PASSWORD
    sacar s3 RUSTFS_SECRET_KEY | sed 's/^RUSTFS_/S3_/'
    for v in SECRET_KEY METRICS_TOKEN BASE_URL ORG_SLUG ORG_NAME ORG_VISIBILITY; do sacar jighub "JIGHUB_$v"; done
    sacar jighub JIGHUB_JIGD_PUBLIC_URL | sed 's/^JIGHUB_//'
    echo "BACKUP_PATH=$(docker inspect jighub-backup-1 --format '{{range .Mounts}}{{if eq .Destination "/backups"}}{{if eq .Type "bind"}}{{.Source}}{{else}}backups{{end}}{{end}}{{end}}')"
  } >> .env
  ```

  (`jighub-` es el `COMPOSE_PROJECT_NAME`.)
- **No hay copia ni contenedores, pero sí los volúmenes:** se pueden poner secretos nuevos, y se pierde lo que dice el apartado
  siguiente. Crea el `.env` como en la sección 3, paso 2, con los mismos `JIGHUB_BASE_URL`, organización y `BACKUP_PATH` (no
  corras `instalar.sh`), y dale a la base la contraseña nueva:

  ```bash
  docker compose up -d --wait db
  printf "ALTER ROLE jighub PASSWORD '%s';\n" "$(grep '^POSTGRES_PASSWORD=' .env | tail -1 | cut -d= -f2-)" |
    docker compose exec -T db psql -U jighub -d jighub
  docker compose up -d
  ```

  Sigue con «Se perdió la clave de cifrado».

#### Se perdió la clave de cifrado

La `JIGHUB_SECRET_KEY` no va en los respaldos: restaurar uno no la devuelve. Con otra clave jighub no arranca; si solo se
escribió mal, vuelve a poner la buena. Si se perdió para siempre se puede seguir con una nueva (cuentas, passkeys, proyectos,
código e issues siguen), pero lo que estaba cifrado con la anterior no se recupera: direcciones y secretos de webhooks, segundo
paso con códigos (TOTP), secretos de SSO, tokens de espejos e importaciones, secretos de tareas y envío de la auditoría.

1. Con la clave nueva ya en `.env`: `docker compose run --rm jighub admin clave-perdida --confirmar`. Cambia las claves de firma
   (las de antes dejan de publicarse) y renueva las derivadas guardadas; con una clave que sí abre lo guardado no hace nada.
2. `docker compose up -d`.
3. Borra y vuelve a crear los webhooks y lo demás que estuviera configurado; a quien usaba códigos,
   `docker compose exec jighub /usr/local/bin/jighub admin dos-pasos-quitar <usuario>`.

### Espacio de los respaldos *(sin ensayar)*

En Compose, Coolify y Helm (`deploy/backup/backup.sh`):

- Lo que no cambió desde el respaldo anterior se guarda una sola vez, como enlace duro: blobs de `jigd`, versiones publicadas
  y paquetes (`jighub-archivos/`, fuera del `tar`), S3 y cualquier archivo idéntico. `jig backup` corre proyecto a proyecto y
  cada uno se enlaza antes del siguiente (con `python3` se juntan en una carpeta `jig-backup` como la de siempre). Cada
  respaldo sigue entero: se restaura, se copia o se borra solo, y tiene su `MANIFEST.sha256`.
- **Un enlace duro no protege de un archivo dañado en el disco:** las copias locales comparten ese mismo bloque. Lo detectan
  la restauración de prueba semanal (comprueba todas las sumas del último) y el respaldo siguiente, que compara byte a byte
  con lo recién leído y no enlaza lo que no coincide. Lo que sí protege es una copia en otra máquina (`OFFSITE_*`).
- Antes de copiar se calcula lo que ocupará de más: lo que creció el origen, lo de la última copia que no se comparte y un
  10 %, y el proyecto de `jigd` mayor. Sin copia anterior, el origen entero. Se copia siempre que quepa dejando libre un 15 %
  del disco (`BACKUP_MIN_FREE_PCT`).
- Tras `jig gc --repack` los paquetes de blobs son nuevos y el respaldo siguiente no los comparte: ocupa como uno entero.
- Solo si no cabe se borran antes las más viejas, sin bajar de 2 buenas. Si ni así cabe no se borra nada ni se copia.
- Con la nueva completa se ajusta cuántas quedan: hasta `BACKUP_KEEP`, y menos (nunca de 2) si pasan del 35 % del disco
  (`BACKUP_MAX_PCT`, orientativo).
- Si al ritmo de un día normal quedan menos de 14 días de sitio para dos copias y la siguiente, avisa: «quedan N días de
  sitio para respaldos» (archivo `aviso_sitio` junto a la marca del último respaldo). Ese ritmo es la mediana de las dos
  últimas semanas y pide 3 días de historia: un salto de una sola vez no cuenta. Aparte, avisa si casi no caben dos copias
  y la siguiente.
- Las copias a medias se borran al fallar. `/salud` dice `"respaldo": "ok"` o `"atrasado"` (más de 26 horas).

En Compose las dos variables se ponen en el `.env`; en Helm son `backup.minFreePct` y `backup.maxPct`.

### Verlos y pedir uno desde la web

`/admin/respaldos` (solo quien administra la instalación) enseña el último respaldo completo, cuánto ocupa, si se comprobó (al
terminar se releen sus archivos contra `MANIFEST.sha256`) y los problemas: último intento fallido o sin terminar, copia externa
fallida, poco sitio y la restauración de prueba. «Pedir uno ahora» no ejecuta nada en jighub: escribe el
archivo `JIGHUB_BACKUP_REQUEST_FILE` (queda en la auditoría) y lo recoge el proceso de respaldo, que solo mira su fecha.

| Despliegue | Quién recoge el pedido |
|---|---|
| Compose y Coolify | el contenedor `backup`, que mira cada minuto (`BACKUP_POLL`) |
| Helm | el CronJob `<release>-backup-pedido`, que mira cada 5 minutos |

Los datos salen de `JIGHUB_BACKUP_STATUS_DIR`. Un respaldo hecho antes de esta versión sale sin tamaño ni comprobación.

### Correo cuando algo falla

Sin Prometheus, jighub escribe a quien administra la instalación (hasta tres direcciones) cuando:

- la base de datos o jigd llevan 5 minutos sin responder;
- la cola de trabajos lleva 5 minutos parada o con trabajos esperando más de 30;
- la cola descartó trabajos en las últimas 24 horas (sin contar entregas de webhooks);
- el último respaldo completo tiene más de 26 horas, o no consta ninguno pasadas 26 horas;
- el último intento de respaldo, la última restauración de prueba o la última copia fuera de la máquina no terminó bien;
- el respaldo dice que se le acaba el sitio;
- el disco de `JIGHUB_DATA` está al 80 % (con `JIGHUB_STORAGE_TOTAL_MB` avisa en su lugar el reparto del espacio, una vez y con
  aviso en «Avisos», junto con el tope de la instalación y el máximo de proyectos);
- queda menos del 5 % de la memoria del servidor durante 10 minutos (solo Linux);
- al certificado de `JIGHUB_BASE_URL`, al de jigd (`JIGHUB_JIGD_PUBLIC_URL`, si es https) o al comodín de los sitios le quedan
  menos de 14 días, venció o no es de ese nombre;
- los últimos 3 envíos de correo o más han fallado durante 10 minutos.

Sale por problema y, mientras siga igual, una vez por semana. Cuando se arregla llega otro que dice que vuelve a estar bien
(menos para el correo saliente y los trabajos descartados). Con PostgreSQL caído, el correo va a las direcciones que jighub
tenía leídas. Si se arregla y vuelve, avisa de nuevo pasado un día desde el
último aviso (una hora para jigd y la cola). No lleva datos de personas. Sin correo
configurado no sale ningún correo, y con `JIGHUB_ALERT_EMAIL` puesto jighub tampoco los manda: se los deja a un vigilante externo.
Los respaldos solo se miran con `JIGHUB_BACKUP_STATUS_DIR`.

**Por webhook.** Con `JIGHUB_ALERT_WEBHOOK_URL`, cada aviso sale además como un `POST` con JSON (`text`, que entienden Slack y
Mattermost; `title` y `key`). Sirve sobre todo para enterarse cuando lo que falla es el correo, o la base de datos (sin ella
no hay correo). Se prueba con `jighub admin comprobar --webhook`. La dirección suele llevar un token: trátala como un secreto.

**Lo mismo, a la vista.** La portada de `/admin`, «Comprobaciones», enseña cada una al momento y por dónde llegan los avisos;
también `jh instalacion salud`, la herramienta MCP `instance_health` y `GET /api/v1/instance/health`.

**Elegir qué avisa.** `jighub admin alertas` (o `jh instalacion alertas`) quita el correo o el webhook de una comprobación,
elige quién de la administración la recibe o la silencia un tiempo. El vigilante respeta el silencio y el correo apagado.

jighub no puede avisar de que él mismo está caído: eso se vigila desde fuera (`/salud`). Sin
otra máquina, `JIGHUB_HEARTBEAT_URL` sirve con un monitor de latidos (healthchecks.io y parecidos): jighub la pide cada
minuto mientras la base responde y, si deja de llegar, avisa el monitor. Configura allí un margen de al menos 5 minutos
(una actualización puede saltarse alguno). También es un secreto.

### Probar que un respaldo sirve

`deploy/probar-restauracion.sh [latest|jighub-…]` restaura la base en una temporal y el hogar de jigd en una carpeta temporal,
dice SI o NO por cada parte y lo borra, sin parar nada. Necesita sitio para otra copia de ambos. Conviene una vez al mes.

Además se prueba sola la copia más nueva una vez por semana (y cada día mientras falle); el resultado sale en
`/admin/respaldos` y un fallo se avisa. Con Compose y Coolify la hace el
contenedor `backup` tras el respaldo diario (`BACKUP_ENSAYO_DIAS`, 7; 0 la apaga); con Helm, el CronJob del respaldo
(`backup.restoreTestDays`), que necesita un usuario de PostgreSQL con `CREATEDB`. Sin sitio o sin ese permiso no prueba nada y
lo dice en el registro del respaldo. *(La automática de los contenedores está sin ensayar.)*

### Restaurar en Coolify *(sin probar)*

La plantilla incluye un contenedor ocioso `restaurar` con los volúmenes en escritura. Para recuperar: para `jighub` y `jigd` (terminal del
VPS: `docker stop`), abre la terminal del contenedor `restaurar` en Coolify y corre `restore.sh /backups/jighub-<UTC>` (la ruta
entera: el nombre suelto no lo encuentra). Dice qué se pierde y desde qué hora y pide escribir `perder desde AAAA-MM-DD HH:MM`;
después reinicia el recurso.
Si el VPS se perdió entero: instala Coolify en uno nuevo, crea el recurso con las **mismas** variables (sobre todo `JIGHUB_SECRET_KEY`), trae el
respaldo del S3 externo desde la terminal del contenedor `backup` (es el que tiene las `OFFSITE_*`), con las órdenes `export` y
`rclone` de «En un servidor nuevo», y restaura igual, nombrando el respaldo que trajiste (`latest` salta el respaldo vacío que el
servidor nuevo hizo al arrancar, pero toma el más nuevo de los que haya).

### Restaurar con Helm *(sin probar)*

Con `backup.enabled`, el chart para todo y pone un pod para restaurar (`restore.enabled`):

```bash
helm upgrade jighub deploy/helm/jighub --reuse-values --set restore.enabled=true   # jighub y jigd a 0, respaldo suspendido
kubectl wait --for=delete pod/jighub-0 --timeout=3m
kubectl wait --for=condition=Ready pod/jighub-restaurar --timeout=3m
kubectl exec -it jighub-restaurar -- restore.sh /backups/jighub-<UTC>
helm upgrade jighub deploy/helm/jighub --reuse-values --set restore.enabled=false  # todo vuelve
```

`restore.sh` dice qué se pierde y desde qué hora y pide escribirlo; sin `-it` no puede leer la respuesta y no cambia nada. El
usuario de `backup.database` tiene que poder borrar y crear la base (`CREATEDB` y ser su dueño). Para traer antes una copia del
S3 externo, en ese mismo pod valen las órdenes `export` y `rclone` de «En un servidor nuevo». Los PVC y el Secret:
`deploy/helm/jighub/README.md`, «Respaldos».

## 5. Operación

La instalación se administra en `/admin`, con `jighub admin` en el servidor, con `jh instalacion`, por la API y por MCP.

- **Sondas.** `GET /salud`: estado con detalle (`{"db":"ok","jigd":"ok","disco":"ok",…}`; 503 si caen la base o jigd, nunca solo por el disco); es lo que usa el `HEALTHCHECK` de la imagen
  (`jighub healthcheck`, sin curl ni shell dentro). `GET /listo`: preparación para un balanceador (`{"listo":true}` o 503 con qué falla). `GET /salud/vivo`: 200 mientras el proceso atiende, sin mirar nada más; para una sonda que reinicie.
  jigd tiene `jig health` (código 0 sano, 1 atención, 2 crítico) y su propio `HEALTHCHECK`.
- **Migraciones.** Al arrancar, jighub aplica las migraciones pendientes de goose (permitiendo fuera de orden, porque varias sesiones
  añaden migraciones a la vez) y después las de River, un proceso a la vez. Solo avanzan. Qué pide actualizar sin cortes y cómo se
  comprueba antes: `docs/ACTUALIZAR.md` «Actualizar sin cortes».
- **Métricas.** `GET /metrics` (texto de Prometheus, sin dependencias): `jighub_build_info`, `jighub_uptime_seconds`, `jighub_http_requests_total{method,code}`,
  `jighub_http_request_duration_seconds` (histograma), `jighub_http_in_flight`, `jighub_db_pool_*`, `jighub_db_queue_connections` (las de la cola, aparte) y `jighub_jigd_up`. Con `JIGHUB_METRICS_TOKEN`
  exige `Authorization: Bearer`; sin él solo responde a redes privadas y sin cabeceras de proxy (nunca se publica por accidente detrás de Traefik).
  ```yaml
  scrape_configs:
    - job_name: jighub
      scheme: https
      authorization: { type: Bearer, credentials: "<JIGHUB_METRICS_TOKEN>" }
      static_configs: [{ targets: ["jighub.empresa.com"] }]
  ```
  Además: latencia de cada llamada a jigd por operación (`jighub_jigd_call_duration_seconds{op}`) y sus errores por tipo, estado de la cola River por
  cola (`jighub_river_jobs{queue,state}`, descartados y edad del trabajo más viejo), consultas SQL lentas, sesiones activas y la hora del último
  respaldo (`jighub_backup_last_success_timestamp_seconds`, que jighub lee de un volumen de solo lectura que escribe el contenedor `backup`).
- **Alertas y panel.** `deploy/observabilidad/` trae `jighub.rules.yml` (reglas de Prometheus: jighub o jigd caídos, 5xx, latencia, cola, respaldo de más de
  36 h, pool de base de datos), `grafana-jighub.json` y un `prometheus.yml` de ejemplo con el token. En el compose, `docker compose --profile observabilidad up -d`
  levanta Prometheus (127.0.0.1:9090), Grafana (127.0.0.1:3000) y Alertmanager (127.0.0.1:9093, correo y webhook por `ALERTMANAGER_*` en `.env`) ya configurados; no arrancan por defecto.
- **Identificador de petición.** Toda respuesta lleva `X-Request-Id` (se respeta el entrante si es válido); aparece como `request_id` en el registro JSON y viaja a jigd.
- **Logs.** JSON, una línea por evento, en la salida estándar (`docker compose logs jighub`); rotación de Docker a 10 MB × 5 archivos por servicio.
  jigd escribe `jigd.out`/`jigd.err` dentro de su hogar y un `access.log` de auditoría de accesos de red.
- **Límites.** Memoria, CPU y procesos por servicio en el compose (tabla de arriba); ajusta según la carga.
  El mínimo de memoria admitido para `jighub` es 768 MB; con menos, `jighub serve` lo avisa al arrancar. Las memorias, los
  cuerpos en recepción, los procesos que pintan y los trabajos pesados se calculan de ese límite y no pasan del 75 % de él
  (`internal/tope/reparto.go`): 768 MB dan un pintor y 896, dos (para eso las memorias ceden sitio).
- **Actualizar.** `deploy/actualizar.sh`: respaldo previo, guarda las imágenes en marcha, imágenes nuevas (`localhost/…` se construyen aquí; las de un registro se bajan),
  recrea los contenedores (los volúmenes no se tocan) y espera `/listo`. Pasos y marcha atrás: `docs/ACTUALIZAR.md`, «Con Docker Compose».
- **Imágenes de terceros.** Van fijadas por digest (`nombre:etiqueta@sha256:…`), así que sus parches no llegan solos: antes de
  cada release, `bash deploy/fijar-imagenes.sh`, revisar el cambio y probarlo. Para subir de versión, cambiar la etiqueta y volver
  a correrlo. Si `.env` define `S3_IMAGE` u otra `*_IMAGE`, manda el `.env`: actualízalo también ahí.
- **Rotar claves de firma.** `docker compose exec jighub /usr/local/bin/jighub admin rotar-claves`. La nueva se publica al momento
  y se firma con ella 10 minutos después, cuando jigd ya la leyó; la anterior sigue publicada 24 horas. No corta sesiones ni a jigd
  (la rotación automática de cada 30 días hace lo mismo). Si la clave se filtró: `rotar-claves --ya` (la nueva firma al momento y
  las demás dejan de publicarse; durante el minuto que jigd tarda en releer rechaza lo firmado con la nueva).
- **Cambiar `JIGHUB_SECRET_KEY`** (si se filtró, o al irse quien la tenía). Sin parar: la nueva en `JIGHUB_SECRET_KEY`, la de
  antes en `JIGHUB_SECRET_KEY_ANTERIOR`, reiniciar, `jighub admin rotar-secreto` y quitar la anterior. Los pasos, lo que se nota y las demás claves: `docs/ROTAR-CLAVES.md`.
- **Topes para toda la instalación.** `jighub admin topes` enseña y cambia la visibilidad máxima, el modo privado (nada se ve
  sin cuenta) y los días que puede durar un token; ninguna organización los salta. Es el único sitio donde se aflojan: por la
  API, `jh` y MCP solo se endurecen. Con una visibilidad máxima (aunque no esté el modo privado) las páginas de persona y de
  organización piden sesión o token.
- **Solo lectura para trabajar en ella.** `jighub admin mantenimiento activar "Volvemos a las 9"` deja ver todo y entrar, y
  responde 503 con ese aviso a lo que escribiría (web, API, MCP, SCIM, avisos entrantes). `mantenimiento quitar` lo deshace; sin
  argumentos dice cómo está. Mientras dura, el token hacia jigd no lleva `land`, así que jig tampoco escribe. No para los
  trabajos de fondo ni lo que los ejecutores hablan directamente con jigd. También con `jh instalacion mantenimiento`, MCP y
  `/api/v1/instance/maintenance`.
- **Avisar a todos.** En `/admin/aviso` se escribe un aviso con inicio y fin, que se ve arriba de todas las páginas (también sin
  entrar) y cada navegador puede cerrar. Desde el servidor, `jighub admin aviso poner [--horas 24] "El viernes habrá obras"` lo
  publica desde ese momento y `aviso quitar` lo retira. También con `jh instalacion aviso`, MCP y
  `/api/v1/instance/announcement`. El del mantenimiento es aparte y no se puede cerrar.
- **Revisar quién puede entrar.** `jighub admin cuentas` lista cada cuenta con su segundo paso, passkeys, sesiones, tokens y la
  última actividad; `--administran`, `--sin-segundo-paso` y `--sin-actividad 90` la acotan.
- **Importaciones que dejan algo en jig.** `jighub admin importaciones` enseña los proyectos que una importación sin terminar dejó
  en jig y por qué jighub no los borró; `importaciones olvidar <identificador>` quita el apunte (y su plaza de la cuota) cuando ya
  se miró. No borra nada de jig.
- **Pedir ayuda (informe de soporte).** `jighub admin diagnostico > diagnostico.txt` junta versión, ajustes, comprobaciones,
  tamaño y colas, sin secretos, correos ni nombres de personas o proyectos (de los ajustes que no son números o interruptores
  solo dice si están puestos; de los trabajos descartados, sin el texto del error). El mismo informe se lee y se descarga en
  `/admin` («Informe de soporte»), sale con `jh instalacion soporte`, con la herramienta MCP `instance_support_report` y con
  `GET /api/v1/instance/support`. Léelo antes de mandarlo: lleva la dirección de la instalación y de los servidores que usa.
- **¿Está todo?** Tras restaurar un respaldo, mudar la instalación o un fallo de disco, `jighub admin integridad` comprueba
  que jig tenga el repositorio de cada proyecto y que estén en la carpeta de datos, con su tamaño, los adjuntos y descargas
  de las versiones y los archivos de paquetes que dice la base; `--sumas` lee además cada archivo y compara su SHA-256. Avisa
  también de lo que sobra: archivos de `releases/` y `packages/` de hace más de una hora que ninguna fila nombra y proyectos de
  jig que jighub no conoce. Solo lee, y termina con error si falta algo (lo que sobra no es un error). Sin nombres, también en `/admin`, `jh instalacion integridad`, la herramienta MCP
  `instance_integrity` y `GET /api/v1/instance/integrity` (ahí sin sumas y con 40 s de plazo). En una instalación grande,
  `jh instalacion integridad --fondo` la arranca sin esperar (hasta dos horas) y `--ultima` enseña el resultado.
  Que lo guardado en los repositorios siga sano lo dice `jighubd --home <hogar> --check [proyecto…]`: relee cada contenido,
  paquete, manifiesto y registro contra su huella y mira que no falte nada de lo que la historia nombra, sin cambiar nada y
  con el servidor en marcha; sale con 1 si hay daño o falta algo y con 2 si algo no se pudo comprobar.
- **Trabajos de fondo que se rindieron.** `jighub admin colas` cuenta lo pendiente y lo descartado por cola y enseña los últimos
  errores (sin direcciones de correo). `jighub admin colas reintentar <número>…` o `colas reintentar --tipo <tipo>` los vuelve a
  poner en la cola.
- **Cerrar accesos tras un incidente.** `jighub admin cerrar-sesiones <usuario>` cierra las sesiones web de esa cuenta y de los
  agentes a su cargo; `--todas`, las de todo el mundo. Con `--con-tokens` revoca además tokens de la API y aplicaciones y
  terminales autorizados, y las autorizaciones de los ejecutores (hay que volver a entrar en ellos). Nadie pierde su forma de
  entrar. No toca claves de despliegue, SCIM ni webhooks.
  En compose: `docker compose exec jighub /usr/local/bin/jighub admin cerrar-sesiones --todas --con-tokens`.
- **Apagar limpio.** `docker compose stop` (jigd tiene 30 s y jighub 20 s de gracia).
- **Disco lleno.** En contenedores jighub sigue aceptando escrituras con el disco lleno salvo que algo cree el archivo de
  `JIGHUB_DISK_FULL_FILE`. Pon en `.env` (en Coolify, en sus variables; en Helm, en `jighubEnv`) una ruta que jighub vea
  dentro de su contenedor, por ejemplo `/data/disco-lleno` (volumen `jighub-data`), y haz que tu monitorización del disco
  (`deploy/observabilidad`) cree y borre ese archivo. jigd sí frena las subidas directas (con jig 309 o más): su arranque
  marca su volumen desde el 80 % (`JIGD_DISK_FULL_FILE`; `off` lo apaga; en Helm, `jigdDiskFullFile`). Si ya se llenó: «Si algo
  se rompe», en la sección 4.
- **Topes de lo que se sube directo a jig** (con jig 309 o más). `JIGD_HISTORY_PENDING_MB` (2048): lo que una cuenta puede tener
  a medio subir entre todos sus proyectos. `JIGD_STAGING_SLACK_MB` (512).
- **Búsqueda de código.** La contesta jighubd: indexa el tronco principal de cada proyecto en `code-index/`, dentro de su
  hogar, y atiende `code_search` a quien puede leer el proyecto. El servidor tiene que correr jighubd y jighub hablarle por red
  (`JIGHUB_JIGD_URL`): con el `jigd` de jig, o por el socket (`JIGHUB_JIGD_SOCKET`), no hay búsqueda en el código, y lo dicen
  el registro al arrancar y la salud de la instalación. Compose, Coolify y Helm ya van por red. Para pasar del socket a la red
  con los dos en la misma máquina:

  1. Que el motor sea `jighubd` y añade a su `jigd.toml` (`iss` es `JIGHUB_BASE_URL` sin barra final; `jwks` admite `https://`
     o `file://` con una copia de las claves, que hay que refrescar cuando cambian):

     ```toml
     [net]
     listen_http = "127.0.0.1:7080"
     public_url = "http://127.0.0.1:7080"

     [auth.issuers.jighub]
     iss = "https://jighub.ejemplo.com"
     audience = "http://127.0.0.1:7080"
     jwks = "https://jighub.ejemplo.com/.well-known/jwks.json"
     algs = ["Ed25519"]
     dpop = "required"
     typ = ["at+jwt"]
     max_lifetime_s = 300
     require_client_id = true
     ```

  2. En jighub quita `JIGHUB_JIGD_SOCKET` y pon `JIGHUB_JIGD_URL=http://127.0.0.1:7080` y
     `JIGHUB_JIGD_AUDIENCE=http://127.0.0.1:7080`.
  3. Reinicia jighubd y después jighub. `jighub admin comprobar` y la salud de la instalación dicen si quedó bien.

  Los topes por cuenta que conviene añadir en una instalación con gente son los que escribe `deploy/jigd/entrypoint.sh`.

### git en un usuario aislado

El `git` del envío y de las migraciones toca contenido ajeno. Con `JIGHUB_GIT_SOCKET`, jighub no lo corre él: lo pide por ese
socket Unix a `jighub git-runner`, que atiende una conexión que recibe en la entrada estándar (activación por socket de systemd,
una instancia por conexión), corre como otro usuario sin la base ni la configuración de jighub y solo trabaja en la carpeta de
`JIGHUB_GIT_ROOT`; `JIGHUB_GIT_MAX_MB` limita lo que ocupa. `jighub git-probar` comprueba el aislamiento.

Las formas de instalar de este repositorio no traen ese servicio. Sin el socket, una instalación de empresa corre `git` ella
misma, y con `JIGHUB_MODE=cloud` el envío a un git externo queda apagado.

`JIGHUB_GIT_PUSH_MIRROR` (enviar el tronco a un git externo), apagado por omisión en la nube y encendido en una empresa, y
`JIGHUB_MIGRATE` (`/migrar`), encendido salvo `off`. En la nube un valor mal escrito cuenta como `off`; en una empresa jighub
no arranca. Necesitan un jigd con `git_bundle`.

## Lo que solo puede hacer una persona

1. Tener un dominio y apuntar su DNS.
2. Crear el servidor y dar acceso SSH (o ejecutar el instalador de Coolify).
3. Con Coolify, crear su cuenta de administrador y, si las imágenes son privadas, añadir su registro con un token de solo lectura.
4. Registrar la passkey del dueño en el navegador (`/registro`).
5. Opcional: un bucket S3 externo y su token para la copia de los respaldos; aplicaciones OAuth de GitHub/Google; un SMTP.

## Límites conocidos

- La plantilla de Coolify no se ha probado contra un Coolify real, y la imagen amd64 no se ha probado.
- `jig login` y `jig clone` por red no se han ensayado contra la instalación de Helm.
- jighub aún no escribe archivos de usuarios en S3; `s3` está listo para cuando lo haga.
- Respaldos de jigd con `jig backup` clonan archivos en el mismo volumen cuando el sistema de archivos lo permite; en discos sin clonado ocupan lo mismo que el almacén.
- Chart de Helm: sin instalar en un clúster (falta `helm test`, un respaldo y una restauración). Comprobado con Docker, no en Kubernetes: el respaldo corre con raíz de solo lectura, uid 10001 y el hogar de jigd de solo lectura, y jigd arranca sin capacidades. Los respaldos exigen el mismo nodo que jighub (PVC `ReadWriteOnce`): sin RWX ni VolumeSnapshot queda `Pending` si jighub no corre; NetworkPolicy y PodDisruptionBudget vienen apagados por omisión.
- Alertmanager: la entrega por webhook está probada (incluida `JigdCaido` al parar jigd); falta una entrega real de correo, que necesita un SMTP con STARTTLS.
- `COMPOSE_PROJECT_NAME`: probado con un nombre distinto de `jighub`, no con dos instalaciones a la vez. La plantilla de Coolify conserva `name: jighub`.

## Servir `jh`

Apagado por omisión; con `JIGHUB_JH=true` (en Helm, `jh: true`) lo sirve el propio `jighub`, igual en todas las formas
de instalar. Los paquetes van en la imagen, con la versión de la instalación:

- `curl -fsSL https://<dominio>/jh/install.sh | sh`
- `GET /jh/version.json` → `{"version":"<v>"}`, que lee `jh actualizar`
- `/descargas/jh/<v>/…`, con sus sumas

Una imagen compilada sin número de versión (`dev`) no los trae y esas direcciones dan 404.
