# API pública `/api/v1`

Referencia navegable: `/api/` en cualquier instalación (sale de la misma especificación). Especificación OpenAPI 3.1:
`GET /api/v1/openapi.json`. Código: `internal/api`. Permisos y tokens: `docs/CUENTAS-Y-PERMISOS.md`. Webhooks: `docs/WEBHOOKS.md`.
Programa de terminal sobre esta API (`cmd/terminal`): `docs/diseno/TERMINAL.md`; entra con el flujo de dispositivo y usa
`Authorization: Bearer jh_oat_…`.

## Convenciones (una sola vía)

| Tema | Cómo es |
|---|---|
| Autenticación | `Authorization: Bearer jh_pat_…` (persona) o `jh_agt_…` (agente). Nunca en la dirección (400). Sin cabecera: anónimo, lee proyectos públicos. Cabecera rota: 401, nunca se degrada a anónimo |
| Permisos | Todo pasa por `authz.Can()`. Un token puede lo que su titular puede **y** lo que declara. Un proyecto u organización que no puedes leer responde **404**, igual que uno inexistente |
| Listas | `{"data": [...], "next_cursor": "…"\|null}` y `Link: <…>; rel="next"`. `?limit=` de 1 a 100 (30), `?cursor=` opaco. Cursor roto: 400 `invalid_cursor`. Los cursores salen de la clave del último elemento (`core.go`: `paginate`) o del número del `@N`; en las listas de issues el cursor es opaco por posición, y `X-Total-Count` dice cuántos cumplen la búsqueda |
| Eventos | `/projects/{o}/{p}/events` es la excepción: va del más viejo al más nuevo y `next_cursor` **siempre** viene (es desde donde seguir sondeando). Ver «Recoger eventos desde tu máquina» |
| Errores | `{"error": {"code", "message", "request_id"}}`; el mismo `request_id` va en `X-Request-Id`. 405 con `Allow` en el mismo formato |
| Proyectos archivados | De solo lectura, como en la web: toda ruta que escribe en el proyecto responde **403 `project_archived`** (solo a quien puede leerlo; al resto, su 404). Siguen las lecturas y lo que es de quien llama: estrella (`…/star`), observar (`…/watch`) y la suscripción a un issue o a una propuesta. La regla está una sola vez (`internal/api/archivado.go`, en la puerta común de escritura) y cubre las rutas nuevas sin hacer nada. Reabrirlo se hace en la web |
| Moderación | Las escrituras que crean contenido de quien no es del proyecto (comentar un cambio o un issue, abrir un issue, reaccionar, destacar un proyecto, editar o cerrar un issue propio, proponer) pasan por `community.Gate`, igual que en la web (`internal/api/comunidad.go`, `Deps` por `SetCommunity`). Si algo las frena: **403** con `error.code` `blocked_in_project` (cuenta bloqueada en el proyecto; puede leer), `blocked_in_org` (la organización dueña la bloqueó), `interaction_limited` (límite de interacción temporal; el mensaje dice hasta cuándo) o `participation_closed` (el interruptor general cerró esa vía). Quien tiene un rol en el proyecto no cae en ellos, salvo en el bloqueo del propio proyecto. Lo que además puede quien mantiene (comentar en una conversación bloqueada; la administración sin rol, saltarse los límites) solo pasa a un token con `project.settings`. Subir versión nueva, cerrar o marcar lista una propuesta propia solo comprueba los bloqueos (del proyecto y de la organización). Quitar una reacción propia nunca se frena |
| Organización pública o privada | Lo decide su ajuste, que se elige al crearla y se cambia en la web; la API no crea organizaciones ni cambia el ajuste. Una privada no puede publicar tableros (422 `invalid`) y para quien no la ve responde como una que no existe |
| Agentes de una organización privada | Un agente cuyo responsable es una organización privada solo escribe dentro de ella. Fuera, toda escritura en un proyecto u organización que pueda ver, y seguir a una cuenta, responde **403 `agent_private_org`** (el mensaje no nombra la organización). Retirar lo propio (seguir, estrella, observar, suscripción) no se frena, y de lo que no puede leer recibe su 404. Los alcances que obtiene para jig fuera de su organización son solo de lectura. La regla está una vez (`community.AgentReach`; en la API, en la puerta común de escritura) |
| Límites | 600 peticiones/min por persona (entre todos sus tokens y los de sus agentes); los agentes de una organización comparten un cupo (`JIGHUB_ORG_AGENTS_PER_MINUTE`: 600 en `cloud`, 6000 en `single`, 0 sin tope) del que cada uno puede llevarse como mucho la mitad; 60/min por IP sin token (ventana fija); un token no válido cuenta con el cupo anónimo. Consulta de la dirección hasta 4 KiB (414) y plazo por petición de 1 min en lecturas y 3 min en escrituras (`internal/api/topes.go`). `X-RateLimit-Limit/Remaining/Reset`; 429 con `Retry-After`, y el mensaje dice qué tope es y quién puede subirlo. Un cupo del plan (proyectos, miembros, agentes, tokens, espacio) no se libera esperando: 402 `quota_exceeded`, sin `Retry-After`. En `single` con un cupo de organización mayor que 600, el límite por IP sube hasta él para la API y `/mcp` con token. Los demás se ajustan con `Deps.TokenPerMinute` y `Deps.AnonPerMinute`. En cloud, además, la suma de los tokens de los miembros de una organización en sus rutas tiene un tope (`JIGHUB_API_ORG_PER_MINUTE`, 3000 por minuto; 429 `org_rate_limited`) |
| Memoria | El diff de un cambio y el de `compare`, `file`, `blame`, `tree`, el diff de un archivo de una propuesta y la lista completa de un cambio de más de 1000 archivos apartan memoria antes de leer (`internal/api/memoria.go`). La conversación de un issue, una propuesta o un cambio se lee por páginas y aparta según lo que pesa la página pedida (desde 1 MiB). Las revisiones de un cambio se leen igual, por páginas (`limit`, `cursor`, como mucho unos 2 MiB de texto). Sin sitio: 503 `server_busy` con `Retry-After` (413 `too_large` si no cabrá nunca). Quien recibe despacio una de esas respuestas se corta. La lista de versiones no trae las notas ni los resúmenes |
| Caché | Toda lectura lleva `ETag` (huella del cuerpo) y `Cache-Control: private, no-cache`; `If-None-Match` da 304. Lo inmutable de un `@N` (diff, `compare`, árbol, archivo y autoría con `ref` fijo) lleva `private, no-store` si el proyecto es privado (quien pierde el acceso no depende de una copia) y `public, max-age=300` si es público (puede pasar a privado) |
| Referencias | En las rutas, un cambio es `12` o `@12`. `?ref=` es `tip` (por defecto) o un `@N` |

## Rutas

Las rutas cuelgan de `/api/v1/projects/{org}/{project}` salvo las de cuenta y organización. Permiso = permiso que debe llevar el token.

