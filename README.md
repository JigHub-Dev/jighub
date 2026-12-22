# jighub

La plataforma web para los proyectos de [jig](https://github.com/commonriskpro/jig), un control de versiones para
enjambres de agentes de IA.

jig es el motor: un tronco en línea recta donde cada cambio recibe un número `@N`. Los agentes trabajan en carpetas
propias, unen primero y el servidor prueba después; si algo se rompe, busca al culpable y lo revierte. jighub es a jig
lo que GitHub es a git: muestra el código, la historia, quién escribió cada línea y por qué, y es donde se revisa y se
conversa.

## Estado

En desarrollo. Puede cambiar sin mantener compatibilidad con versiones anteriores, parte del código puede estar sin
verificar y no ha pasado una auditoría de seguridad externa. No lo uses todavía para código o datos que no puedas
permitirte perder.

## Qué hace hoy

- Árbol de archivos, comparación entre dos puntos del tronco y autoría por línea con el motivo de cada cambio.
- El tronco: cada `@N` con su agente y su motivo, probado, sin probar o revertido.
- Qué agentes trabajan ahora, qué zonas están ocupadas o protegidas, la cola de entrada y los incidentes.
- Revisión de lo ya unido, propuestas, issues, discusiones y tableros.
- Cuentas con passkeys, TOTP, roles por organización, SSO (OIDC y SAML), SCIM y auditoría.
- API `/api/v1`, webhooks, versiones con notas, importación desde GitHub o GitLab y espejo entrante.

La facturación y el patrocinio son de prueba: no se cobra ni se mueve dinero.

## Necesitas jig

jighub no guarda el código de tus proyectos: lo lee de `jigd`, el servidor de jig. jig se publica por separado, en
<https://github.com/commonriskpro/jig>. Si ese enlace te da un 404, jig todavía no está publicado: podrás compilar
jighub, pero no usarlo.

## Compilar

Hace falta Go 1.27, Node 24 o posterior y, la primera vez, acceso a la red para descargar dependencias. El árbol no
trae código generado: `scripts/generar.sh` produce las plantillas, las consultas y el front, e instala `templ` y `sqlc`
si faltan.

```sh
bash scripts/generar.sh
go build ./...
```

## Probarlo en local

Además de lo anterior: PostgreSQL 17 en `127.0.0.1:5432`, con tu usuario como administrador, y un `jigd` en marcha que
escuche en `~/.jig/jigd.sock`.

```sh
make db    # crea el rol jighub y las bases jighub_dev y jighub_test
make dev   # compila y sirve http://localhost:8080
```

La primera visita lleva a `/registro`: el primer usuario es el dueño, crea su passkey y el registro se cierra. Usa
`localhost` y no `127.0.0.1`, porque la passkey queda ligada a ese nombre.

La contraseña `jighub_dev` que crea `make db` es solo para desarrollo en tu máquina.

### En contenedores

Con Docker y una copia del código de jig:

```sh
JIG_SRC=/ruta/a/jig deploy/instalar.sh
```

El guion crea un `.env` con secretos nuevos, compila la imagen de `jigd` desde esa carpeta y levanta jighub, PostgreSQL,
un almacén S3 local y los respaldos. Este repositorio no publica imágenes: los valores que apuntan a `ghcr.io` en
`deploy/coolify` y `deploy/helm` tienes que cambiarlos por las tuyas.

## Documentación

- [De GitHub a jighub](docs/GUIA-DE-GITHUB-A-JIGHUB.md)
- [API](docs/API.md) y [webhooks](docs/WEBHOOKS.md)
- [README ricos](docs/README-RICOS.md)

El resto de la ayuda está dentro de la aplicación, en `/ayuda`. Algunos comentarios y documentos citan notas de diseño
que no forman parte de este repositorio.

## Seguridad

Para avisar de un fallo, ver [SECURITY.md](SECURITY.md).

## Licencia

[Apache-2.0](LICENSE). Los avisos de terceros están en [NOTICE](NOTICE).
