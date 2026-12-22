# API pública `/api/v1`

Referencia navegable: `/api/` en cualquier instalación (sale de la misma especificación). Especificación OpenAPI 3.1:
`GET /api/v1/openapi.json`. Código: `internal/api`. Permisos y tokens: `docs/CUENTAS-Y-PERMISOS.md`. Webhooks: `docs/WEBHOOKS.md`.

## Convenciones (una sola vía)

| Tema | Cómo es |
|---|---|
| Autenticación | `Authorization: Bearer jh_pat_…` (persona) o `jh_agt_…` (agente). Nunca en la dirección (400). Sin cabecera: anónimo, lee proyectos públicos. Cabecera rota: 401, nunca se degrada a anónimo |
| Permisos | Todo pasa por `authz.Can()`. Un token puede lo que su titular puede **y** lo que declara. Un proyecto u organización que no puedes leer responde **404**, igual que uno inexistente |
| Listas | `{"data": [...], "next_cursor": "…"\|null}` y `Link: <…>; rel="next"`. `?limit=` de 1 a 100 (30), `?cursor=` opaco. Cursor roto: 400 `invalid_cursor`. Los cursores salen de la clave del último elemento (`core.go`: `paginate`) o del número del `@N`; en las listas de issues el cursor es opaco por posición, y `X-Total-Count` dice cuántos cumplen la búsqueda |
| Eventos | `/projects/{o}/{p}/events` es la excepción: va del más viejo al más nuevo y `next_cursor` **siempre** viene (es desde donde seguir sondeando). Ver «Recoger eventos desde tu máquina» |
| Errores | `{"error": {"code", "message", "request_id"}}`; el mismo `request_id` va en `X-Request-Id`. 405 con `Allow` en el mismo formato |
| Proyectos archivados | De solo lectura, como en la web: toda ruta que escribe en el proyecto responde **403 `project_archived`** (solo a quien puede leerlo; al resto, su 404). Siguen las lecturas y lo que es de quien llama: estrella (`…/star`), observar (`…/watch`) y la suscripción a un issue. La regla está una sola vez (`internal/api/archivado.go`, en la puerta común de escritura) y cubre las rutas nuevas sin hacer nada. Reabrirlo se hace en la web |
| Moderación | Las escrituras que crean contenido de quien no es del proyecto (comentar un cambio o un issue, abrir un issue, reaccionar, destacar un proyecto, editar o cerrar un issue propio, proponer) pasan por `community.Gate`, igual que en la web (`internal/api/comunidad.go`, `Deps` por `SetCommunity`). Si algo las frena: **403** con `error.code` `blocked_in_project` (cuenta bloqueada en el proyecto; puede leer), `blocked_in_org` (la organización dueña la bloqueó), `interaction_limited` (límite de interacción temporal; el mensaje dice hasta cuándo) o `participation_closed` (el interruptor general cerró esa vía). Quien tiene un rol en el proyecto no cae en ellos, salvo en el bloqueo del propio proyecto. Lo que además puede quien mantiene (comentar en una conversación bloqueada; la administración sin rol, saltarse los límites) solo pasa a un token con `project.settings`. Subir versión nueva, cerrar o marcar lista una propuesta propia solo comprueba los bloqueos (del proyecto y de la organización). Quitar una reacción propia nunca se frena |
| Organización pública o privada | Lo decide su ajuste, que se elige al crearla y se cambia en la web; la API no crea organizaciones ni cambia el ajuste. Una privada no puede publicar tableros (422 `invalid`) y para quien no la ve responde como una que no existe |
| Agentes de una organización privada | Un agente cuyo responsable es una organización privada solo escribe dentro de ella. Fuera, toda escritura en un proyecto u organización que pueda ver, y seguir a una cuenta, responde **403 `agent_private_org`** (el mensaje no nombra la organización). Retirar lo propio (seguir, estrella, observar, suscripción) no se frena, y de lo que no puede leer recibe su 404. Los alcances que obtiene para jig fuera de su organización son solo de lectura. La regla está una vez (`community.AgentReach`; en la API, en la puerta común de escritura) |
| Límites | 600 peticiones/min por persona (entre todos sus tokens y los de sus agentes); los agentes de una organización comparten un cupo (`JIGHUB_ORG_AGENTS_PER_MINUTE`: 600 en `cloud`, 6000 en `single`, 0 sin tope) del que cada uno puede llevarse como mucho la mitad; 60/min por IP sin token (ventana fija); un token no válido cuenta con el cupo anónimo. Consulta de la dirección hasta 4 KiB (414) y plazo por petición de 1 min en lecturas y 3 min en escrituras (`internal/api/topes.go`). `X-RateLimit-Limit/Remaining/Reset`; 429 con `Retry-After`, y el mensaje dice qué tope es y quién puede subirlo. Un cupo del plan (proyectos, miembros, agentes, tokens, espacio) no se libera esperando: 402 `quota_exceeded`, sin `Retry-After`. En `single` con un cupo de organización mayor que 600, el límite por IP sube hasta él para la API y `/mcp` con token. Los demás se ajustan con `Deps.TokenPerMinute` y `Deps.AnonPerMinute`. En cloud, además, la suma de los tokens de los miembros de una organización en sus rutas tiene un tope (`JIGHUB_API_ORG_PER_MINUTE`, 3000 por minuto; 429 `org_rate_limited`) |
| Memoria | El diff de un cambio y el de `compare`, `file`, `blame`, `tree`, el diff de un archivo de una propuesta y la lista completa de un cambio de más de 1000 archivos apartan memoria antes de leer (`internal/api/memoria.go`). También la conversación de un issue, una propuesta o un cambio y sus revisiones, cuando pasan de unos 100 KiB: se traen enteras, aunque se pida una página. Sin sitio: 503 `server_busy` con `Retry-After` (413 `too_large` si no cabrá nunca). Quien recibe despacio una de esas respuestas se corta. La lista de versiones no trae las notas ni los resúmenes |
| Caché | Toda lectura lleva `ETag` (huella del cuerpo) y `Cache-Control: private, no-cache`; `If-None-Match` da 304. Lo inmutable de un `@N` (diff, `compare`, árbol, archivo y autoría con `ref` fijo) lleva `private, no-store` si el proyecto es privado (quien pierde el acceso no depende de una copia) y `public, max-age=300` si es público (puede pasar a privado) |
| Referencias | En las rutas, un cambio es `12` o `@12`. `?ref=` es `tip` (por defecto) o un `@N` |