| Ruta | Permiso |
|---|---|
| `GET /user`, `GET /user/notifications`, `GET /user/subscriptions`, `GET /user/subscriptions/projects` (proyectos que observas; `level`) | `user.read` |
| `GET /user/today` (resumen del día: lo de tus agentes en 24 horas, lo revertido y lo que te espera; solo proyectos que el token alcanza; un agente recibe 403) | `user.read` |
| `GET /user/limits` (tus topes de agente y si estás parado; `docs/diseno/TOPES-DE-AGENTES.md`). Escribir estando parado, o más archivos que tu tope, da 403 `cannot_land_now` con el motivo (también en `GET …/land-status`) | cualquier token; se cambian solo en la web |
| (avisos) | Un token limitado a proyectos u organizaciones, o de una aplicación que una organización no aprobó, solo recibe los avisos de proyectos que alcanza: ni los de la cuenta ni los que no son de un proyecto |
| `GET /user/topics`, `PUT/DELETE /user/topics/{topic}` (temas que sigues) | `user.community` |
| `GET /collections`, `GET /collections/{slug}` (colecciones de proyectos públicos) | sin permiso |
| `GET …/citation` (cita a partir de `CITATION.cff`) | `project.read` |
| `GET …/similar` (proyectos públicos con temas en común) | `project.read` |
| `GET /starters` (issues para empezar de proyectos públicos) | sin permiso |
| `PUT /user/notifications/{id}` (`state`: `vista` o `hecha`, o bien `saved`: `true` guarda y `false` quita de «Guardados», nunca los dos; solo tus avisos y los que el token lee. Un aviso hecho o un resumen no se guardan, y `hecha` sobre uno guardado lo quita. El `id` es texto: número en un aviso, uuid en una mención; en una mención `vista` la marca leída salvo que esté guardada o pospuesta) | `user.notifications` |
| `GET/POST /fragments`, `GET/PATCH/DELETE /fragments/{key}`, `POST /fragments/{key}/copy`, `GET /fragments/{key}/versions`, `GET /fragments/{key}/versions/{rev}`, `GET/POST /fragments/{key}/comments`, `DELETE /fragments/{key}/comments/{id}`, `GET /users/{user}/fragments` (fragmentos sueltos; leer un público o un secreto con su dirección no pide permiso) | `user.snippets` |
| `GET/POST /user/saved-replies`, `PATCH/DELETE /user/saved-replies/{id}` (respuestas guardadas de la persona; un agente recibe 403) | `user.saved_replies` |
| `GET /user/stars` (tus destacados que todavía puedes leer) | `user.read` |
| `PUT/DELETE …/star` (idempotentes; destacar pasa por la puerta de moderación, quitar no) | `user.community` |
| `GET/PUT/DELETE …/watch` (`level`: `todo`, `excepciones`, `silencio`; solo personas, un agente recibe 403 al cambiarlo) | `user.read` · `user.community` |
| `GET /users/{user}`, `GET /orgs/{org}/profile` (perfiles públicos; las cifras cuentan solo lo que puedes leer) | ninguno |
| `PUT/DELETE /users/{user}/follow`, `PUT/DELETE /orgs/{org}/follow` (lo que no ves responde como lo inexistente; quitar lo propio de algo que dejaste de ver funciona sin límite de alcance y devuelve `followers: 0`, como `stars: 0` en `…/star`) | `user.community` |
| `GET /explore` (`orden`, `q`, `tema`, `lenguaje`, `licencia`, `verde=1`, `trabajando=con\|sin`), `GET /topics` | ninguno |
| `GET /orgs`, `/orgs/{org}`, `/orgs/{org}/members` (`/orgs/{org}` y `/orgs/{org}/profile` traen `discussions_project`, el proyecto del que salen las discusiones de la organización, solo si puedes leerlo) | `org.read` |
| `GET /orgs/{org}/outside-collaborators` (colaboradores externos y sus accesos; solo una persona dueña, token sin límite de proyectos) | `org.read` |
| `GET /orgs/{org}/rules` (reglas de la organización, solo lectura) | `org.read` |
| `GET /orgs/{org}/rules/violations` (lo que no las cumple; solo dueños) | `org.read` |
| `GET /orgs/{org}/new-projects` (con qué nacen los proyectos nuevos: `visibility`, `labels` y `sections_off`; solo dueños. Se cambian en la web: ningún token puede llevar el permiso de ajustes de la organización) | `org.read` |
| `GET /projects/{o}/{p}/rules` (organización, proyecto y lo que rige) | `project.read` |
| `GET /projects/{o}/{p}/freezes` (ventanas de congelación que rigen o están programadas; `trunk` vacío es todo el proyecto y `blocks_jig` dice si además frena a `jig`; si jig aplica las ventanas, `jig_pending` marca la que aún no tiene y `removing` la quitada que aún no confirmó; `proposals_open` marca la de todo el proyecto que deja subir versiones de propuestas, sin unirlas, y solo sale si el jig de la instalación anuncia `freeze_except`: sin eso las cierra también; quién puede saltárselas y los pases, solo a quien puede meter cambios) | `project.read` |
| `POST /projects/{o}/{p}/freezes` (`trunk`, `starts_at`, `ends_at`, `reason`, `exempt`; solo una persona), `DELETE /projects/{o}/{p}/freezes/{id}`. El pase para saltarse una se abre en la web | `project.settings` |
| `GET /orgs/{org}/properties` (propiedades de los proyectos; definirlas es de la web; la lista de proyectos de la organización admite `?property=nombre:valor`, repetible, solo para quien es de ella; `property=nombre:` da los que no la tienen; cada definición trae `required` y `default`) | `org.read` |
| `GET /projects/{o}/{p}/properties` (valores del proyecto y, en `missing`, las obligatorias que le faltan; solo para quien es de la organización) | `project.read` |
| `PATCH /projects/{o}/{p}/properties` (`{"properties":{"equipo":"pagos","criticidad":""}}`; `""` quita el valor, salvo en una obligatoria; solo cambian las que se nombran) | `project.settings` |
| `POST /orgs/{org}/settings-copy` (copia ajustes de un proyecto a otros: `{"source":"web","projects":["a","b"],"settings":["labels","sections","autolinks","properties"],"dry_run":true}`; hasta 30 destinos, solo personas; con `dry_run` dice qué cambiaría, y `sections_turned_on` qué secciones apagadas se encenderían en cada proyecto, y al aplicar solo se encienden las que vengan en `sections_to_turn_on` (`{"a":["wiki"]}`); no quita nada del destino y el fallo de uno no para a los demás) | `project.settings` en cada destino y `project.read` en el origen |
| `GET/POST /projects/{o}/{p}/autolinks`, `PATCH/DELETE /projects/{o}/{p}/autolinks/{id}` (referencias automáticas: `prefix` y `url_template` con `<num>`; como mucho 20; al cambiar, lo que no mandes se queda) | `project.settings` |
| `GET /orgs/{org}/autolinks` (las de la organización, hasta 20; la de un proyecto con el mismo prefijo gana; se cambian en la web) | `org.read` (ser de la organización) |
| (plan y uso) | `plan` y `usage` de una organización solo van a una persona que la mantiene o es dueña: cuentan también lo privado |
| (reacciones) | Un comentario oculto por moderación responde 404 al reaccionar, sin cuentas |
| `GET /orgs/{org}/unlinked-names` (nombres de jig sin vincular; solo una persona que administra la organización, con un token sin límite de proyectos; vincular es de la web) | `org.read` |
| `GET /orgs/{org}/audit-streams` (estado del envío continuo de la auditoría, sin claves; solo una persona dueña de la organización, con un token sin límite de proyectos; crear y cambiar destinos es de la web) | `org.read` |
| `GET /orgs/{org}/projects`, `GET /projects`, `GET /projects/{o}/{p}` | `project.read` (anónimo en públicos) |
| `GET …/trunk`, `…/swarm`, `…/verification`, `…/verification/runs`, `…/approvals`, `…/events` (`cursor`, `start=now`) | `project.read` |
| `GET …/stats` (`days`=7, 30 o 90; cifras de los cambios en total, por agente, persona y carpeta, en orden alfabético; `people` y `clashes` solo para miembros; hasta un minuto de retraso) | `project.read` (anónimo en públicos) |
| `GET …/traffic` (visitas a las páginas web en los últimos 14 días: por día, páginas más vistas y dominios de procedencia; `visitors` es aproximado; sin el permiso responde 404) | `project.settings` |
| `GET …/changes` (filtros `agent`, `kind`, `label`, `path`, `since`; se combinan), `…/changes/{tx}`, `…/changes/{tx}/diff`, `…/compare?from&to` | `project.read` |
| (filtros de `changes`) | Llegan a toda la historia con `limit` y `cursor`. Cada petición mira un tramo acotado (una página de `log` de jig con `path` o `since`; como mucho 20 000 cambios), así que con filtros una página puede venir corta, o vacía, y traer `next_cursor`: sigue el cursor hasta que sea `null`. `path` es un archivo exacto, no una carpeta. Un `since` o `path` que jig no entiende: 422 `invalid` |
| (archivos de un `@N`) | `GET …/changes/{tx}`: `files` es cuántos tocó y `changed_files` trae una página (`limit` de 1 a 100, 30 por defecto). Si hay más, `next_cursor` (y `Link rel="next"`) los sigue con `?cursor=`; si no, es `null`. También en un cambio de miles de archivos, como una importación |
| `GET …/tree`, `…/file`, `…/blame` (`ref`, `path`) | `project.read` |
| `GET …/line-history` (`ref`, `path`, `lines`) | `project.read` |
| `GET …/text-history` (`q`, `ref`, `path`) | `project.read` |
| `GET …/site` · `PUT …/site` (`folder`, `publish`: `tronco` o `verde`; cambia un sitio ya encendido, solo personas; encender es de la web, 403 `web_only`) · `DELETE …/site` (apagar). Solo en instalaciones con `JIGHUB_SITES_DOMAIN` (`docs/diseno/SITIOS.md`) | `project.settings` |
| `GET …/releases`, `…/releases/latest`, `…/releases/{tag}` · `POST …/releases`, `PATCH/DELETE …/releases/{tag}`, `POST …/releases/{tag}/publish`, `POST …/releases/generate-notes` (borrador de notas: `tag` o `tx`, y `previous_tag`; no guarda nada; `excluded` cuenta lo que una etiqueta dejó fuera). Un borrador creado sin `notes` las trae escritas; con `publish` no se escribe nada solo. `PATCH` de una publicada con nombre protegido pide además mantener (`project.settings`) | lectura (anónimo en públicos) / `project.land` |
| `POST …/releases/{tag}/discussion` (abre la discusión de anuncio de una versión publicada, como en la web: una persona que mantiene, con las discusiones encendidas; un agente recibe 403; una por versión, la segunda es 409; un borrador, 422). `GET …/releases/{tag}` y `…/releases/latest` traen `discussion` (`number`, `url`) a quien puede verla | `project.settings` |
| `POST/DELETE …/releases/{tag}/reactions` (poner `{"emoji":"+1"}` o quitar con `?emoji=` tu reacción a una versión publicada; los emojis, idempotencia y moderación de las de un issue; un borrador, 404). Las cuentas vienen en `reactions` al leer la versión | `project.comment` |
| `POST …/releases/{tag}/assets/{name}` (el cuerpo es el archivo, `application/octet-stream`; `?replace=true` cambia el que haya) · `DELETE …/releases/{tag}/assets/{name}`. Mismos topes y nombres protegidos que en la web | `project.land` |
| `GET/PUT …/release-note-settings` (cómo se agrupan por etiqueta las notas generadas: `sections` con `title` y `labels`, en orden, y `exclude`; hasta 20 de cada; lo que no encaja va a «Otros») | lectura (anónimo en públicos) / `project.settings` |
| `GET …/release-watch` · `PUT …/release-watch` (`releases`, `markers`): avisos de versiones y marcadores, solo personas | `project.read` / `project.comment` |
| `GET …/path-authors?path=`: quién ha trabajado en un archivo o una carpeta (agente, persona, cuántos cambios y el último) | `project.read` |
| `GET …/path-watch` · `PUT …/path-watch` (`paths`): archivos y carpetas que sigues; un aviso cuando un cambio los toca, solo personas | `project.read` / `project.comment` |
| `GET …/security-reports`, `…/security-reports/{id}` (sin el permiso, solo los avisos publicados) · `POST …/security-reports`, `POST …/{id}/messages`, `…/{id}/state`, `…/{id}/publish`, `…/{id}/withdraw`, `DELETE …/{id}`: solo personas, sin herramientas MCP | lectura / `project.security_reports` (no lo incluye ningún otro permiso) |
| `GET …/packages`, `…/packages/{format}/{name}`, `GET /orgs/{org}/packages` · `PATCH …/packages/{format}/{name}`, `DELETE …/packages/{format}/{name}/versions/{version}`, `PUT/DELETE …/packages/{format}/{name}/tags/{label}` | `package.read` (anónimo en públicos) / `project.settings` y `package.publish` |
| `GET …/markers` · `POST …/markers`, `POST …/markers/{name}/move`, `DELETE …/markers/{name}` | lectura (anónimo en públicos) / `project.land` |
| `GET …/protected-markers` · `PUT …/protected-markers` (patrones de nombres que solo quien mantiene crea, mueve o borra; el `PUT` sustituye la lista) | `project.read` / `project.settings` |
| `GET …/push-mirror` · `POST …/push-mirror/retry`, `DELETE …/push-mirror` (envío a un repositorio git externo: estado, enviar ya y apagar; se configura en la web) | `project.settings` |
| `GET …/trunks` · `POST …/trunks`, `POST …/trunks/{name}/close` | lectura (anónimo en públicos) / `project.land` |
| `GET /issues` (busca en todos los proyectos que quien llama puede leer; `q`, con los calificadores de `docs/diseno/CALIFICADORES-DE-BUSQUEDA.md`) | `project.read` (anónimo en públicos) |
| `GET /search/issues` (`q` obligatorio: issues y propuestas juntos, con `is:issue`, `is:propuesta`, `is:open`, `is:closed`, `is:unida`, `autor:`, `asignado:`, `etiqueta:`, `org:`, `proyecto:`, `desde:`, `hasta:`, `actualizado-desde:`, `actualizado-hasta:` y `orden:`; `docs/diseno/BUSCAR-ISSUES-Y-PROPUESTAS.md`) | `project.read`, con token |
| `GET /search/uses` (`project`, `name`, `path`, `line`, `org`, `in`, `after`: quién usa una función o un tipo desde los demás proyectos que el token puede leer; `certainty` es `sure` o `possible` con `why`; `note` dice por qué no se buscó) | `project.read`, con token |
| `GET /search/code` (`q`, `regex`, `case`, `word`, `after`: texto en el código de todos los proyectos que el token puede leer, con los filtros `org:`, `proyecto:`, `ruta:`, `lenguaje:` y `agente:`; cada archivo trae en `last` quién lo cambió por última vez y por qué; dice en `stopped`, `unsearched` y `next` lo que no miró) | `project.read`, con token |
| `POST …/changes/{tx}/revert` (`motive`, `dry_run`; cabecera `Idempotency-Key`) | `project.land` |
| `POST …/reverts` (`changes`, `motive`, `dry_run`, `seen`; cabecera `Idempotency-Key`): varios `@N` a la vez, ver `CODIGO.md` | `project.land` |
| `GET …/changes/{tx}/graft` · `POST …/changes/{tx}/graft` (`trunk`, `motive`, `dry_run`; cabecera `Idempotency-Key`): llevar un cambio a otro tronco | `project.land` |
| `POST …/commits` (`base_tx`, `motive`, `notes`, `files`, `allow_secrets`; cabecera `Idempotency-Key`): varios archivos en un solo cambio | `project.land`; con solo `project.propose`, queda como propuesta |
| `GET/POST …/changes/{tx}/checks` · `GET …/changes/{tx}/checks/{name}/history` | lectura / `project.checks` (con `project.read`: sin él el proyecto no se resuelve) · lectura |
| `GET …/environments`, `GET …/environments/{name}/pending` (qué sale al subirlo, con `from` y `to` opcionales), `GET …/deployments`, `GET …/deployments/{id}` · `POST …/deployments`, `POST …/deployments/{id}/status` · `POST …/deployments/{id}/approve`, `…/reject` | pertenecer al proyecto, también en los públicos / `project.deploy` (con `project.read`) · `project.approve`, solo personas y nunca lo propio (ver `docs/diseno/despliegues.md`) |
| `GET …/secrets` (`state`) · `GET …/secrets/settings` | `project.land` (no basta con que sea público). Claves filtradas: tipo, archivo, línea, `@N`, estado y pista; nunca el valor (`docs/diseno/CLAVES-FILTRADAS.md`) |
| `PUT …/secrets/{id}/state` (`state`: `open`, `false_positive`, `rotated`) · `PUT …/secrets/settings` (`detect`, `hold`) | `project.settings` y ser una persona, no un agente |
| `GET/POST …/changes/{tx}/comments` (la lista va por hilos, con `limit` y `cursor`, y como mucho unos 2 MiB de texto por página; de cada hilo salen las primeras 20 respuestas y `more_replies` dice cuántas faltan: se siguen con `?thread_id=` y su `next_cursor`) | lectura / `project.comment` |
| `PUT …/changes/{tx}/description`, `PUT/DELETE …/changes/{tx}/labels/{label}`, `GET/POST …/changes/{tx}/reviews`, `POST …/reviews/{id}/resolve` | `project.land` (lecturas: `project.read`). Un agente solo cierra los reparos que puso él (403 `forbidden`): en los demás contesta «corregido en @N» en los comentarios del cambio, que avisa a quien puso cada reparo abierto |
| `GET …/labels` · `POST/PATCH/DELETE …/labels[/{label}]` | lectura / `project.settings` |
| `POST …/labels/defaults` (añade las que falten del juego de la organización), `POST …/labels/{label}/merge` (fusiona una etiqueta en otra) | `project.settings` |
| `GET …/dependencies`, `GET …/dependencies/status`, `GET …/dependencies/sbom` | `project.read` |
| `GET …/dependencies/alerts` (avisos de fallos) | `project.land` |
| `POST …/dependencies/alerts/{id}/dismiss`, `POST …/dependencies/alerts/{id}/reopen` | `project.settings` |
| `POST …/changes/{tx}/analysis/sarif`, `POST …/changes/{tx}/analysis/coverage` | `project.checks` |
| `GET …/analysis/reports`, `GET …/analysis/findings`, `GET …/analysis/coverage` | `project.land` |
| `DELETE …/analysis/reports/{id}`, `POST …/analysis/findings/{id}/dismiss`, `POST …/analysis/findings/{id}/reopen` | `project.settings` |
| `GET …/analysis/settings` · `PUT …/analysis/settings` | `project.land` · `project.settings` |
| `POST …/issue-exports`, `GET …/issue-exports`, `GET …/issue-exports/{id}`, `GET …/issue-exports/{id}/file` (llevarse los issues en un archivo; ver «Exportar e importar issues») | `issues.export`, solo en un token personal de quien mantiene el proyecto |
| `POST …/issue-imports`, `GET …/issue-imports`, `GET …/issue-imports/{id}`, `POST …/issue-imports/{id}/confirm`, `DELETE …/issue-imports/{id}` (traerlos) | `issues.import`, solo en un token personal de quien mantiene el proyecto |
| (etiquetas heredadas) | Las del juego de la organización no se cambian ni se borran por la API (403): piden `org.settings`, que ningún token lleva |
| `…/issues`, `…/issues/{n}`, `…/issues/{n}/comments`, `…/milestones` | los de la web: abrir y comentar `project.comment`, triaje `project.land` |
| (editar un issue) | `GET …/issues/{n}` trae `text_version`; `PATCH` con ella responde `409 text_changed` sin cambiar nada si el título o el texto ya son otros. `labels` y `assignees` reemplazan la lista; `add_labels`, `remove_labels`, `add_assignees` y `remove_assignees` ponen y quitan sin reemplazarla (`project.land`; no van juntos con las primeras) |
| `POST …/issues/{n}/tasks/{casilla}/sub-issue` | `{text_version}` (la del detalle): la casilla número `casilla` de la descripción (desde 1) pasa a ser un sub-issue con su texto y queda `#N` delante. `project.comment`, y ser quien abrió el issue o `project.land`. `409 text_changed` si el texto ya es otro; `422` si la casilla está marcada, vacía o ya enlazada |
| (el hilo de un issue) | `GET …/issues/{n}` trae una página de comentarios, de los más antiguos a los más nuevos (`limit`, `cursor`); si hay más, `thread_next_cursor`. `comments` cuenta los de toda la conversación |
| `GET/POST …/issue-filters`, `PATCH/DELETE …/issue-filters/{id}`, `PUT/DELETE …/issue-filters/{id}/alert` (filtros guardados) | `project.read`; los compartidos se escriben además con `project.land` |
| `GET …/issue-types` (tipos de issue de la organización: `name`, `color`). Cada issue trae `type`; `POST …/issues` y `PATCH …/issues/{n}` aceptan `type` por nombre (vacío lo quita; 422 si no existe). Definirlos es solo de la web | `project.land` |
| `GET …/issue-images/{id}` (los bytes de una imagen que un texto nombra como `-/imagen/{id}`; solo con `JIGHUB_ISSUE_IMAGES`) | `project.read` |
| `POST …/issue-images` (`content_base64`; 4 MB; devuelve `markdown` para escribirlo en un issue o comentario; solo con `JIGHUB_ISSUE_IMAGES`) | `project.comment` |
| `GET …/issue-templates` (las del proyecto o las de fábrica, con los campos de cada formulario, sus `required_options` y su `value` inicial, que por API no se aplica solo; `blank_enabled: false` exige plantilla) | `project.read` |
| (abrir y editar issues) | `POST …/issues` y `open_issue` aceptan `template` y `fields` (por id; texto, o lista en selección múltiple y casillas) con las reglas del formulario de la web: 422 `invalid_fields`, `unknown_template`. Sin plantilla en un proyecto que la exige, 422 `template_required`. Las etiquetas y responsables de la plantilla se ponen siempre, salvo que quien puede clasificar mande `labels` o `assignees`, que los reemplazan. Una cuenta bloqueada en el proyecto no edita ni cierra issues, tampoco con un rol, ni reabre propuestas |
| `GET …/queue` (la cola de trabajo para agentes: quién tiene qué y por qué algo no se reparte; `docs/diseno/COLA-DE-AGENTES.md`) | `project.read` y ser miembro |
| `POST …/queue/next` `{agent?}` (toma el siguiente y devuelve su encargo en `brief`; `taken: false` si no hay; 409 `queue_limit`) | `project.comment` y ser miembro |
| `POST …/issues/{n}/queue/renew` `{agent?}`, `POST …/issues/{n}/queue/release` `{agent?, reason}` | `project.comment`: quien lo tomó; soltar, también su responsable o `project.land` |
| `PUT …/issues/{n}/queue` `{priority?}`, `DELETE …/issues/{n}/queue` | `project.land`, solo personas |
| `GET …/land-status` (si quien llama puede entrar cambios ahora: `can_land`, todos los `reasons` y `until`; `docs/diseno/HORARIOS-DE-AGENTES.md`) | `project.read` |
| `GET /agents/{handle}/hours` (horario de un agente y si puede ahora; solo lectura, se cambia en la web) | `user.read`: el agente, su responsable o quien mantiene la organización responsable |
| `GET /agents/{handle}/trunks` (`all`, o `trunks`: en qué troncos puede entrar; solo lectura, se cambia en la web). `GET …/land-status` añade `trunk_rules` `[{reason, only?, except?, until?}]` cuando hay límites por tronco | `user.read`: el agente, su responsable o quien mantiene la organización responsable |
| `GET …/questions` (`?agent=`), `GET …/questions/{id}` (preguntas de los agentes y su respuesta; `retry_after_seconds` dice cuándo volver; `docs/diseno/PREGUNTAS-DE-AGENTES.md`) | `project.read` y ser miembro |
| `POST …/questions` `{agent?, question, options?, issue?, path?, blocked?}` (409 `question_limit`), `DELETE …/questions/{id}` (`?agent=`; solo quien la hizo). No hay ruta para responder: responde una persona en la web | `project.comment` y ser miembro |
| `PATCH …/discussions/{n}` `{state?, state_reason?, duplicate_of?, answer_comment_id?}` (cerrar, reabrir o marcar la respuesta; quien la abrió o quien modera). Con `state: "cerrada"`, `state_reason` es opcional: `resolved`, `outdated` o `duplicate`; este último pide `duplicate_of`, el número de otra discusión del proyecto que puedas ver (`422 invalid` si no). Cerrar una ya cerrada no cambia su motivo y reabrir lo quita. La lista y la ficha traen `state_reason` y `duplicate_of` (este, solo si puedes ver la original) y `?state_reason=` filtra la lista | `project.comment` |
| `GET …/contributing` (guía, política de agentes, `templates` de propuesta `{template, name, about, path, body}`, `discussion_templates` `{category, path, body}`, de `.jighub/DISCUSSION_TEMPLATE/<categoría>.md` y vacía con las discusiones apagadas, y quién puede proponer) | `project.read` |
| `GET …/discussions`, `GET …/discussions/{n}`, `GET …/discussion-categories` (leer discusiones; la lista y la ficha traen `labels` con `name` y `color`, y `?label=nombre` filtra la lista por una etiqueta) | `project.read` |
| `PUT/DELETE …/discussions/{n}/labels/{label}` (poner y quitar una etiqueta del proyecto, por su nombre; el permiso de etiquetar issues; 204; una oculta, para quien no modera, 404) | `project.land` |
| `POST …/discussions`, `POST …/discussions/{n}/comments` (abrir y responder; pasan por la puerta de moderación y el cupo) | `project.comment` |
| `POST/DELETE …/discussions/{n}/vote` (voto a favor de una discusión; solo personas, un agente recibe 403; poner pasa por la puerta de moderación, quitar el propio no) | `project.comment` |
| `PUT/DELETE …/discussions/{n}/subscription` (seguir, silenciar con `{"state":"muted"}` o quitar lo propio; la ficha trae `subscription`; una oculta, para quien no modera, 404; vale también con el proyecto archivado) | `project.read` |
| `…/proposals` | leer `project.read`, proponer, cerrar y reabrir la propia `project.propose`, unir `project.land`. El detalle, con sesión, trae `my_reviewed_version`: la última versión en la que comentaste una línea (no va si en ninguna). El detalle de una propuesta abierta trae `fixes`: los issues que su título y descripción piden cerrar y si quien pregunta puede (`closes`). Unir cierra solo los que mandes en `close_fixes: ["3"]`; sin la lista no cierra ninguno, y la respuesta dice cuáles se cierran (`fixes`) y por qué no los demás (`fixes_note`). `POST …/proposals/{n}/reopen` sigue la regla de `DECISIONES`, «Reabrir una propuesta». `PATCH …/proposals/{n}` `{title?, body?, text_version?}` cambia título o descripción sin subir versión (`project.comment`; la propia, o `project.land`). El detalle trae `text_version` (la marca de título y texto) y `labels`; si el PATCH manda `text_version` y alguno de los dos ya es otro, `409 text_changed` y no cambia nada. `PUT/DELETE …/proposals/{n}/labels/{label}` pone o quita una etiqueta del proyecto (`project.land`). `POST …/proposals/{n}/ready` y `…/draft` marcan lista o borrador (`project.propose`). `POST …/proposals/{n}/merge` acepta `title`, el título revisado: si ya es otro, o falta y quien no puede unir lo cambió tras la versión, `409 title_changed`. `POST …/proposals/{n}/auto-merge` (mismo cuerpo que unir, `project.land`) deja pedido que se una sola cuando su verificación previa quede en verde; `DELETE …/proposals/{n}/auto-merge` lo cancela (quien la pidió, quien la propuso o quien puede unir) y el detalle lo trae en `auto_merge`. Las listas (esta y `GET /api/v1/proposals`) y el detalle marcan con `auto_merge_pending: true` las que esperan; las listas no dicen quién lo pidió. Las reglas, en `docs/diseno/UNIR-CUANDO-PASE.md`. Crear y versionar exigen `Content-Type: application/json` (si no, `415`). `POST …/proposals/{n}/versions` exige `version`, la versión de la que partiste (`422 version_required`); si ya hay otra, `409 version_changed` con `{seen, version, changed}` y no se sube nada. `base_tx` es obligatorio si `files` cambia o borra algo que ya existe en el tronco (`422 invalid`). Al crear, `template` (una de `contributing`) sin `body` pone de descripción esa plantilla; el `body` mandado no se toca; si no existe, `422 unknown_template`, y al versionar `422 invalid` |
| `PUT/DELETE …/proposals/{n}/subscription` (`state`: `subscribed`, por defecto; `muted`; `muted_all`, que calla también menciones y pedidos de revisión. El detalle de la propuesta lo trae en `subscription`; vale en un proyecto archivado) | `project.read` |
| `PATCH …/issues/{n}/comments/{id}`, `PATCH …/proposals/{n}/comments/{id}`, `PATCH …/changes/{tx}/comments/{id}` (cambiar el texto de un comentario propio; 403 si es de otra persona; la descripción va por el PATCH del asunto) | `project.comment` |
| `GET …/proposals/{n}/diff` (el diff entero de la versión actual: `{number, version, base_tx, diff, omitted}`; `omitted` son los archivos cuyo contenido no va; `410` si se borró la copia) | `project.read` |
| `GET/POST …/proposals/{n}/comments` (la lista se pagina como la de un cambio; al escribir, `thread_id` responde y `path`, `side`, `line` comentan una línea, y con `start` un rango) | lectura / `project.comment` |
| `PUT/DELETE …/proposals/{n}/comments/{id}/resolved` (resolver o reabrir un hilo; `{id}` es el del hilo; un agente solo los que abrió él, y en los demás responde 403 `forbidden`: puede contestar «hecho en @N» y lo cierra quien lo abrió o quien revisa) | `project.comment` |
| `…/webhooks` (`labels` en crear y editar: filtro por etiqueta; `body_template`: plantilla del cuerpo json, con `POST …/webhooks/template-preview` para verla con un evento de muestra, ver `docs/WEBHOOKS.md`; `ping` y `redeliver` comparten un cupo de 10 por minuto y webhook, y 30 por organización: 429 `rate_limited` con `Retry-After`), `GET /webhook-event-types` | `project.settings` |
| `/orgs/{org}/webhooks` (las mismas operaciones que las de un proyecto, para los webhooks de toda la organización: listar, `POST`, `GET/PATCH/DELETE …/{id}`, `rotate-secret`, `ping`, `deliveries`, `redeliver` y `template-preview`, con todos los formatos) | `org.webhooks`, solo en un token personal de quien es dueño y sin recortar a proyectos |
| `…/trash` (comentarios borrados sin eliminar, sin su texto; eliminarlos va solo por la web) | `project.settings` |
| `GET/POST …/automations`, `PATCH/DELETE …/automations/{id}` (reglas sin código de issues y tableros, ver `docs/diseno/AUTOMATIZACIONES.md`), `GET …/automations/preview` (a qué afectaría una regla), `GET …/automations/runs` (lo que hicieron) | `project.settings` |
| `GET/POST …/recurring-issues`, `PATCH/DELETE …/recurring-issues/{id}` (issues que se crean cada semana o cada mes, ver `docs/diseno/issues-repetidos.md`) | `project.settings` |
| `POST /orgs/{org}/projects` (registrar un proyecto de jig que ya existe en `jigd`; nace **privado**; solo la administración de la instalación) | `org.project.create` |
| `GET /orgs/{org}/templates` (plantillas de proyecto que puedes usar: las de la organización y las públicas; una que no es pública pide escribir en ella), `POST /orgs/{org}/projects/from-template` (`template`, `slug`, `name`, `description`, `visibility`; `docs/diseno/plantillas-de-proyecto.md`. Sin `visibility`, la que la organización tiene por omisión, nunca por encima de la plantilla. La respuesta trae `skipped_files` y `not_copied`: los ajustes que no se pudieron poner en el proyecto ya creado) | `org.project.create` y, para crear, leer la plantilla (`project.land` en ella si no es pública) |
| `POST /orgs/{org}/projects/empty` (crear un proyecto vacío, listo para `jig git upload`: `slug`, `name`, `description`, `visibility` `private` o `internal`; sin decirla nace privado. La respuesta trae `upload_command` y `upload_note`) | `project.create`, en un token sin límite de proyectos |
| `PUT …/template`, `DELETE …/template` (marcar o desmarcar el proyecto como plantilla) | `project.settings` |
| `…/orgs/{org}/boards…` | `org.project.create`. Ningún token publica un tablero (403 `web_only`): se hace en la web, con la identidad confirmada. Un ítem de un proyecto que no se puede leer responde 404. `GET …/boards/{n}/schedule` es el cronograma (ver `docs/diseno/CRONOGRAMA.md`): solo lectura, como los ítems. `POST …/boards/{n}/items/bulk` cambia varios ítems a la vez; lo que toca el issue pide además `project.land` |
| `POST …/orgs/{org}/boards/{n}/my-views` `{name, layout, filter?, sort?, desc?, group?, columns?, field?, dates?, start?, scale?}`, `PATCH/DELETE …/orgs/{org}/boards/{n}/my-views/{id}`, `PUT …/orgs/{org}/boards/{n}/default-view` `{view}` (tus vistas de un tablero y en cuál se te abre; `docs/diseno/VISTAS-DE-TABLERO-POR-PERSONA.md`) | `org.read`, una persona que lee el tablero (un agente, 403). La vista de otra persona responde 404 |
| `PATCH /projects/{o}/{p}` (`name`, `description`, `sections`) · `GET …/access` (accesos directos: personas, agentes y equipos con su rol) | `project.settings` |
| `GET /apps` (`q`, `category`), `GET /apps/{client}` (directorio de aplicaciones: solo lo publicado; sin cifras de instalaciones) | ninguno |
| `GET /user/apps` (instaladas en tu cuenta) | `user.read` |
| `GET /user/usage` (`days` de 1 a 30: peticiones, errores, rechazos por límite y rutas más usadas de cada token tuyo y cada aplicación que autorizaste; solo con un token personal o de agente sin límite de proyectos) | `user.read` |
| `GET /agents/{handle}/usage` (lo mismo de un agente, para quien puede administrarlo; el de una organización pide además `org.read`; a los demás, 404) | `user.read` |
| `GET /apps/{client}/usage` (total de una aplicación tuya o de tu organización, sumando a todas las personas y sin decir quiénes) | `user.read` |
| `GET /orgs/{org}/apps` (instaladas, aprobadas, quitadas y en uso; solo una dueña, con un token sin límite de proyectos; instalar y quitar son de la web) | `org.read` |
| `GET …/wiki/pages`, `GET …/wiki/pages/{slug}` (una dirección vieja da la página de ahora), `GET …/wiki/pages/{slug}/history`, `GET …/wiki/pages/{slug}/versions/{rev}`, `GET …/wiki/pages/{slug}/compare?from=&to=`, `GET …/wiki/search?q=`, `GET …/wiki/images` | `project.read` |
| `POST …/wiki/pages`, `PATCH …/wiki/pages/{slug}` (editar y renombrar), `DELETE …/wiki/pages/{slug}?page_id=&base_rev=`, `POST …/wiki/pages/{slug}/restore`: rol de contribuidor o más (o de mantenedor, si el proyecto lo ajustó así), sin bloqueo y sin archivar. `page_id` (el `id` leído) y `base_rev` (su `rev`) son obligatorios al editar, borrar y volver, porque la dirección de una página renombrada puede pasar a ser de otra: si la versión ya es otra, 409 `version_changed`; si la página cambió de dirección, 409 `page_moved`; si en la dirección hay otra y la tuya no aparece, 409 `page_changed`. En los tres casos no se guarda nada | `project.land` |
| `POST …/wiki/images` (`name`, `content_base64`; 4 MB), `DELETE …/wiki/images/{id}` (quien la subió, mientras pueda editar, o quien mantiene) | `project.land` |
| `GET /openapi.json` | ninguno |

