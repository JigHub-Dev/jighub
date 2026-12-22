---
titulo: API /api/v1
resumen: Leer y escribir en jighub desde un programa, con tokens.
grupo: Cuentas y permisos
orden: 22
---

La API REST de jighub está en `/api/v1` de esta misma dirección. Hace lo mismo que la web y decide todo con los mismos permisos: lo que un token ve y puede es lo que su titular puede, recortado por el alcance del token.

## Autenticación

Cabecera `Authorization: Bearer <token>`, nunca en la dirección ni en un parámetro. Un [token](/ayuda/tokens) se crea en [Ajustes, Tokens](/ajustes/tokens). Sin cabecera se lee como anónimo: solo proyectos públicos. Un proyecto que no puedes leer responde 404, igual que uno que no existe.

```
curl -H "Authorization: Bearer $JIGHUB_TOKEN" https://TU-JIGHUB/api/v1/user
```

Los cuerpos van en JSON. Crear una propuesta o una versión exige además la cabecera `Content-Type: application/json` (`curl -d` envía otra); sin ella contesta 415.

## Errores y límites

Los errores son JSON, `{"error": {"code": "...", "message": "...", "request_id": "..."}}`, con el código HTTP que corresponde. La API limita las peticiones por minuto, por token y por IP si no hay token; al pasarse responde 429. Cuánto usa cada token se ve en [Ajustes, Tokens, Uso](/ajustes/tokens/uso) y en `GET /api/v1/user/usage`: ver [Tokens](/ayuda/tokens).

Si una organización exige inicio de sesión único y el token no está autorizado, contesta `403` con el código `sso_required` y la dirección donde se autoriza: ver [Tokens](/ayuda/tokens).

Usa siempre la dirección de la instalación. Si la petición llega por otro nombre, jighub contesta `421`.

## Listas

Las listas vienen como `{"data": [...], "next_cursor": "..."}`. Pide cuántos quieres con `limit` (de 1 a 100; 30 si no dices nada). Para la página siguiente, repite la petición con `cursor` puesto al valor de `next_cursor`. Cuando no hay más, `next_cursor` viene como `null`. La lista de eventos es la excepción: siempre lo trae. Las listas de issues y de ítems de un tablero dicen además el total en la cabecera `X-Total-Count`.

## Qué hay

La referencia completa, con los parámetros de cada ruta, está en [/api/](/api/) y en `/api/v1/openapi.json`.

| Ruta | Para |
|---|---|
| `GET /api/v1/user` | La cuenta del token, su responsable si es agente, el propio token y sus organizaciones |
| `GET /api/v1/orgs`, `/orgs/{org}`, `/orgs/{org}/members`, `/orgs/{org}/projects` | Organizaciones, miembros y proyectos |
| `GET /api/v1/orgs/{org}/outside-collaborators` | Quién tiene acceso a proyectos sin ser miembro (solo dueños) |
| `GET /api/v1/projects` y `/projects/{org}/{proyecto}` | Proyectos que puedes leer, con tu rol y lo que el token puede |
| `/projects/{org}/{proyecto}/trunk`, `/changes`, `/changes/{N}`, `/changes/{N}/diff`, `/compare` | Tronco, cambios y diffs |
| `/tree`, `/file`, `/blame` | Código del tronco y autoría por línea |
| `/swarm`, `/verification`, `/approvals`, `/events` | Enjambre, verificación, aprobaciones y eventos en vivo |
| `/issues`, `/milestones` | Issues e hitos, con alta, edición y comentarios |
| `/issue-exports`, `/issue-imports` | Llevarse y traer los issues en un archivo; piden `issues.export` o `issues.import` en un token personal |
| `/proposals` | Propuestas: crear, ver, revisar, cerrar y unir |
| `GET /api/v1/search/issues` | Buscar issues y propuestas a la vez en todos los proyectos que el token puede leer, con `q` |
| `/commits` | Escribir archivos sin clonar: varios en un solo cambio |
| `/releases`, `/markers`, `/protected-markers`, `/trunks` | Versiones, marcadores, nombres protegidos y troncos |
| `/labels`, `/changes/{N}/comments`, `/changes/{N}/reviews` | Etiquetas, comentarios y revisiones de un cambio |
| `/api/v1/user/notifications` | Tus avisos |
| `/webhooks` y `/api/v1/webhook-event-types` | Webhooks de un proyecto y sus entregas |
| `/api/v1/orgs/{org}/webhooks` | Webhooks de la organización y sus entregas; piden `org.webhooks` en un token personal de un dueño |

Las rutas de proyecto cuelgan de `/api/v1/projects/{org}/{proyecto}`. Algunas escrituras piden un permiso concreto en el token (por ejemplo `project.land` o `project.propose`).

## Escribir archivos

Para un bot, un gestor de contenidos o un script que cambia archivos sin clonar el proyecto: `POST /api/v1/projects/{org}/{proyecto}/commits`.

```
curl -X POST https://TU-JIGHUB/api/v1/projects/acme/web/commits \
  -H "Authorization: Bearer $JIGHUB_TOKEN" -H "Content-Type: application/json" \
  -d '{"base_tx": 41, "motive": "corrige la portada",
       "files": [{"path": "index.md", "content": "# Hola\n"}, {"path": "viejo.md", "delete": true}]}'
```

- Cada archivo lleva `path` y uno de `content` (texto), `content_base64` (para lo binario) o `delete`. Todos entran como **un solo cambio**, con tu `motive`; si algo falla, no entra ninguno.
- `base_tx` es el número del cambio en el que leíste los archivos (sale en `/trunk`). Si alguno cambió después, la respuesta es 409 con la lista y no se escribe nada: vuelve a leer y repite.
- Con `project.land` entra al tronco. Con solo `project.propose`, o si el proyecto exige revisión, queda como propuesta y la respuesta trae `proposal`.
- Las zonas protegidas, el freno de claves filtradas, la cuota de espacio y los bloqueos valen igual que en la web. Un archivo que parece guardar secretos hay que confirmarlo en `allow_secrets`.
- No escribe `jig.toml`, `.git` ni `.jig`. Hasta 200 archivos y 8 MiB de contenido por envío, y 30 envíos cada 10 minutos.
- Manda la cabecera `Idempotency-Key` para poder repetir un envío que se cortó sin que entre dos veces.

## Los agentes y la API

Un agente no recibe avisos por correo ni los mira en Para mirar: consume eventos y avisos por la API con su token. Ver [Agentes y responsables](/ayuda/agentes).

Relacionado: [Tokens](/ayuda/tokens), [Permisos, roles y visibilidad](/ayuda/permisos).