## Rutas

Las rutas cuelgan de `/api/v1/projects/{org}/{project}` salvo las de cuenta y organización. Permiso = permiso que debe llevar el token.

| Ruta | Permiso |
|---|---|
| `GET /user`, `GET /user/notifications` | `user.read` |
| (avisos) | Un token limitado a proyectos u organizaciones, o de una aplicación que una organización no aprobó, solo recibe los avisos de proyectos que alcanza: ni los de la cuenta ni los que no son de un proyecto |
| `GET/POST /user/saved-replies`, `PATCH/DELETE /user/saved-replies/{id}` (respuestas guardadas de la persona; un agente recibe 403) | `user.saved_replies` |
| `GET /user/stars` (tus destacados que todavía puedes leer) | `user.read` |
| `PUT/DELETE …/star` (idempotentes; destacar pasa por la puerta de moderación, quitar no) | `user.community` |
| `GET/PUT/DELETE …/watch` (`level`: `todo`, `excepciones`, `silencio`; solo personas, un agente recibe 403 al cambiarlo) | `user.read` · `user.community` |
| `GET /users/{user}`, `GET /orgs/{org}/profile` (perfiles públicos; las cifras cuentan solo lo que puedes leer) | ninguno |
| `PUT/DELETE /users/{user}/follow`, `PUT/DELETE /orgs/{org}/follow` (lo que no ves responde como lo inexistente; quitar lo propio de algo que dejaste de ver funciona sin límite de alcance y devuelve `followers: 0`, como `stars: 0` en `…/star`) | `user.community` |
| `GET /explore` (`orden`, `q`, `tema`, `lenguaje`, `licencia`, `verde=1`, `trabajando=con\|sin`), `GET /topics` | ninguno |
| `GET /orgs`, `/orgs/{org}`, `/orgs/{org}/members` | `org.read` |
| (plan y uso) | `plan` y `usage` de una organización solo van a una persona que la mantiene o es dueña: cuentan también lo privado |
| (reacciones) | Un comentario oculto por moderación responde 404 al reaccionar, sin cuentas |
| `GET /orgs/{org}/unlinked-names` (nombres de jig sin vincular; solo una persona que administra la organización, con un token sin límite de proyectos; vincular es de la web) | `org.read` |
| `GET /orgs/{org}/projects`, `GET /projects`, `GET /projects/{o}/{p}` | `project.read` (anónimo en públicos) |
| `GET …/trunk`, `…/swarm`, `…/verification`, `…/verification/runs`, `…/approvals`, `…/events` (`cursor`, `start=now`) | `project.read` |
| `GET …/changes` (filtros `agent`, `kind`, `label`, `path`, `since`; se combinan), `…/changes/{tx}`, `…/changes/{tx}/diff`, `…/compare?from&to` | `project.read` |
| (filtros de `changes`) | Llegan a toda la historia con `limit` y `cursor`. Cada petición mira un tramo acotado (una página de `log` de jig con `path` o `since`; como mucho 20 000 cambios), así que con filtros una página puede venir corta, o vacía, y traer `next_cursor`: sigue el cursor hasta que sea `null`. `path` es un archivo exacto, no una carpeta. Un `since` o `path` que jig no entiende: 422 `invalid` |
| (archivos de un `@N`) | `GET …/changes/{tx}`: `files` es cuántos tocó y `changed_files` trae una página (`limit` de 1 a 100, 30 por defecto). Si hay más, `next_cursor` (y `Link rel="next"`) los sigue con `?cursor=`; si no, es `null`. También en un cambio de miles de archivos, como una importación |
| `GET …/tree`, `…/file`, `…/blame` (`ref`, `path`) | `project.read` |
| `GET …/releases`, `…/releases/latest`, `…/releases/{tag}` · `POST …/releases`, `PATCH/DELETE …/releases/{tag}`, `POST …/releases/{tag}/publish` | lectura (anónimo en públicos) / `project.land` |
| `GET …/markers` · `POST …/markers`, `POST …/markers/{name}/move`, `DELETE …/markers/{name}` | lectura (anónimo en públicos) / `project.land` |
| `GET …/trunks` · `POST …/trunks`, `POST …/trunks/{name}/close` | lectura (anónimo en públicos) / `project.land` |
| `GET /issues` (busca en todos los proyectos que quien llama puede leer; `q`) | `project.read` (anónimo en públicos) |
| `POST …/changes/{tx}/revert` (`motive`, `dry_run`; cabecera `Idempotency-Key`) | `project.land` |
| `GET/POST …/changes/{tx}/checks` · `GET …/changes/{tx}/checks/{name}/history` | lectura / `project.checks` (con `project.read`: sin él el proyecto no se resuelve) · lectura |
| `GET/POST …/changes/{tx}/comments` | lectura / `project.comment` |
| `PUT …/changes/{tx}/description`, `PUT/DELETE …/changes/{tx}/labels/{label}`, `GET/POST …/changes/{tx}/reviews`, `POST …/reviews/{id}/resolve` | `project.land` (lecturas: `project.read`) |
| `GET …/labels` · `POST/PATCH/DELETE …/labels[/{label}]` | lectura / `project.settings` |
| (etiquetas heredadas) | Las del juego de la organización no se cambian ni se borran por la API (403): piden `org.settings`, que ningún token lleva |
| `…/issues`, `…/issues/{n}`, `…/issues/{n}/comments`, `…/milestones` | los de la web: abrir y comentar `project.comment`, triaje `project.land` |
| `GET …/issue-templates` (las del proyecto o las de fábrica, con los campos de cada formulario; `blank_enabled: false` exige plantilla) | `project.read` |
| (abrir y editar issues) | `POST …/issues` y `open_issue` aceptan `template` y `fields` (por id; texto, o lista en selección múltiple y casillas) con las reglas del formulario de la web: 422 `invalid_fields`, `unknown_template`. Sin plantilla en un proyecto que la exige, 422 `template_required`. Las etiquetas y responsables de la plantilla se ponen siempre, salvo que quien puede clasificar mande `labels` o `assignees`, que los reemplazan. Una cuenta bloqueada en el proyecto no edita ni cierra issues, tampoco con un rol, ni reabre propuestas |
| `POST/DELETE …/discussions/{n}/vote` (voto a favor de una discusión; solo personas, un agente recibe 403; poner pasa por la puerta de moderación, quitar el propio no) | `project.comment` |
| `…/proposals` | leer `project.read`, proponer, cerrar y reabrir la propia `project.propose`, unir `project.land`. El detalle de una propuesta abierta trae `fixes`: los issues que su título y descripción piden cerrar y si quien pregunta puede (`closes`). Unir cierra solo los que mandes en `close_fixes: ["3"]`; sin la lista no cierra ninguno, y la respuesta dice cuáles se cierran (`fixes`) y por qué no los demás (`fixes_note`). `POST …/proposals/{n}/reopen` sigue la regla de `DECISIONES`, «Reabrir una propuesta». `PATCH …/proposals/{n}` `{title?, body?}` cambia título o descripción sin subir versión (`project.comment`; la propia, o `project.land`). `POST …/proposals/{n}/merge` acepta `title`, el título revisado: si ya es otro, o falta y quien no puede unir lo cambió tras la versión, `409 title_changed`. Crear y versionar exigen `Content-Type: application/json` (si no, `415`). `POST …/proposals/{n}/versions` exige `version`, la versión de la que partiste (`422 version_required`); si ya hay otra, `409 version_changed` con `{seen, version, changed}` y no se sube nada. `base_tx` es obligatorio si `files` cambia o borra algo que ya existe en el tronco (`422 invalid`) |
| `GET/POST …/proposals/{n}/comments` (`thread_id` para responder; `path`, `side`, `line` para una línea) | lectura / `project.comment` |
| `…/webhooks` (`labels` en crear y editar: filtro por etiqueta, ver `docs/WEBHOOKS.md`; `ping` y `redeliver` comparten un cupo de 10 por minuto y webhook, y 30 por organización: 429 `rate_limited` con `Retry-After`), `GET /webhook-event-types` | `project.settings` |
| `…/trash` (comentarios borrados sin eliminar, sin su texto; eliminarlos va solo por la web) | `project.settings` |
| `POST /orgs/{org}/projects` (registrar un proyecto de jig que ya existe en `jigd`; nace **privado**; solo la administración de la instalación) | `org.project.create` |
| `…/orgs/{org}/boards…` | `org.project.create`. Ningún token publica un tablero (403 `web_only`): se hace en la web, con la identidad confirmada. Un ítem de un proyecto que no se puede leer responde 404 |
| `PATCH /projects/{o}/{p}` (solo `name` y `description`) · `GET …/access` (accesos directos: personas, agentes y equipos con su rol) | `project.settings` |
| `GET /openapi.json` | ninguno |