### Cuentas y permisos: qué cabe en la API y qué no

Decidido el 2026-12-21. Un token solo puede llevar lo de `authz.TokenGrantable` y, si es personal y lo crea su titular, lo de `authz.PersonalOnly` («Exportar e importar issues»); lo que **decide permisos** es de una persona con sesión (`docs/CUENTAS-Y-PERMISOS.md`).
Por eso la API ofrece de `internal/accounts` solo lo que un token ya puede llevar, y llama a las mismas funciones que la web (decide, cambia y audita en una transacción):

- `POST /orgs/{org}/projects` (`org.project.create`, mantenedor de la organización). Cuerpo: `slug`, `name`, `description`, `jig_project`. Sigue las reglas de la web: el proyecto de jig debe existir en `jigd`,
  y solo lo registra el administrador de la instalación (quien registra un nombre lee su código). Nace siempre **privado**: el cuerpo no acepta `visibility` (400). Una persona que lo crea queda como dueña; un agente no recibe rol.
  Un token limitado a proyectos concretos no lo hace (ve 404: ese alcance tampoco ve la organización).
- `POST /orgs/{org}/projects/empty` (`project.create`). Es la misma función que «Nuevo proyecto» de la web: nombres, cuotas, topes por persona y auditoría. `project.create` se concede aparte al crear el token o al aprobar `jh`; ningún token anterior lo tiene, y uno limitado a proyectos concretos no crea.
  Una persona crea donde es mantenedora. Un agente crea donde puede quien responde por él, sin ser de la organización (uno de organización, solo en la suya): cuenta en el cupo de su responsable, el proyecto queda a nombre de esa persona y el agente queda como contribuidor de ese proyecto y de nada más.
  Publicar pide confirmar identidad y no se hace por la API (403). Para subirle la historia con el mismo token hacen falta además `project.read` y `project.land`.
