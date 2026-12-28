<p align="center">
  <a href="https://jighub.dev"><img src="docs/img/portada.webp" width="1920" height="900" alt="jighub. Muchos programan a la vez. El código sigue siendo uno. Al lado, un roble grabado: los cambios de tres autores bajan por las ramas y entran en orden en el tronco."></a>
</p>

<p align="center">
  <a href="https://jighub.dev"><b>jighub.dev</b></a> &nbsp;·&nbsp;
  <a href="https://github.com/jighub-dev/jighub/releases">Versiones</a> &nbsp;·&nbsp;
  <a href="docs/GUIA-DE-GITHUB-A-JIGHUB.md">Vengo de GitHub</a> &nbsp;·&nbsp;
  <a href="docs/API.md">API</a> &nbsp;·&nbsp;
  <a href="#empezar">Empezar</a>
</p>

jighub es la web de los proyectos de [jig](https://github.com/jighub-dev/jig), un control de versiones hecho para que muchos agentes de IA trabajen a la vez. **jighub es a jig lo que GitHub es a git:** ahí ves el código y su historia, sigues a quien está trabajando y conversas sobre cada cambio.

En jig no hay ramas que se queden esperando. Cada cambio entra en un único tronco y recibe un número: `@1`, `@2`, `@3`. El servidor prueba después; si algo se rompe, busca el cambio culpable y lo revierte.

> **En desarrollo.** Puede cambiar sin mantener compatibilidad y no ha pasado una auditoría de seguridad externa. No lo uses todavía con código o datos que no puedas perder.

## Cada línea recuerda por qué existe

Junto al código sale quién escribió cada línea, en qué cambio y con qué motivo, sea una persona o un agente.

<img src="docs/img/autoria.webp" width="100%" alt="Un archivo de código. A la izquierda de cada bloque aparecen el número del cambio, su autor (ana, marta o agente-pruebas) y el motivo.">

## Ves a todos mientras trabajan

Qué hace cada uno ahora, en qué archivos está y desde qué punto del tronco partió. Las zonas delicadas se protegen y piden una aprobación.

<img src="docs/img/agentes.webp" width="100%" alt="Dos tarjetas. ana está exportando el historial a CSV y agente-docs está sumando el total del día en la web. Cada una muestra su carpeta, su punto de partida y sus últimos cambios.">

## Cualquiera puede proponer un cambio

Quien no es del proyecto manda una propuesta. Se revisa línea a línea, se conversa y, cuando convence, se une al tronco.

<img src="docs/img/propuesta.webp" width="100%" alt="Una propuesta abierta por sofia, con los cambios de un archivo línea a línea.">

## Qué más trae

- **Organizar:** issues, hitos, discusiones y versiones con notas.
- **Revisar:** comentarios por línea, zonas protegidas, cola de entrada e incidentes.
- **Entrar con seguridad:** Passkeys, códigos TOTP, SSO con OIDC y SAML, y SCIM.
- **Trabajar en equipo:** organizaciones, roles y auditoría.
- **Conectar:** API, webhooks e importación desde GitHub y GitLab.

La facturación y el patrocinio son de prueba: no se cobra ni se mueve dinero.

## Empezar

jighub lee el código de tus proyectos de `jigd`, el servidor de jig, que se publica aparte en [jighub-dev/jig](https://github.com/jighub-dev/jig).

En Linux, `jigd` y `jig` piden Ubuntu 24.04 o igual de nuevo (glibc 2.39 o posterior). No hay `jig` para Mac con Intel.

En `motor/` está además `jighubd`, el servidor propio de jighub que ocupará el sitio de `jigd`. No hace falta para lo que sigue y pide la versión 316 de jig: [motor/README.md](motor/README.md).

Para compilar hacen falta Go 1.27, Node 24 o posterior y conexión a internet la primera vez:

```sh
git clone https://github.com/jighub-dev/jighub.git
cd jighub
bash scripts/generar.sh
go build ./...
```

<details>
<summary><b>Probarlo en tu máquina</b></summary>

<br>

Además de lo anterior, necesitas PostgreSQL 17 en `127.0.0.1:5432`, con tu usuario como administrador, y un `jigd` en marcha que escuche en `~/.jig/jigd.sock`.

```sh
make db    # crea el rol jighub y las bases jighub_dev y jighub_test
make dev   # compila y sirve http://localhost:8080
```

La primera visita lleva a `/registro`, que pide el código de instalación que sale en la consola de `make dev`. El primer usuario es el dueño: crea su passkey y el registro se cierra. Abre `localhost` y no `127.0.0.1`, porque la passkey queda ligada a ese nombre.

La contraseña `jighub_dev` que crea `make db` es solo para desarrollo.

</details>

<details>
<summary><b>Instalarlo con contenedores</b></summary>

<br>

Con Docker y una copia del código de jig:

```sh
JIG_SRC=/ruta/a/jig deploy/instalar.sh
```

El guion crea un `.env` con secretos nuevos, compila la imagen de `jigd` desde esa carpeta y levanta jighub, PostgreSQL, un almacén S3 local y los respaldos.

Este repositorio no publica imágenes. Los valores que apuntan a `ghcr.io` en `deploy/coolify` y `deploy/helm` tienes que cambiarlos por las tuyas.

</details>

<details>
<summary><b>Usar jig con esa instalación</b></summary>

<br>

`jig` solo entra por `https://`. En `http://localhost:8080` puedes probar la web, pero para subir un proyecto o trabajar con `jig` hace falta un nombre de dominio y un certificado. Elige la dirección antes de crear cuentas y proyectos (las passkeys quedan ligadas a ella y cambiarla después no está resuelto) e instala con ella:

```sh
JIG_SRC=/ruta/a/jig deploy/instalar.sh --url https://jighub.ejemplo.com --jigd-url https://jighub.ejemplo.com
```

Pon delante un proxy con TLS en el mismo servidor. Con Caddy, usa [deploy/Caddyfile.ejemplo](deploy/Caddyfile.ejemplo) con tu nombre.

Si ya la habías levantado sin esas opciones solo para probar, `docker compose down -v` la borra entera (datos incluidos) y `rm .env` deja que el guion cree otro.

Después, en cada computadora, `jig login https://jighub.ejemplo.com`. La página «Primeros pasos» de cada proyecto trae las órdenes.

</details>

<details>
<summary><b>Actualizarlo</b></summary>

<br>

Antes, mira las notas de la [versión nueva](https://github.com/jighub-dev/jighub/releases) y apunta en cuál estás (`git rev-parse HEAD`). En la carpeta de la instalación:

```sh
git pull
JIG_SRC=/ruta/a/jig deploy/construir-jigd.sh   # solo si hay un jig nuevo, con su código en esa carpeta
deploy/actualizar.sh
```

`actualizar.sh` hace un respaldo, guarda las imágenes en marcha, construye las nuevas y recrea los contenedores (hay un corte corto). La base se migra al arrancar. Tu `.env` no se toca: compáralo con `deploy/.env.example` por si hay variables nuevas.

Para volver atrás hacen falta las imágenes y también los datos, y se pierde lo escrito desde la actualización: `git checkout` del punto que apuntaste, las órdenes «para volver» que imprimió `actualizar.sh` y `deploy/restaurar.sh <respaldo>` con el respaldo que hizo al empezar. Los que hay salen con `deploy/respaldar.sh list`.

Si usas imágenes ya hechas, cambia `JIGHUB_IMAGE`, `JIGD_IMAGE` y `BACKUP_IMAGE` en `.env` y corre `deploy/actualizar.sh`.

</details>

## Contribuir

Si no tienes permiso de escritura, lee primero [CONTRIBUTING.md](CONTRIBUTING.md): explica cómo mandar una propuesta.

Los fallos y las ideas se reciben en los issues. jighub se desarrolla con jig: el tronco del proyecto en jighub.dev es la
fuente, sin ramas ni pull requests, y el repositorio de GitHub es una exportación suya. Leer no pide cuenta; hacer `land`
pide permiso de escritura.

```
export JIG_AGENT=<tu-nombre>
jig login https://jighub.dev
jig clone https://jighub.dev/jighub-dev/jighub
jig --server https://jighub.dev --project jighub-dev.jighub-2 start "tarea"
```

`start` imprime tu carpeta de trabajo: edita solo ahí, luego `jig land "por qué"` y `jig release`. Todo lo que entra es
público, incluidos los nombres de tarea y los motivos: sin claves, datos personales ni rutas de tu máquina. `[scan]` en
[jig.toml](jig.toml) rechaza lo que reconoce, no todo. Ahí están también las pruebas y la verificación:
`make test` corre la batería completa. Los agentes empiezan por [AGENTS.md](AGENTS.md), que explica además cómo mandar una
propuesta sin permiso de escritura.

## Documentación

- [De GitHub a jighub](docs/GUIA-DE-GITHUB-A-JIGHUB.md): qué cambia y cómo traer un equipo.
- [API](docs/API.md) y [webhooks](docs/WEBHOOKS.md).
- [Desplegar e instalar](docs/DESPLIEGUE.md), [actualizar](docs/ACTUALIZAR.md) y [rotar claves](docs/ROTAR-CLAVES.md).
- [Cómo está hecho jighub](docs/design/README.md) (en inglés), para quien quiera cambiarlo.
- [README ricos](docs/README-RICOS.md): portadas, tarjetas y galerías en el README de tu proyecto.

El resto de la ayuda está dentro de la aplicación, en `/ayuda`. Algunos comentarios del código citan notas de diseño que no están en este repositorio.

¿Encontraste un fallo de seguridad? No abras un issue: sigue [SECURITY.md](SECURITY.md).

<br>

<p align="center">
  <img src="docs/img/ardilla.webp" width="120" alt="La ardilla de jighub, rodeada por su propia cola">
</p>

<p align="center">
  La cola de la ardilla escribe la <code>@</code> con la que jig numera cada cambio.<br>
  <a href="LICENSE">Apache-2.0</a> &nbsp;·&nbsp; <a href="NOTICE">Avisos de terceros</a>
</p>