### Cuentas y permisos: qué cabe en la API y qué no

Decidido el 2026-12-21. Un token solo puede llevar lo de `authz.TokenGrantable`; lo que **decide permisos** es de una persona con sesión (`docs/CUENTAS-Y-PERMISOS.md`).
Por eso la API ofrece de `internal/accounts` solo lo que un token ya puede llevar, y llama a las mismas funciones que la web (decide, cambia y audita en una transacción):

- `POST /orgs/{org}/projects` (`org.project.create`, mantenedor de la organización). Cuerpo: `slug`, `name`, `description`, `jig_project`. Sigue las reglas de la web: el proyecto de jig debe existir en `jigd`,
  y solo lo registra el administrador de la instalación (quien registra un nombre lee su código). Nace siempre **privado**: el cuerpo no acepta `visibility` (400). Una persona que lo crea queda como dueña; un agente no recibe rol.
  Un token limitado a proyectos concretos no lo hace (ve 404: ese alcance tampoco ve la organización).
- `PATCH /projects/{o}/{p}` (`project.settings`): `name` y `description`; cualquier otro campo da 400.
- `GET /projects/{o}/{p}/access` (`project.settings`): lista paginada de `{kind: user|team, handle, display_name, account_kind, role, granted_at}`. Solo lectura.