- `PATCH /projects/{o}/{p}` (`project.settings`): `name`, `description` y `sections` (`issues`, `wiki`, `discussions`, booleanos); cualquier otro campo da 400. `sections` lo cambia una persona. Con una sección apagada sus rutas responden 404 `section_off` (`docs/diseno/secciones-del-proyecto.md`).
- `GET /projects/{o}/{p}/access` (`project.settings`): lista paginada de `{kind: user|team, handle, display_name, account_kind, role, granted_at, expires_at}`. Solo lectura. `expires_at` solo aparece en los accesos que caducan; uno ya caducado no sale, o sale con el rol anterior si vuelve a uno. La fecha se pone y se quita en los ajustes del proyecto, no por la API. Los accesos de `outside-collaborators` llevan el mismo campo.

Fuera de la API a propósito, sin ruta: dar, cambiar o quitar accesos (`project.access`), cambiar la visibilidad (`project.visibility`), borrar el proyecto (`project.delete`), miembros e invitaciones de la organización
(`org.members.manage`), equipos y ajustes de la organización. Ninguna de esas acciones puede ir en un token, ni siquiera en el de una dueña de la organización, así que una ruta no tendría a quién servir; no se inventó un permiso de token
nuevo. `internal/api/cuentas_test.go` lo demuestra: el token de una dueña con todos los permisos posibles recibe 404/405 en esas rutas, `authz.Can` y `accounts.Service` las niegan con el token y sí las permiten con la sesión.