Fuera de la API a propósito, sin ruta: dar, cambiar o quitar accesos (`project.access`), cambiar la visibilidad (`project.visibility`), borrar el proyecto (`project.delete`), miembros e invitaciones de la organización
(`org.members.manage`), equipos y ajustes de la organización. Ninguna de esas acciones puede ir en un token, ni siquiera en el de una dueña de la organización, así que una ruta no tendría a quién servir; no se inventó un permiso de token
nuevo. `internal/api/cuentas_test.go` lo demuestra: el token de una dueña con todos los permisos posibles recibe 404/405 en esas rutas, `authz.Can` y `accounts.Service` las niegan con el token y sí las permiten con la sesión.

Lo que **no** está en la API a propósito: los webhooks de una organización entera (`org.settings` no puede ir en un token: se manejan en la web).

### Aprobar y rechazar zonas

`POST …/approvals/{id}/approve` y `POST …/approvals/{id}/reject` (`{"reason": "…"}`), con un token que lleve `project.approve`. La regla es la misma que en la web
(`internal/approvals`): decide una **persona** mantenedora o dueña, nunca un agente, ni quien escribió el cambio, ni la persona que responde por el agente que lo escribió
(un subagente `sesión/sub` cuenta como su sesión). Si por el agente responde una **organización**, deciden sus dueños y los mantenedores del proyecto (con `project.approve`). Repetir la misma decisión responde `already: true` sin cambiar nada; la contraria, 409 `already_decided`.
Quién decidió queda en jig (`decision.by` y `human`, que jighub pone con la persona autenticada) y en la auditoría (`approval.approve`/`approval.reject`).

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" https://jighub.ejemplo.com/api/v1/projects/mi-org/mi-proyecto/approvals/A3/approve
```

## Autoría y conversación de un `@N`

- `changes/{tx}`: lo que dijo el agente (`agent_says`: motivo, tarea, notas), lo que vio el servidor (`server_saw`: prueba del `check`, verificación, reversión, aprobación), archivos, enlaces
  y, de jighub, descripción, etiquetas, comentarios y estado de revisión (`sin-revisar`, `revisado`, `con-reparos`, `reparos-resueltos`).
- `blame`: tramos de líneas con el cambio que las escribió, su agente, modelo, persona detrás, tarea y motivo.
- Comentar una línea: `POST changes/{tx}/comments` con `path`, `side` (`old`|`new`) y `line`; se comprueba contra el diff del `@N`.

## Texto escondido (`hidden_text`)

En markdown y en Unicode cabe texto que la web no enseña: un comentario HTML, un carácter de ancho cero, uno que invierte el orden. Ahí se puede esconder una orden para un
agente. La API entrega siempre el texto tal cual está escrito y, cuando lleva algo así, el objeto trae `"hidden_text": true` (si no, el campo no viene). Vale para issues
(título y descripción), sus comentarios, comentarios e hilos de cambios y propuestas, revisiones, propuestas, versiones (título y notas) y los README de `GET …/file`. Quien pase
ese texto a un agente debe mostrar solo lo visible o avisarle.

## Revertir un `@N`

`POST changes/{tx}/revert` con `{"motive": "…"}` deshace ese cambio sobre la punta con un cambio nuevo de clase `revert`; lo que entró después
se conserva. Responde `{reverts, tx, url, pending_approval, clean}`. Con `{"dry_run": true}` no escribe y dice si entraría (`clean`,
`conflicts`, `zones`). Errores: 409 `conflict` (`error.details` con `tip`, `conflicts` y `next`; no entró nada), 409 `nothing_to_revert`,
422 `no_parent` (el primer cambio), 409 `outdated` (el `jigd` de la instalación no tiene `revert`). Manda `Idempotency-Key` para que un
reintento no lo duplique.

## CI externa: estados por `@N`

Una CI externa (GitHub Actions, un runner propio…) reporta el resultado de sus comprobaciones sobre un cambio, como los «checks» de GitHub pero a la manera de jig: el cambio
**ya entró** al tronco y la CI prueba después, así que un check en rojo no bloquea nada; se ve en la página del cambio (sección «Comprobaciones de CI»), en `changes` y en el
webhook. Código: `internal/checks`; tabla `change_checks` (con su historial en `change_check_history`).

- `POST …/changes/{tx}/checks` con `{"name", "state", "summary"?, "url"?}`. Crea el check o, si ya hay uno con ese `name` sobre ese `@N`, lo actualiza. Devuelve el check.
  - `name`: 1 a 80 caracteres, sin saltos de línea; es la identidad del check (`ci/build`, `tests`…).
  - `state`: `pending`, `success`, `failure` o `error`.
  - `summary`: hasta 280 caracteres; `url`: enlace de detalle `https://…` (sin usuario ni contraseña, hasta 500). El cuerpo entero, hasta 16 KiB (413 `too_large`).
  - 404 si el `@N` no existe en el tronco, 422 `invalid` si algo no cumple, 409 `limit` con más de 50 checks distintos en un cambio, 403 sin `project.checks`, 402 `quota_exceeded` si al dueño del proyecto no le queda espacio. Sin espacio, un cambio de estado de un check que ya existe, o un check nuevo en `failure` o `error`, sí se guardan (200), sin `summary` ni `url`.
  - Reportar exactamente lo mismo que ya hay no escribe nada ni emite evento: la CI puede reintentar sin miedo.
- `GET …/changes/{tx}/checks`: lista `{data, next_cursor}` por nombre; pública si el proyecto lo es.
- `GET …/changes/{tx}/checks/{name}/history`: cada reporte que cambió algo de ese check, del primero al último (se guardan los 21 más recientes: el vigente y los 20 anteriores), como `{data, next_cursor}` con `id`, `state`, `summary`, `url`, `reported_by` y `at`. El nombre va escapado en la ruta (`ci/build` es `ci%2Fbuild`); 404 si el cambio o el check no existen.
- `GET …/changes/{tx}` y `GET …/changes` traen `checks: {total, success, failure, pending}` (`failure` suma los `error`).
- Webhook `check.reported` (`tx`, `name`, `state`, `summary`, `url`) cada vez que un reporte cambia algo (si solo cambian `summary` o `url`, como mucho 20 por check y hora; un cambio de `state` avisa siempre); en Slack y Discord va en rojo si `failure` o `error`.

**Crear el token desde la web.** En la sección «Comprobaciones de CI» de la página del cambio, quien tiene `project.checks` ve «Crear token para CI»: abre
`/ajustes/tokens` con el formulario ya rellenado (nombre «CI de `org/proyecto`», permisos `project.read` y `project.checks`, alcance a ese proyecto); solo falta elegir los días
y crear. Es la misma precarga por URL de siempre (`?nombre=…&permiso=…&proyecto=…`), así que la pantalla ignora cualquier permiso que la persona no pueda dar.