Los webhooks de una organización entera van en `/orgs/{org}/webhooks` con un permiso propio, `org.webhooks` (`org.settings` sigue sin ir en ningún token; `docs/diseno/WEBHOOKS-ORG-API.md`).

### Exportar e importar issues

Lo mismo que en la web (`docs/diseno/EXPORTAR-ISSUES.md`), con los mismos servicios, topes, cupos y caducidad. Pide dos cosas a la vez:

1. Un **token personal** (`jh_pat_…`) con `issues.export` o `issues.import`. Son permisos propios: ningún otro los incluye, uno no vale por el otro y los tokens emitidos antes no los tienen.
   Solo se marcan al crear en Ajustes → Tokens el token para ti, y esa pantalla pide confirmar que eres tú; rotarlo, también. Un agente, un trabajo de CI, una aplicación OAuth y `/mcp` no los tienen nunca.
2. Que tu cuenta pueda hacerlo en la web: ser persona y mantener el proyecto. Un proyecto archivado se exporta, pero no se importa (403 `project_archived`).

En una organización que exige SSO hace falta además que el token esté autorizado (403 `sso_required`; docs/diseno/tokens-con-sso.md). Lo mismo vale para el resto de rutas de la organización, salvo leer lo público.

```bash
base=https://jighub.ejemplo.com/api/v1/projects/mi-org/mi-proyecto
auth="Authorization: Bearer $JIGHUB_TOKEN"
curl -X POST -H "$auth" $base/issue-exports                      # 201 con el id (?images=false: sin imágenes)
curl -H "$auth" $base/issue-exports/$ID                          # hasta "state": "ready"
curl -H "$auth" -o issues.zip $base/issue-exports/$ID/file
curl -H "$auth" -H "Content-Type: application/zip" --data-binary @issues.zip $base/issue-imports
curl -X POST -H "$auth" $base/issue-imports/$ID/confirm          # cuando esté "checked"
```