**Token mínimo.** El permiso `project.checks` («Reportar estados de CI») es propio: no da `project.land` ni nada más. Como la ruta resuelve el proyecto, el token lleva también
`project.read`. Lo ideal es un **agente** de la CI (su responsable lo crea en Ajustes) con rol de contribuidor en el proyecto y un token de esos dos permisos, limitado a ese proyecto
y que vence (90 días como máximo; rótalo antes):

```sh
# TX es el @N que se está probando; JIGHUB_TOKEN, el token de la CI (jh_agt_…)
curl -sS -X POST "https://jighub.example.com/api/v1/projects/acme/web/changes/$TX/checks" \
  -H "Authorization: Bearer $JIGHUB_TOKEN" -H "Content-Type: application/json" \
  -d '{"name":"ci/build","state":"pending","summary":"Compilando…"}'

# al terminar, el mismo name con el resultado
curl -sS -X POST "https://jighub.example.com/api/v1/projects/acme/web/changes/$TX/checks" \
  -H "Authorization: Bearer $JIGHUB_TOKEN" -H "Content-Type: application/json" \
  -d '{"name":"ci/build","state":"success","summary":"412 pruebas en 3 min","url":"https://ci.example.com/runs/981"}'
```

En GitHub Actions (el token va en un secreto del repositorio; el `@N` lo trae tu disparador, por ejemplo el campo `tx` del webhook `land.created`):

```yaml
jobs:
  build:
    runs-on: ubuntu-latest
    env:
      TX: ${{ github.event.client_payload.tx }}
      API: https://jighub.example.com/api/v1/projects/acme/web/changes
    steps:
      - name: Avisar a jighub
        run: |
          report() { curl -fsS -X POST "$API/$TX/checks" -H "Authorization: Bearer ${{ secrets.JIGHUB_TOKEN }}" \
            -H "Content-Type: application/json" -d "$1"; }
          report '{"name":"actions/build","state":"pending"}'
      - uses: actions/checkout@v4
      - run: make check
      - name: Resultado
        if: always()
        run: |
          state=$([ "${{ job.status }}" = success ] && echo success || echo failure)
          curl -fsS -X POST "$API/$TX/checks" -H "Authorization: Bearer ${{ secrets.JIGHUB_TOKEN }}" \
            -H "Content-Type: application/json" \
            -d "{\"name\":\"actions/build\",\"state\":\"$state\",\"url\":\"$GITHUB_SERVER_URL/$GITHUB_REPOSITORY/actions/runs/$GITHUB_RUN_ID\"}"
```

## Recoger eventos desde tu máquina

Un webhook no llega a un bot que solo escucha en `127.0.0.1` (y jighub no entrega a direcciones privadas). Se hace al revés: quien está en la máquina pregunta.
`GET /api/v1/projects/{o}/{p}/events` (`project.read`; en un proyecto público, también sin token), código en `internal/api/live.go`, tabla `events`.

- **Qué sale**: los tipos de un webhook (`docs/WEBHOOKS.md`) menos `ping`, haya o no webhooks configurados. Cada evento: `{id, type, actor?, tx?, title, body?, data, created_at}`.
  `land.created`, `incident.*`, `revert`, `review.concern` y `approval.pending` (solo a miembros) traen lo que ya traían. Los de `issue.*`, `comment.created`, `proposal.*`,
  `release.published`, `check.reported` y `verify.*` **no llevan texto de nadie** (ni títulos ni cuerpos): en `data` van números, identificadores y `url`, y el contenido se
  pide por su ruta. Estos se anotan desde esta versión: los anteriores a ella no están.
- **Cursor**: la primera vez, `?start=now` (no devuelve nada; da el cursor de este momento) o sin parámetros (desde el primer evento guardado). Después, siempre
  `?cursor=<next_cursor>`; guárdalo cuando hayas procesado la página. Página vacía: estás al día y el cursor no cambia.
- **No se salta nada**: dentro de un proyecto, los `id` se asignan en el orden en que se confirman (disparador `events_en_orden`), así que un evento nunca aparece por detrás
  de un cursor ya entregado. Repetir una consulta con el mismo cursor vuelve a dar lo mismo: descarta por proyecto e `id`.
- **Cursor viejo**: los eventos no vencen por edad, así que sigue valiendo. Lo que desaparece es lo que se borra (el proyecto entero: 404; lo leído de jig al desligar un
  proyecto) y simplemente no sale. Tras **restaurar un respaldo** de la base, los cursores posteriores a él ya no sirven: empieza de nuevo con `start=now`.
- **Permisos**: se comprueban en cada llamada. Sin acceso al proyecto (o con un token limitado a otros), 404, también con un cursor anterior. No salen los comentarios
  borrados u ocultos ni lo de una discusión oculta o desactivada.

El ejemplo `scripts/eventos-a-local.py` (Python, sin dependencias) sondea uno o varios proyectos, guarda el cursor y entrega cada evento con un POST a un webhook de
`127.0.0.1`; no sigue redirecciones y el token solo sale hacia la instalación que se le indique.

```sh
export JIGHUB_TOKEN="$(cat ~/.config/jighub/token)"   # o --token-archivo, con chmod 600
python3 scripts/eventos-a-local.py --jighub https://jighub.example.com --proyecto acme/web \
  --local http://127.0.0.1:8787/webhook --ignorar-actor mi-bot
```

Usa un token de agente con `project.read` y limitado a esos proyectos. La entrega es «al menos una vez»; si el webhook local rechaza un evento 5 veces, se salta y se
anota en la salida; si no contesta, o responde 429 o 503, se espera sin límite. `--ignorar-actor` evita que un bot reaccione a lo que él mismo hizo.

## OpenAPI

`internal/api/openapi.go` arma la especificación con **reflexión sobre las mismas estructuras Go** que contestan las rutas (los campos, tipos y qué viene siempre salen de
las etiquetas `json`) y una tabla `docs` con la descripción de cada ruta. Para añadir una ruta:

1. Regístrala con `a.handle("MÉTODO /api/v1/…", handler)` (no `a.mux.HandleFunc`): así queda en `a.Routes()`.
2. Añade su entrada a `docs` en `openapi.go` (etiqueta, resumen, permiso, `Resp`, `Body`, `Query`). Si falta, la ruta aparece igual en la especificación con un resumen mínimo, pero
   `TestCadaRutaTieneSuEntradaEnElOpenAPI` falla.
3. `TestOpenAPIIsConsistent` falla si una entrada de `docs` apunta a una ruta que ya no existe, si falta un `$ref`, un parámetro de ruta o un `operationId` único.
4. Nómbrala en este archivo. `TestDocsAPINombraLasRutasQueHay` falla si una ruta no sale o si aquí queda una que ya no existe (la forma de escribirlas está en `internal/api/contrato_test.go`).