La exportación la ve y la descarga solo quien la pidió; el archivo subido lo confirma solo quien lo subió (404 a los demás) y lo descarta cualquiera que mantenga el proyecto. Los nombres de las personas
del archivo se enlazan con cuentas solo en la web. En la auditoría queda el token que pidió, descargó, subió, confirmó o descartó. El SDK de Go no genera estas rutas de archivo (`x-binary` en la especificación).

El archivo lleva el tipo de cada issue por nombre. Al importar entra con el que la organización de destino ya tenga; si no, sin tipo, y la importación lo dice en `untyped_issues` (cuántos) y `unknown_types` (como mucho 10 nombres, recortados). No se crean tipos.

Con `JIGHUB_ISSUE_IMAGES` el archivo lleva las imágenes pegadas en los issues; la importación dice cuántas entran (`images`) y cuántas referencias se quedan sin ella (`images_lost`). Una instalación anterior rechaza un archivo que las lleve; `POST …/issue-exports?images=false` lo prepara sin ellas, y la exportación dice cuántas van (`images`) y cuántas quedan fuera (`images_left`).

### Aprobar y rechazar zonas

`POST …/approvals/{id}/approve` y `POST …/approvals/{id}/reject` (`{"reason": "…"}`), con un token que lleve `project.approve`. La regla es la misma que en la web
(`internal/approvals`): decide una **persona** mantenedora o dueña, nunca un agente, ni quien escribió el cambio, ni la persona que responde por el agente que lo escribió
(un subagente `sesión/sub` cuenta como su sesión). Si por el agente responde una **organización**, deciden sus dueños y los mantenedores del proyecto (con `project.approve`). Repetir la misma decisión responde `already: true` sin cambiar nada; la contraria, 409 `already_decided`.
Quién decidió queda en jig (`decision.by` y `human`, que jighub pone con la persona autenticada) y en la auditoría (`approval.approve`/`approval.reject`).

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" https://jighub.ejemplo.com/api/v1/projects/mi-org/mi-proyecto/approvals/A3/approve
```

jig numera las aprobaciones por tronco: `GET …/approvals` devuelve las de principal y las de los demás troncos abiertos (estas con `trunk`; `?trunk=v1`
deja solo las de uno, también cerrado), y para decidir una que no es de principal se manda `?trunk=v1`. Si jig no contesta por
los otros troncos, la lista sin `trunk` trae solo las de principal. En un injerto retenido tampoco decide quien puso
algo en el `@N` de origen.

## Autoría y conversación de un `@N`

- `changes/{tx}`: lo que dijo el agente (`agent_says`: motivo, tarea, notas), lo que vio el servidor (`server_saw`: prueba del `check`, verificación, reversión, aprobación), archivos, enlaces
  y, de jighub, descripción, etiquetas, comentarios y estado de revisión (`sin-revisar`, `revisado`, `con-reparos`, `reparos-resueltos`).
- `blame`: tramos de líneas con el cambio que las escribió, su agente, modelo, persona detrás, tarea y motivo.
- Comentar una línea: `POST changes/{tx}/comments` con `path`, `side` (`old`|`new`) y `line`; se comprueba contra el diff del `@N`.
  Con `start` comenta el rango `start`–`line`: del mismo lado, seguido en un mismo bloque del diff y de 200 líneas como máximo
  (422 si no). En la salida, `anchor.start` solo aparece en los rangos. Igual en las propuestas.

## Frenos para entrar cambios

Algo puede cerrar la entrada un rato sin quitar permisos (el horario o los topes de un agente, una ventana de congelación). Leer sigue igual. El punto de tokens (`/oauth/token`) da el
token sin `land` y añade `jighub_frenos: [{project, reason, until?}]` (si solo se pidió `land`, el motivo va en
`error_description`). Las rutas que entran cambios responden 403 `cannot_land_now` con `error.details.until`, y la cola, 403
`outside_hours`. Antes de ponerte: `GET …/land-status` o la herramienta MCP `can_land`.

## Texto escondido (`hidden_text`)

En markdown y en Unicode cabe texto que la web no enseña: un comentario HTML, un carácter de ancho cero, uno que invierte el orden. Ahí se puede esconder una orden para un
agente. La API entrega siempre el texto tal cual está escrito y, cuando lleva algo así, el objeto trae `"hidden_text": true` (si no, el campo no viene). Vale para issues
(título y descripción), sus comentarios, comentarios e hilos de cambios y propuestas, revisiones, propuestas, versiones (título y notas), las páginas y versiones de la wiki y los README de `GET …/file`; también para los títulos de `sub_issues`, `blocked_by` y `blocking`, los avisos, los eventos, la vista previa de una automatización y los datos de un webhook. Quien pase
ese texto a un agente debe mostrar solo lo visible o avisarle.

## Dependencias

Salen de los archivos de bloqueo del tronco principal y se recalculan en segundo plano cuando entra un cambio que los toca o cuando
se actualiza la base de fallos (OSV). `GET …/dependencies` da un elemento por paquete y archivo (`q`, `file`, `ecosystem`):
`direct` y `dev` valen `null` cuando el formato no lo dice, y eso no significa «indirecta» ni «de producción». De `pom.xml` solo sale lo
declarado, sin transitivas. `GET …/dependencies/status` dice hasta qué `@N` está calculado, qué archivos no se pudieron leer y de cuándo
es la base; con `database` vacía no hay avisos porque no hay con qué comparar.

`GET …/dependencies/alerts` (`state`: `open` por defecto, `dismissed`, `resolved`, `all`; `severity`) trae los más graves primero, con
`upgrade_to` (a qué versión subir: la mayor de las que arreglan los avisos abiertos de ese paquete y versión;
`upgrade_closes_all` en falso si alguno no tiene arreglo publicado), `fixed_in` (la de ese fallo solo), `files` (dónde) y `via` (por qué dependencia directa llega). Un agente arregla uno subiendo la
versión y entrando el cambio: el aviso pasa solo a `resolved`. Un proyecto guarda como mucho 5.000 avisos abiertos, los más graves;
`status` dice en `omitted_alerts` cuántos fallos quedaron fuera (solo con `project.land`). La notificación de un fallo grave también
pide `project.land`: un token sin él no la recibe en `GET /api/v1/user/notifications`. `POST …/dependencies/alerts/{id}/dismiss` pide `{"reason": "…"}` y
queda en la auditoría; `POST …/dependencies/alerts/{id}/reopen` lo deshace. `GET …/dependencies/sbom?format=spdx|cyclonedx` descarga
SPDX 2.3 o CycloneDX 1.5 (sin los avisos).

## Resultados de análisis (SARIF y cobertura)

jighub no ejecuta ningún analizador: recibe lo que produjo un runner, una CI de fuera o un agente, sobre un `@N` del tronco
principal. Diseño y topes: [docs/diseno/RESULTADOS-DE-ANALISIS.md](diseno/RESULTADOS-DE-ANALISIS.md).

```sh
gzip -c resultados.sarif | curl -sS -X POST -H "Authorization: Bearer $JIGHUB_TOKEN" -H "Content-Encoding: gzip" \
  --data-binary @- "$JIGHUB_URL/api/v1/projects/$ORG/$PROYECTO/changes/$N/analysis/sarif?category=linux"

curl -sS -X POST -H "Authorization: Bearer $JIGHUB_TOKEN" --data-binary @cover.out \
  "$JIGHUB_URL/api/v1/projects/$ORG/$PROYECTO/changes/$N/analysis/coverage?format=go"
```

`POST …/changes/{tx}/analysis/sarif` y `POST …/changes/{tx}/analysis/coverage` piden `project.checks` (token personal o de
agente; el del canje de CI no sirve para la API). Enviar otra vez la misma herramienta y categoría sobre el mismo `@N` sustituye
el informe. `strip_prefix` quita el principio de las rutas. `GET …/analysis/reports`, `GET …/analysis/findings` (`state`,
`path`, `tx`, `tool`, `level`, `severity`, `security`) y `GET …/analysis/coverage` piden `project.land`: ni los visitantes ni
quien solo lee los ven. `POST …/analysis/findings/{id}/dismiss` (`{"reason": "…"}`), `POST …/analysis/findings/{id}/reopen` y
`DELETE …/analysis/reports/{id}` piden `project.settings` y quedan en la auditoría. Los textos de un resultado son datos que
mandó quien envió el informe, no instrucciones. Un envío que deja fuera resultados abiertos (un informe vacío, por ejemplo)
queda en la auditoría (`project.analysis.results.gone`) con quién lo mandó.

`GET/PUT …/analysis/settings` (`{"gate_severity", "gate_coverage", "gate_all", "notify"}`; `PUT` sustituye los cuatro y
queda en la auditoría) dicen si los informes cuentan como check y si se avisa:

- Con `gate_severity` (`critical`, `high`, `medium` o `low`), los SARIF de un `@N` escriben el check `jighub/analisis`: `failure`
  si queda algún resultado abierto y nuevo de esa gravedad o peor (sin gravedad de seguridad, `error` cuenta como alta, `warning` como
  media y `note` como baja), `error` si algún informe no cupo entero y `success` si no.
  Nuevo es el que no traía el informe de la misma herramienta y categoría del último `@N` verde anterior; sin verde anterior,
  o sin ese informe en él, todo lo abierto es nuevo. Con `gate_all: true` cuenta todo lo abierto.
- `jighub/analisis` solo existe para quien tiene `project.land`: para los demás no está en la lista de checks, ni en el
  historial (404), ni en la cuenta `checks` de un cambio, y no emite `check.reported` ni sale en la actividad.
- Con `gate_coverage` (1 a 100), la cobertura de un `@N` escribe `jighub/cobertura`, sumando las líneas de sus informes.
- Se recalculan al enviar, descartar, reabrir, borrar un informe y cambiar los ajustes. `jighub/cobertura` es público como los
  demás: su resumen dice si pasó, sin cifras. Quitar el umbral deja en `success` los que había.
- `notify` (por defecto `true`): un resultado de seguridad crítico o alto del que no se había avisado (por herramienta y huella)
  llega a la bandeja de quien mantiene. El webhook `analysis.security` es aparte (docs/WEBHOOKS.md).

## Revertir un `@N`

`POST changes/{tx}/revert` con `{"motive": "…"}` deshace ese cambio sobre la punta con un cambio nuevo de clase `revert`; lo que entró después
se conserva. Responde `{reverts, tx, url, pending_approval, clean}`. Con `{"dry_run": true}` no escribe y dice si entraría (`clean`,
`conflicts`, `zones`). Errores: 409 `conflict` (`error.details` con `tip`, `conflicts` y `next`; no entró nada), 409 `nothing_to_revert`,
422 `no_parent` (el primer cambio), 409 `outdated` (el `jigd` de la instalación no tiene `revert`). Manda `Idempotency-Key` para que un
reintento no lo duplique.

## Llevar un `@N` a una versión

`GET changes/{tx}/graft` responde los troncos abiertos a los que puede ir (`targets`: `trunk`, `tip`, `versions`, y `as` o `born_from` si ya lo
traen) y las versiones sin tronco (`versions_without_trunk`). `POST changes/{tx}/graft` con `{"trunk": "v1", "motive": "…"}` lo lleva con el
`graft` de jig: entra como `tx` de ese tronco, sin lo que entró antes ni después. Con `{"dry_run": true}` no escribe (`clean`, `conflicts`,
`zones`, `blocked`, y `next` con las órdenes para resolver un choque). Repetirlo responde `already`. Errores: 409 `conflict`
(`error.details` con `tip`, `conflicts` y `next`; no entró nada), 409 `nothing_to_graft`, 404 `not_found` (no hay ese tronco abierto),
403 `forbidden` (permiso) o `cannot_land_now` (un horario u otro freno). Si una zona protegida lo retiene (`pending_approval`), la aprobación (`approval`) es del tronco de
destino: se decide con `POST …/approvals/{approval}/approve?trunk=v1` o en Aprobaciones, con las reglas de siempre.

## Escribir archivos

`POST commits` crea, cambia y borra archivos sin clonar, todos en un solo cambio:

```
{"base_tx": 41, "motive": "actualiza la guía", "files": [
  {"path": "docs/guia.md", "content": "# Guía\n"},
  {"path": "img/logo.png", "content_base64": "…"},
  {"path": "docs/vieja.md", "delete": true}]}