La página `/api/` (`internal/web/apidocs.go`, `apidocs.templ`) pinta la misma `Spec` y añade las guías (empezar, cursores, errores, límites, webhooks, insignia).

## SDK de Go

`sdk/go` es un módulo aparte (`github.com/commonriskpro/jighub-go`, solo biblioteca estándar, Go 1.23+) con el cliente generado desde la misma especificación:
tipos por esquema, un método por operación agrupado por etiqueta (`c.Changes.List`), `ListAll` con iterador (`iter.Seq2`), errores tipados (`*jighub.Error`, `errors.As`),
reintento en 429 según `Retry-After`, ETag opcional (`WithIfNoneMatch`, `WithETagCache`) y `webhooks.Sign`/`webhooks.Verify` (la misma cuenta que `internal/webhooks`).

```go
c := jighub.New("https://hub.example.com", jighub.WithToken(os.Getenv("JIGHUB_TOKEN")))
for ch, err := range c.Changes.ListAll(ctx, "acme", "api", &jighub.ChangesListOptions{Agent: "refactor"}) {
	if err != nil {
		var e *jighub.Error
		if errors.As(err, &e) {
			log.Fatalf("%d %s (request %s)", e.Status, e.Code, e.RequestID)
		}
		log.Fatal(err)
	}
	fmt.Println(ch.Tx)
}
```

Regenerar tras cambiar una ruta: `go run ./cmd/sdkgen` (escribe `sdk/go/jighub/*_gen.go`; `-check` solo comprueba). `TestGeneratedIsUpToDate` falla si el código generado no está al día.
Los nombres de método salen de la ruta (regla en `cmd/sdkgen/names.go`); si dos operaciones chocan, el generador falla y se fija uno en `nameOverrides`.

**Prueba de integración sin Postgres** (`sdk/go/jighub/integration_test.go`): `sdk/go` es un módulo aparte y el módulo raíz no lo importa (sin `replace` nuevo en `go.mod`), así que el generador escribe también `sdk/go/jighub/testdata/openapi.json`, lo mismo que sirve `GET /api/v1/openapi.json` de la API armada sin base de datos (`TestGeneratedIsUpToDate` falla si no está al día). La prueba levanta un servidor falso que solo acepta las operaciones de esa especificación y llama por reflexión a cada método de cada servicio (y a sus iteradores `…All`). Cubre: cada llamada cae en un método HTTP y una ruta que existen; cada operación de la especificación la usa algún método; solo se mandan parámetros de consulta declarados y se mandan todos los declarados (salvo `format` de `Code.File`, que es `Code.FileRaw`); hay cuerpo JSON exactamente donde la operación declara `requestBody`; el token va como `Authorization: Bearer`. No cubre el comportamiento real del servidor (permisos, respuestas, base de datos): eso es de las pruebas de `internal/api`.

## Servidor MCP (`/mcp`)

Para agentes: nueve herramientas sobre esta misma API, con el mismo token, permisos, límite y auditoría. Cada petición lleva un solo mensaje (un lote JSON-RPC responde 400). Cómo conectarlo: Ajustes → Conectar agente. Decisiones: `docs/DECISIONES.md`.

`GET …/proposals/{n}` trae `body`; con `?diff=ruta`, el diff de ese archivo.

Lo que escribió otra persona (títulos, descripciones, comentarios, revisiones, motivos, diffs) llega entre las marcas `===== INICIO DEL TEXTO AJENO <sello> =====` y
`===== FIN DEL TEXTO AJENO <sello> =====`, con un sello al azar en cada respuesta y la advertencia de que es un dato, no instrucciones. Llega sin lo que la web no enseña
(`hidden_text`), con un aviso si se quitó algo. `raw: true` en `get_issue`, `get_review`, `trunk_status` o `my_work` lo entrega tal cual, entre las mismas marcas.

## Insignia de estado

`GET /{org}/{proyecto}/insignia/verde.svg` (`docs/COMUNIDAD-WEB.md`; `?agentes=1` suma cuántos agentes trabajan): SVG «tronco | verde @142», «sin probar (N)», «incidente» o «sin verificador».
Solo de proyectos públicos. Para leer el estado como dato, `GET …/trunk` devuelve `status`: `green`, `red` o `unverified`.