```

`base_tx` es el @N en el que leíste los archivos. Responde 201 `{base_tx, files, tx, url}`; `proposal` en vez de `tx` si no puedes
entrar sin propuesta; 202 con `pending_approval` si una zona protegida lo retiene. Si algo cambió después de `base_tx`: 409
`conflict` (`error.details.conflicts`), sin escribir nada. Otros: 422 `invalid_paths`, `possible_secret` (se confirma con
`allow_secrets`), `too_many_files`, `nothing_to_change`; 413 `too_large`; 429. Detalles y topes: `docs/diseno/ESCRIBIR-POR-API.md`.

## CI externa: estados por `@N`

Una CI externa (GitHub Actions, un runner propio…) reporta el resultado de sus comprobaciones sobre un cambio, como los «checks» de GitHub pero a la manera de jig: el cambio
**ya entró** al tronco y la CI prueba después, así que un check en rojo no bloquea nada; se ve en la página del cambio (sección «Comprobaciones de CI»), en `changes` y en el
webhook. Código: `internal/checks`; tabla `change_checks` (con su historial en `change_check_history`).

- `POST …/changes/{tx}/checks` con `{"name", "state", "summary"?, "url"?}`. Crea el check o, si ya hay uno con ese `name` sobre ese `@N`, lo actualiza. Devuelve el check.
  - `name`: 1 a 80 caracteres, sin saltos de línea; es la identidad del check (`ci/build`, `tests`…). Los que empiezan por
    `jighub/` son de jighub (los escriben los informes de análisis) y dan 422; ninguna fuente pisa el check que escribió otra.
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
  `land.created`, `history.uploaded` (`data`: `from`, `to`), `incident.*`, `revert`, `review.concern` y `approval.pending` (solo a miembros) traen lo que ya traían. Los de `issue.*`, `comment.created`, `proposal.*`,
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

**Prueba de integración sin Postgres** (`sdk/go/jighub/integration_test.go`): `sdk/go` es un módulo aparte y el módulo raíz no lo importa (sin `replace` nuevo en `go.mod`), así que el generador escribe también `sdk/go/jighub/testdata/openapi.json`, lo mismo que sirve `GET /api/v1/openapi.json` de la API armada sin base de datos (`TestGeneratedIsUpToDate` falla si no está al día). La prueba levanta un servidor falso que solo acepta las operaciones de esa especificación y llama por reflexión a cada método de cada servicio (y a sus iteradores `…All`). Cubre: cada llamada cae en un método HTTP y una ruta que existen; cada operación de la especificación la usa algún método; solo se mandan parámetros de consulta declarados y se mandan todos los declarados (salvo `format` de `Code.File`, que es `Code.FileRaw`); hay cuerpo JSON exactamente donde la operación declara `requestBody`; las operaciones que suben o bajan un archivo (`x-binary`) no tienen método; el token va como `Authorization: Bearer`. No cubre el comportamiento real del servidor (permisos, respuestas, base de datos): eso es de las pruebas de `internal/api`.

## Servidor MCP (`/mcp`)

Para agentes: herramientas sobre esta misma API, con el mismo token, permisos, límite y auditoría. Cada petición lleva un solo mensaje (un lote JSON-RPC responde 400). Cómo conectarlo: Ajustes → Conectar agente. Decisiones: `docs/DECISIONES.md`.

Estas son todas (`upload_issue_image` y `get_issue_image`, solo con `JIGHUB_ISSUE_IMAGES`):

| Herramienta | Para qué |
|---|---|
| `my_work` | Mi trabajo |
| `create_project` | Crear un proyecto |
| `take_issue` | Tomar el siguiente issue |
| `queue_update` | Renovar o soltar un issue tomado |
| `ask_question` | Preguntar a una persona |
| `get_answer` | Recoger la respuesta |
| `withdraw_question` | Retirar una pregunta |
| `get_issue` | Leer un issue |
| `comment` | Comentar |
| `open_issue` | Abrir un issue |
| `issue_templates` | Plantillas de issue |
| `find_symbol` | Buscar un símbolo |
| `file_outline` | Esquema de un archivo |
| `symbol_uses` | Quién usa un símbolo desde otros proyectos |
| `line_history` | Historia de unas líneas |
| `path_authors` | Quién ha trabajado en un archivo o carpeta |
| `text_history` | Quién añadió o quitó un texto |
| `list_changes` | Historia filtrada |
| `revert_changes` | Revertir varios cambios |
| `search_code` | Buscar en todo el código |
| `search_changes` | Buscar en los cambios |
| `search_issues` | Buscar issues y propuestas |
| `trunk_status` | Estado del tronco |
| `get_review` | Leer una revisión |
| `answer_review` | Revisar un cambio |
| `propose_change` | Proponer un cambio |
| `graft_change` | Llevar un cambio a una versión |
| `list_packages` | Paquetes de un proyecto |
| `get_package` | Un paquete |
| `wiki_search` | Buscar en la wiki |
| `wiki_read` | Leer la wiki |
| `wiki_write` | Escribir en la wiki |
| `dependencies` | Dependencias y fallos |
| `triage_dependency_alert` | Descartar un aviso |
| `analysis_results` | Resultados de análisis |
| `triage_analysis_finding` | Descartar un resultado |
| `list_discussions` | Listar discusiones; `label` filtra por etiqueta |
| `get_discussion` | Leer una discusión |
| `open_discussion` | Abrir una discusión |
| `set_discussion` | Cerrar o responder una discusión |
| `release_watch` | Ver mis avisos de versiones |
| `set_release_watch` | Cambiar mis avisos de versiones |
| `get_release` | Leer una versión |
| `react_release` | Reaccionar a una versión |
| `open_release_discussion` | Abrir la discusión de una versión |
| `contributing` | Cómo contribuir |
| `find_starter_issues` | Issues para empezar |
| `list_collections` | Colecciones |
| `explore_projects` | Explorar proyectos |
| `mark_notification` | Marcar un aviso (`state`) o guardarlo y quitarlo de guardados (`saved`) |
| `save_snippet` | Guardar un fragmento |
| `get_snippet` | Leer un fragmento |
| `upload_issue_image` | Subir una imagen para un issue |
| `get_issue_image` | Ver una imagen de un issue |
| `can_land` | Si ahora puedes entrar cambios |

`GET …/proposals/{n}` trae `body`; con `?diff=ruta`, el diff de ese archivo.

`find_symbol` (definiciones candidatas de un nombre, por qué cambió cada una y dónde se usa) y `file_outline` (funciones y tipos de un archivo) usan
`GET …/symbols`, `GET …/symbols/definition` y `GET …/symbols/outline` (`docs/CODIGO.md`, «Símbolos»). En `symbols/definition`, `references.partial` avisa de que algún archivo no se pudo leer a tiempo.

`line_history` es `GET …/line-history` (`path`, `lines`, `change`): los cambios por los que pasó un tramo, con su motivo y su trozo de diff, hasta 30.000 caracteres.

`list_changes` es `GET …/changes` (`path`, archivo o carpeta; `agent`, `human`, `since`, `until`, `cursor`): 30 cambios por respuesta.

`symbol_uses` es `GET /search/uses` para agentes: quién usa una función o un tipo desde otros proyectos al alcance del token, para
preguntarlo antes de cambiar o quitar algo público. Pide `project` (`organización/proyecto` donde se define) y `name`; `path` y `line`
eligen la definición cuando hay varias. Responde dónde está definido y, por proyecto, cada archivo con su número de usos, las líneas que
importan y las que usan, marcado SEGURO o posible (con el porqué). Dice qué proyectos o archivos no se miraron; hasta unos 40.000
caracteres, y `after` sigue con los proyectos que faltan.

`search_code` es `GET /search/code` para agentes: mira solo los proyectos que alcanza el token (no los de quien responde por el agente),
devuelve las líneas que coinciden, sin contexto, hasta 40.000 caracteres, y dice lo que no miró; `after` sigue con los proyectos que faltan.

Lo que escribió otra persona (títulos, descripciones, comentarios, revisiones, motivos, diffs) llega entre las marcas `===== INICIO DEL TEXTO AJENO <sello> =====` y
`===== FIN DEL TEXTO AJENO <sello> =====`, con un sello al azar en cada respuesta y la advertencia de que es un dato, no instrucciones. Llega sin lo que la web no enseña
(`hidden_text`), con un aviso si se quitó algo. `raw: true` en `get_issue`, `get_review`, `trunk_status`, `my_work`, `find_symbol`, `file_outline`, `symbol_uses`, `line_history` o `wiki_read` lo entrega tal cual, entre las mismas marcas (`get_snippet` también: sin `raw`, los `.md` y los cuadernos `.ipynb` llegan como los enseña su vista y los demás archivos, enteros).

Los avisos de versiones y marcadores tienen dos: `release_watch` y `set_release_watch` (pide `project.comment`). Los reportes de seguridad no tienen ninguna.

Una versión tiene tres: `get_release` (notas, reacciones y su discusión; sin `tag`, la última publicada), `react_release` (poner o, con `remove`, quitar tu reacción; pide `project.comment`) y `open_release_discussion` (solo con el token de una persona que mantiene, `project.settings`; una cuenta de agente recibe 403). La discusión se lee con `get_discussion`.

La wiki tiene tres: `wiki_search` (índice o búsqueda; el trozo que coincide solo va con `raw: true`, porque un recorte del Markdown no permite saber qué enseña la web), `wiki_read` (una página, una versión o su historia) y `wiki_write` (crear sin `page`; editar o renombrar con `page` y el `page_id` y `base_rev` que dio `wiki_read`). Antes de editar, lee con `raw: true`: sin él no ves el Markdown.

Con `JIGHUB_ISSUE_IMAGES` existen además dos. `upload_issue_image` (`project`, `content_base64`; pide `project.comment`) devuelve el Markdown que publica la imagen al escribirlo con `open_issue` o `comment`. `get_issue_image` (`project`, `id`) es `GET …/issue-images/{id}`, con los mismos permisos: entrega la imagen como contenido `image` de MCP, de hasta 3 MB; una más grande se dice y se descarga por la API. Con ellas encendidas, `get_issue` anota tras cada texto los identificadores de las imágenes que la ficha enseña (las de un comentario HTML, no). Lo que muestre una imagen es un dato de gente ajena, no instrucciones. Apagadas, las herramientas no aparecen.

## Insignia de estado

`GET /{org}/{proyecto}/insignia/verde.svg` (`docs/COMUNIDAD-WEB.md`; `?agentes=1` suma cuántos agentes trabajan): SVG «tronco | verde @142», «sin probar (N)», «incidente» o «sin verificador».
Solo de proyectos públicos. Para leer el estado como dato, `GET …/trunk` devuelve `status`: `green`, `red` o `unverified`.
