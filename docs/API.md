# API pública `/api/v1`

Referencia navegable: `/api/` en cualquier instalación (sale de la misma especificación). Especificación OpenAPI 3.1:
`GET /api/v1/openapi.json`. Código: `internal/api`. Webhooks: `docs/WEBHOOKS.md`.
Programa de terminal sobre esta API (`cmd/terminal`): entra con el flujo de dispositivo y usa
`Authorization: Bearer jh_oat_…`.

## Convenciones (una sola vía)

| Tema | Cómo es |
|---|---|
| Autenticación | `Authorization: Bearer jh_pat_…` (persona) o `jh_agt_…` (agente). Nunca en la dirección (400). Sin cabecera: anónimo, lee proyectos públicos. Cabecera rota: 401, nunca se degrada a anónimo |
| Permisos | Todo pasa por `authz.Can()`. Un token puede lo que su titular puede **y** lo que declara. Un proyecto u organización que no puedes leer responde **404**, igual que uno inexistente |
| Listas | `{"data": [...], "next_cursor": "…"\|null}` y `Link: <…>; rel="next"`. `?limit=` de 1 a 100 (30), `?cursor=` opaco. Cursor roto: 400 `invalid_cursor`. Los cursores salen de la clave del último elemento (`core.go`: `paginate`) o del número del `@N`; en las listas de issues el cursor es opaco por posición, y `X-Total-Count` dice cuántos cumplen la búsqueda |
| Eventos | `/projects/{o}/{p}/events` es la excepción: va del más viejo al más nuevo y `next_cursor` **siempre** viene (es desde donde seguir sondeando). Ver «Recoger eventos desde tu máquina» |
| Errores | `{"error": {"code", "message", "request_id"}}`; el mismo `request_id` va en `X-Request-Id`. 405 con `Allow` en el mismo formato |
| Lo que no se pudo leer | Un fallo al leer no responde «no existe» ni una lista vacía: es **500 `server_error`**. Si solo falla una parte, la respuesta lleva `incomplete` con su nombre (detalle y listas de propuestas, detalle de un issue, `GET /user`, `POST …/path-intents`): que no venga no dice que no haya |
| Reintentos | Todo `POST` con token admite la cabecera `Idempotency-Key` (hasta 200 caracteres): repite con la misma clave un envío que se cortó y no se duplica. La respuesta 2xx se recuerda 10 minutos (en la base: aguanta un reinicio) y vuelve igual, con `Idempotency-Replayed: true`. La clave vale para ese token, método y ruta; otro token no recibe lo guardado, y el token, el ritmo, el archivado y que aún puedas leer el proyecto u organización se comprueban antes (los demás permisos de la ruta no se vuelven a mirar para repetir). Lo que consta que no se hizo (un 4xx, o un 5xx con `error.applied` = `no`) suelta la clave: corrige y repite con ella. Tras otro 5xx puede que sí se haya hecho: repetir la clave no ejecuta nada y da 409 `idempotency_outcome_unknown` durante 10 minutos; compruébalo antes. Si no se puede comprobar la clave, 503 `server_busy` y no se hace nada. Mientras se atiende la primera: 409 `request_in_progress` con `Retry-After`. La misma clave con otro cuerpo o consulta: 422 `idempotency_key_reused`. Una respuesta de más de 128 KiB no se guarda: repetirla da 409 `idempotency_response_not_saved` (ya se hizo: léela). Topes por cuenta: 256 claves y 1 MiB, y al pasarlos se olvida lo más viejo tuyo (429 `rate_limited` si las 256 siguen en curso). Aparte van `commits`, `restore` (24 h, ver «Escribir archivos»), `revert`, `reverts` y `graft` (jig recuerda el envío) y las subidas de archivos (`assets`, `issue-imports`, imágenes y análisis), que no miran la cabecera (`internal/api/idempotencia.go`) |
| Con la instalación reiniciándose | Ante 502, 503 o una conexión cortada, `jh` (también `jh mcp`) y los SDK repiten con esperas de 1 a 8 s, 30 s como mucho: las lecturas, las creaciones con su `Idempotency-Key` y, de lo demás que escribe, solo lo que consta que no llegó (no se pudo conectar) o no se hizo (`error.applied` = `no`). Con `error.retry.safe` = `false` no se repite |
| Desde la terminal | `jh api <ruta> --paginar` (solo GET) sigue `next_cursor` de las listas `{data, next_cursor}` y saca un solo JSON; para en 100 páginas (`--max-paginas`, hasta 1000) o 32 MiB y dice por stderr desde qué cursor seguir; ante un 429 espera `Retry-After` (hasta 120 s, 5 seguidos). `jh api <ruta> --metodo POST --clave-idempotencia X` manda `Idempotency-Key` |
| Qué hacer ante un «no» | El mensaje dice qué falta y cómo conseguirlo, y `error.details` lo trae aparte. **403 `forbidden`**: `{permission, reason, role?, how?}`, con `reason` `token_permission` (crea otro token con ese permiso), `person_only` (lo hace una persona), `role` (lo cambia quien es dueño) o `token_scope` (el token está limitado a algunos proyectos y la acción es de toda la organización). **429**: `{scope, limit_per_minute, remaining, reset, retry_after_seconds}`. **402 `quota_exceeded`**: `{resource, used, limit, unit?, where}`; no se repone esperando. **422 `confirm_private_required`**: `details.set` dice qué campo mandar. El 404 de un proyecto o de una organización dice dónde mirar, igual exista o no. `jh` y `/mcp` repiten el mensaje |
| Campo que no vale | Cuando el «no» es por un dato, `error.details` trae `{field, expected?, allowed?, min?, max?}`: el nombre del campo o parámetro y qué se admite; nunca repite lo que llegó. Lo dan issues, hitos, etiquetas, reacciones, webhooks, versiones, discusiones, propuestas y sus ajustes, proyectos, troncos y marcadores, automatizaciones e issues que se repiten, plantillas, respuestas y búsquedas guardadas, organizaciones y equipos, despliegues y entornos, checks e informes de análisis y preguntas. Los campos de dentro van como `plan[].labels` o `fields.<id>` |
| Cuerpo mal formado | Cuando el cuerpo JSON no sirve, el mensaje dice por qué: vacío, incompleto, sintaxis rota (línea y columna), campo que la ruta no admite (y cuáles sí), tipo equivocado (qué campo y qué se espera) o tope pasado. `error.details` trae, según el caso, `{field, expected, line, column, limit_bytes}`; los campos de dentro van como `files[].path`. Nunca se repite un valor de los enviados. El código es `invalid_request` (400); pasar el tope es `too_large` (413) en todas las rutas. Si el JSON no se entiende y el `Content-Type` no es de JSON, el mensaje lo dice |
| Errores en `jh` | Un 401 añade cómo volver a entrar (`jh entrar <dirección>`; un agente, `jh entrar <dirección> --con-token < archivo`) y un fallo de red dice qué comprobar. Los códigos de salida no cambian |
| Topes y moderación | `open_limit_reached` (409): llegaste al tope de cosas abiertas que puso el proyecto (issues y discusiones; en propuestas, 422 con el mensaje). `people_only` (403): poner límites y moderar es de personas |
| Proyectos archivados | De solo lectura, como en la web: toda ruta que escribe en el proyecto responde **403 `project_archived`** (solo a quien puede leerlo; al resto, su 404). Siguen las lecturas y lo que es de quien llama: estrella (`…/star`), observar (`…/watch`) y la suscripción a un issue o a una propuesta. La regla está una sola vez (`internal/api/archivado.go`, en la puerta común de escritura) y cubre las rutas nuevas sin hacer nada. Reabrirlo se hace en la web |
| Moderación. Crear o editar un comentario puede contestar 429: quien no tiene rol en el proyecto escribió el mismo texto con enlaces 3 veces en 24 horas | Las escrituras que crean contenido de quien no es del proyecto (comentar un cambio o un issue, abrir un issue, reaccionar, destacar un proyecto, editar o cerrar un issue propio, proponer) pasan por `community.Gate`, igual que en la web (`internal/api/comunidad.go`, `Deps` por `SetCommunity`). Si algo las frena: **403** con `error.code` `blocked_in_project` (cuenta bloqueada en el proyecto; puede leer), `blocked_in_org` (la organización dueña la bloqueó), `interaction_limited` (límite de interacción temporal; el mensaje dice hasta cuándo) o `participation_closed` (el interruptor general cerró esa vía). Quien tiene un rol en el proyecto no cae en ellos, salvo en el bloqueo del propio proyecto. Lo que además puede quien mantiene (comentar en una conversación bloqueada; la administración sin rol, saltarse los límites) solo pasa a un token con `project.settings`. Subir versión nueva, cerrar o marcar lista una propuesta propia solo comprueba los bloqueos (del proyecto y de la organización). Quitar una reacción propia nunca se frena |
| Organización pública o privada | Lo decide su ajuste, que se elige al crearla y se cambia en la web; la API no crea organizaciones ni cambia el ajuste. Para quien no la ve, una privada responde como una que no existe |
| Agentes de una organización privada | Un agente cuyo responsable es una organización privada solo escribe dentro de ella. Fuera, toda escritura en un proyecto u organización que pueda ver, y seguir a una cuenta, responde **403 `agent_private_org`** (el mensaje no nombra la organización). Retirar lo propio (seguir, estrella, observar, suscripción) no se frena, y de lo que no puede leer recibe su 404. Los alcances que obtiene para jig fuera de su organización son solo de lectura. La regla está una vez (`community.AgentReach`; en la API, en la puerta común de escritura) |
| Límites | Lo que queda se pregunta sin gastar en `GET /rate_limit`. 600 peticiones/min por token de una persona y por cada agente suyo, con un techo por cuenta de 6000 (`account`) que crear tokens no sube; los agentes de una organización comparten un cupo (`JIGHUB_ORG_AGENTS_PER_MINUTE`: 6000, 0 sin tope) del que cada uno puede llevarse como mucho la mitad; 60/min por IP sin token (ventana fija); un token no válido cuenta con el cupo anónimo. Antes, en la puerta, 600/min por dirección solo para quien no se identifica; con token verificado se cuenta por cuenta. Consulta de la dirección hasta 4 KiB (414) y plazo por petición de 1 min en lecturas y 3 min en escrituras (`internal/api/topes.go`). `X-RateLimit-Limit/Remaining/Reset`; 429 con `Retry-After`, y el mensaje dice qué tope es y quién puede subirlo. Un cupo del plan (proyectos, miembros, agentes, tokens, espacio) no se libera esperando: 402 `quota_exceeded`, sin `Retry-After`. En `single` con un cupo de organización mayor que 600, el límite de la puerta sube hasta él para la API y `/mcp` con token. Los demás se ajustan con `Deps.TokenPerMinute` y `Deps.AnonPerMinute`. En cloud, además, la suma de los tokens de los miembros de una organización en sus rutas tiene un tope (`JIGHUB_API_ORG_PER_MINUTE`, 3000 por minuto; 429 `org_rate_limited`) |
| Memoria | El diff de un cambio y el de `compare`, `file`, `blame`, `tree`, el diff de un archivo de una propuesta y la lista completa de un cambio de más de 1000 archivos apartan memoria antes de leer (`internal/api/memoria.go`). La conversación de un issue, una propuesta o un cambio se lee por páginas y aparta según lo que pesa la página pedida (desde 1 MiB). Las revisiones de un cambio se leen igual, por páginas (`limit`, `cursor`, como mucho unos 2 MiB de texto). Sin sitio: 503 `server_busy` con `Retry-After` (413 `too_large` si no cabrá nunca). Quien recibe despacio una de esas respuestas se corta. La lista de versiones no trae las notas ni los resúmenes |
| Caché | Toda lectura lleva `ETag` (huella del cuerpo) y `Cache-Control: private, no-cache`; `If-None-Match` da 304. Lo inmutable de un `@N` (diff, `compare`, árbol, archivo y autoría con `ref` fijo) lleva `private, no-store` si el proyecto es privado (quien pierde el acceso no depende de una copia) y `public, max-age=300` si es público (puede pasar a privado) |
| Referencias | En las rutas, un cambio es `12` o `@12`. `?ref=` es `tip` (por defecto) o un `@N` |

## Rutas

Las rutas cuelgan de `/api/v1/projects/{org}/{project}` salvo las de cuenta y organización. Permiso = permiso que debe llevar el token.

| Ruta | Permiso |
|---|---|
| `GET /user`, `GET /user/notifications`, `GET /user/subscriptions`, `GET /user/subscriptions/projects` (proyectos que observas; `level`). La lista de avisos admite `type` (los de las pestañas de «Avisos»: `aprobacion`, `decision`, `incidente`, `mencion`, `revision`, `propuesta`, `issue`…), `project` (`organización/proyecto`) y `saved=true` (solo «Guardados», entero); un `type` desconocido o un `project` sin barra contestan 422 | `user.read` |
| `GET /user/events` (`cursor`, `start=now`, `limit`): tus avisos y menciones en el orden en que cambiaron, del más viejo al más nuevo; `next_cursor` siempre viene y `data` vacío es que estás al día. Marcar un aviso no lo hace volver; lo de los últimos 10 s sale en la llamada siguiente. Los de un proyecto entero, `GET …/events`. MCP: `list_events`; terminal: `jh eventos [--proyecto o/p]` | `user.read` |
| `GET /user/blocks`, `PUT /user/blocks/{user}`, `DELETE /user/blocks/{user}` (bloqueos personales, solo los propios; MCP: `my_blocks`, `set_block`; terminal: `jh bloqueados`, `jh bloquear`, `jh desbloquear`) | `user.blocks` (marcado; solo una persona) |
| `PUT /api/v1/user/avatar`, `DELETE /api/v1/user/avatar` (poner y quitar la foto de la cuenta; MCP: `set_profile_photo`, `remove_profile_photo`) | `user.profile` |
| `GET /user/notification-settings`, `PATCH /user/notification-settings` (qué llega por correo y agentes silenciados, sin la dirección; MCP: `notification_settings`, `set_notification_settings`; terminal: `jh avisos ajustes`, `jh avisos ajustar`) | leer `user.read`; cambiar `user.notification_settings` (marcado; solo una persona) |
| `GET /api/v1/user/release-watches` (paginada): los proyectos de los que te avisan de versiones nuevas o de marcadores movidos, entre los que el token puede leer (`project`, `releases`, `markers`, `url`). MCP: `list_release_watches` | `user.read`, solo personas |
| `PUT /user/today/email` (`{"frequency": "nunca" \| "dia" \| "semana"}`: cada cuánto llega por correo; sin correo saliente solo `nunca`) | `user.notifications` |
| `GET /user/limits` (tus topes de agente y si estás parado). Con `jig land` directo, el token del agente lleva sus topes (`max_changes_per_hour`, `max_files_per_change`) y `jig` rechaza lo que los pasa; la hora la cuenta por proyecto, así que repartiendo entre varios se puede pasar hasta que el token se renueve (5 minutos). Escribir estando parado, o más archivos que tu tope, da 403 `cannot_land_now` con el motivo (también en `GET …/land-status`) con un incidente abierto en principal, `trunk_red` (incidente, quién lo tiene, `overlap` de las rutas preguntadas con lo de los sospechosos, `advice`); no cambia `can_land` | cualquier token; se cambian solo en la web |
| `GET /user/agents` (`?org=slug`): tus agentes y los de las organizaciones donde eres dueña, con pausa, último uso, credenciales vigentes, a qué llegan y qué tienen pendiente (MCP: `my_agents`) | `account.sessions`; un agente, sin permiso, solo a sí mismo |
| `GET /user/sessions`, `DELETE /user/sessions/{kind}/{id}`, `POST /user/sessions/close-all` (`{"account": "agente"}`, opcional): sesiones del navegador, de `jh` y de `jig`, aplicaciones y tokens de la cuenta y de sus agentes, con su último uso y desde dónde, y cerrarlos. En `jh`, `jig` y aplicaciones, `expires_at` es cuándo se apagan si no se usan; ya pasado, no pueden actuar y salen al final. Nunca el valor de una credencial. Cerrar lo propio no para a los agentes de la persona: ellos y sus tokens siguen activos (se paran en la web, en Ajustes, Agentes), y `close-all` lo dice en `note` | `account.sessions`; el token de un agente no necesita permiso para lo suyo |
| `GET /user/leaked-tokens`, `POST /user/leaked-tokens/{id}/revoke` (credenciales que aún valen y cuyo secreto jighub vio escrito, las tuyas, las de tus agentes y las de las organizaciones que posees: `id`, `kind`, `name`, `account`, `where`, `found_at`, nunca el secreto; salen 200 como mucho y `truncated` dice si hay más; anular responde 204, o 404 si no es tuya o ya no vale; MCP: `my_exposed_tokens`, `revoke_exposed_token`; terminal: `jh token hallados`, `jh token anular-hallado <id>`) | `account.sessions`; las de una organización, para verlas además `org.security.read`, y se anulan solo desde la web (403 con token) |
| `GET /user/credential-uses` (tokens de SCIM y secretos de aplicación de la cuenta y de las organizaciones que posees, con cuándo y desde qué IP se usaron por última vez: `id`, `kind`, `name`, `organization`, `created_at`, `last_used_at`, `last_ip`; MCP: `my_credential_uses`; terminal: `jh token usos`) | `account.sessions`; las de organización, además `org.security.read` |
| `POST /credentials/revoke` (`{"token": "jh_…"}`: anula ese secreto de jighub y solo ese, sea tuyo o no; 200 con el mismo `message` exista o no, 400 si no tiene forma de secreto, 429 tras 10 intentos por minuto y dirección; quien responde por él recibe un aviso de seguridad; MCP: `revoke_leaked_token`; terminal: `jh token revocar-filtrado`, por tubería) | ninguno (sin autenticación) |
| `POST /user/token/rotate` (secreto nuevo para el token de la petición: mismos permisos, proyectos y vencimiento; el anterior muere al instante; terminal: `jh token rotar`; sin MCP a propósito) | el propio token, sin permiso |
| `GET /user/upload` (para `jh subir`: dirección de jig, tu espacio personal y los topes de una subida; los de jigd si los anuncia y, si no, los de la configuración) | cualquier token |
| `GET /rate_limit` (cuánto queda del cupo de quien llama y cuándo se repone, sin gastar petición: `resources.core` es el que antes se acaba y `rate` lo repite; `agent` y `org_agents` con un agente de organización; `organizations` en cloud, las que el token ve con `org.read`; `limit` 0 es sin tope. MCP: `my_access`; terminal: `jh api /rate_limit`) | cualquier token o ninguno |
| (avisos) | Un token limitado a proyectos u organizaciones, o de una aplicación que una organización no aprobó, solo recibe los avisos de proyectos que alcanza: ni los de la cuenta ni los que no son de un proyecto |
| `GET /user/topics`, `PUT/DELETE /user/topics/{topic}` (temas que sigues) | `user.community` |
| `GET /collections`, `GET /collections/{slug}` (colecciones de proyectos públicos) | sin permiso |
| `POST /collections` (`org`, `title`, `slug`, `description`, `projects`), `PATCH/DELETE /collections/{slug}` (`add_projects`, `remove_projects`; solo las de una organización, por su dueño; las de la instalación se curan en la web: 403 `web_only`) | `org.collections` |
| `GET …/citation` (cita a partir de `CITATION.cff`) MCP `project_citation`; terminal `jh proyecto citar`. | `project.read` |
| `GET …/similar` (proyectos públicos con temas en común) | `project.read` |
| `GET /starters` (issues para empezar de proyectos públicos). Con `proyecto=organización/proyecto` devuelve solo las de ese proyecto, también si es privado y quien llama puede leerlo (sin lectura, 404); la herramienta MCP `find_starter_issues` admite `project` y `jh para-empezar`, `--proyecto` No salen las que alguien tiene apartadas | sin permiso |
| `POST /user/notifications/done-all` (`{}` o `{"project": "org/proyecto"}`; lo guardado, lo pospuesto y los resúmenes se quedan; responde `done`; `type` cierra solo los de ese tipo) | `user.notifications` |
| `PUT /user/notifications/{id}` (solo una cosa: `state`: `nueva` (no leído), `vista` o `hecha`; `saved`: `true` guarda y `false` quita de «Guardados»; o `snooze`: `1h`, `manana`, `semana` o una fecha RFC 3339 pospone y vacío despierta. Solo tus avisos y los que el token lee. Un aviso hecho o un resumen no se guardan ni se posponen, y `hecha` sobre uno guardado lo quita. El `id` es texto: número en un aviso, uuid en una mención; en una mención `vista` la marca leída salvo que esté guardada o pospuesta). Con `{"mute": true}` deja de avisar del issue, la propuesta o la discusión de ese aviso y lo cierra (las menciones directas siguen); `{"mute": false}` quita el silencio. Va sin `state`, `saved` ni `snooze`; en un aviso que no es de una conversación, 422 `no_thread` | `user.notifications` |
| `GET/POST /user/saved-replies`, `PATCH/DELETE /user/saved-replies/{id}` (respuestas guardadas de la persona; un agente recibe 403) | `user.saved_replies` |
| `GET/POST /user/saved-searches`, `DELETE /user/saved-searches/{id}` (búsquedas de código guardadas, con aviso cuando aparece algo nuevo: `query`, `regex`, `case`, `word`; hasta 20; solo personas) | `user.community` |
| `GET /user/profile`, `GET /user/lists`, `GET /user/lists/{slug}` (tu perfil y tus listas de proyectos) | `user.read` |
| `PATCH /user/profile` (`display_name`, `bio`, `company`, `location`, `links`, `pins`, `readme`, `status`; lo que no se manda se queda; nada de correo ni credenciales), `POST /user/lists`, `PATCH/DELETE /user/lists/{slug}` (`name`, `description`, `private`, `add_projects` y `remove_projects`, solo entre lo destacado). Admite además `hidden` (ocultar el perfil; solo una persona) | `user.profile` |
| `GET /user/first-steps` (la lista de «Primeros pasos»: `done`, `total` y `steps` con `group`, `title`, `detail`, `done`, `url`; solo una persona, a un agente `403 needs_person`; MCP: `account_first_steps`; terminal: `jh primeros-pasos`) | `user.read` |
| `GET /user/stars` (tus destacados que todavía puedes leer) | `user.read` |
| `PUT/DELETE …/star` (idempotentes; destacar pasa por la puerta de moderación, quitar no). Quitarla saca además el proyecto de tus listas, que se quedan aunque vacías: `removed_from_lists` trae los nombres de las que lo tenían | `user.community` |
| `GET/PUT/DELETE …/watch` (`level`: `todo`, `excepciones`, `silencio`; solo personas, un agente recibe 403 al cambiarlo) | `user.read` · `user.community` |
| `GET /users/{user}`, `GET /orgs/{org}/profile` (perfiles públicos; las cifras cuentan solo lo que puedes leer. El de la organización trae además de nombre, descripción, seguidores y número de proyectos: `website`, `verified_domain` (cuando el sitio está en un dominio que ha verificado), `links` (`label`, `url`), `pins` (`organización/proyecto`), `readme` o `readme_project` (cuando la presentación sale del proyecto `perfil`), `member_readme` (si quien llama es miembro y, con token, este lleva `org.read`), `people` (`handle`, `display_name`, `kind`, `role`: los miembros listables y los agentes públicos, como en la web) y `releases` (las cinco últimas versiones publicadas, sin preliminares, de los proyectos que ves: `project`, `tag`, `title`, `published_at`). Cambiarlo es de sus dueños, en la web) trae además las propuestas unidas (`stats.merged_proposals`), el estado, los enlaces, los fijados, la presentación (`readme`, o `readme_project` si sale de su proyecto `perfil`), sus agentes publicados, sus organizaciones e insignias, con la misma visibilidad que la página. | ninguno |
| `GET /users/{user}/followers`, `GET /users/{user}/following` (públicas, paginadas): quién sigue a la cuenta y a quién sigue (`kind`: `person`, `agent` u `org`; `handle`, `display_name`, `url`). No salen perfiles ocultos, agentes sin publicar, organizaciones que quien llama no ve ni cuentas con un bloqueo de por medio (MCP: `list_follows`) | ninguno |
| `GET /users/{user}/work` (pública, paginada): las tareas de los últimos 90 días de una persona o un agente en los proyectos que quien llama puede leer, la última primero (`project`, `task`, `motive`, `last_tx`, `last_at`, `agents`, `reverted`, `url`). Las de una persona suman sus agentes; 404 si el perfil no se ve (MCP: `account_work`) | ninguno |
| `GET /orgs/{org}/membership`, `PUT /orgs/{org}/membership` (`{"listed": bool}`): si tu cuenta sale en la página de una organización de la que eres miembro; a quien no es miembro, 404 (MCP: `set_org_listing`) | `user.read` · `user.profile` |
| `PUT/DELETE /users/{user}/follow`, `PUT/DELETE /orgs/{org}/follow` (lo que no ves responde como lo inexistente; quitar lo propio de algo que dejaste de ver funciona sin límite de alcance y devuelve `followers: 0`, como `stars: 0` en `…/star`) | `user.community` |
| `GET /explore` (`orden`, `q`, `tema`, `lenguaje`, `licencia`, `verde=1`, `trabajando=con\|sin`; `orden=semana` solo trae lo verificado en 7 días, por personas distintas, con `week`), `GET /explore/agents` (`q`), `GET /topics` | ninguno |
| `GET /orgs`, `/orgs/{org}`, `/orgs/{org}/members` (`/orgs/{org}` y `/orgs/{org}/profile` traen `discussions_project`, el proyecto del que salen las discusiones de la organización, solo si puedes leerlo) | `org.read` |
| `PATCH /api/v1/orgs/{org}/profile` (`name` visible, `description`, `website`, `links`, `readme`, `member_readme`; solo cambia lo que viene; sin recortar a proyectos; un agente, solo mientras quien responde por él sea dueño; el nombre corto se cambia solo en la web; MCP: `edit_org_page`; terminal: `jh organizacion editar`) | `org.profile` (dueño) |
| `PUT /api/v1/orgs/{org}/image`, `DELETE /api/v1/orgs/{org}/image`: la imagen de la organización; `image_url` en `GET /orgs/{org}/profile`. MCP: `set_org_image`, `remove_org_image`; terminal: `jh organizacion imagen`, `jh organizacion imagen-quitar` | `org.profile` (dueño; con un token, marcado) |
| `DELETE /api/v1/orgs/{org}/membership`: sales tú de la organización; ni agentes ni dueños (un dueño sale desde la web) y para volver hace falta otra invitación. MCP: `leave_org`; terminal: `jh organizacion salir` | `org.leave`, marcado |
| `GET /api/v1/orgs/{org}/duties`: quién tiene cargo de `security` o `billing` (se dan y quitan solo en la web, en Organización → Quién puede → Avanzado → Cargos). MCP: `org_duties`; terminal: `jh organizacion cargos` | `org.read`, miembros |
| `GET /orgs/{org}/outside-collaborators` (colaboradores externos y sus accesos; solo una persona dueña, token sin límite de proyectos) | `org.read` |
| `GET /orgs/{org}/rules` (reglas de la organización, solo lectura). Campo `require_verified_domain` (solo miembros de sus dominios verificados); se activa solo en la web | `org.read` |
| `GET /orgs/{org}/rules/violations` (lo que no las cumple; solo dueños) | `org.read` |
| `GET /orgs/{org}/new-projects` (con qué nacen los proyectos nuevos: `visibility`, `labels` y `sections_off`; solo dueños. Se cambian con `PUT` y `org.defaults` marcado, en la web o con `jh organizacion proyectos-nuevos`) | `org.read` |
| `GET /projects/{o}/{p}/rules` (organización, proyecto y lo que rige) | `project.read` |
| `GET /projects/{o}/{p}/freezes` (ventanas de congelación que rigen o están programadas; `trunk` vacío es todo el proyecto y `blocks_jig` dice si además frena a `jig`; si jig aplica las ventanas, `jig_pending` marca la que aún no tiene y `removing` la quitada que aún no confirmó; `proposals_open` marca la de todo el proyecto que deja subir versiones de propuestas, sin unirlas, y solo sale si el jig de la instalación anuncia `freeze_except`: sin eso las cierra también; quién puede saltárselas y los pases, solo a quien puede meter cambios) | `project.read` |
| `POST /projects/{o}/{p}/freezes` (`trunk`, `starts_at`, `ends_at`, `reason`, `exempt`; solo una persona), `DELETE /projects/{o}/{p}/freezes/{id}`. El pase para saltarse una se abre en la web. `weekly` la repite cada semana (`jh congelacion crear --semanal`). MCP: `list_freezes`, `create_freeze`, `end_freeze` | `project.settings` |
| `GET /orgs/{org}/properties` (propiedades de los proyectos; la lista de proyectos de la organización admite `?property=nombre:valor`, repetible, solo para quien es de ella; `property=nombre:` da los que no la tienen; cada definición trae `required` y `default`) | `org.read` |
| `GET /orgs/{org}/export` (los datos de la organización en un JSON; `?section=miembros,equipos`; sin correos ni secretos; ni un token recortado a proyectos. MCP: `export_organization`; terminal: `jh org exportar`) | `org.export` |
| `POST /orgs/{org}/properties`, `PUT/DELETE /orgs/{org}/properties/{name}` (definirlas: `name`, `type`, `options`, `required`, `default`; el tipo no cambia; pide ser dueño) | `org.properties` |
| `PATCH /orgs/{org}/property-values` (`{"projects":[…],"properties":{…}}`; hasta 100 proyectos; cambian todos o ninguno) | `project.settings` |
| `GET/POST /orgs/{org}/invite-links`, `DELETE /orgs/{org}/invite-links/{id}` (enlaces de invitación: `role` `reader`, `contributor` o `maintainer`, `uses` 1 a 100, `hours` 1 a 720, `note`; la dirección solo se enseña al crearla) | `org.invites` |
| `GET/POST /projects/{o}/{p}/invite-links`, `DELETE /projects/{o}/{p}/invite-links/{id}` (lo mismo, a un proyecto) | `project.invites` |
| `GET /projects/{o}/{p}/properties` (valores del proyecto y, en `missing`, las obligatorias que le faltan; solo para quien es de la organización) | `project.read` |
| `PATCH /projects/{o}/{p}/properties` (`{"properties":{"equipo":"pagos","criticidad":""}}`; `""` quita el valor, salvo en una obligatoria; solo cambian las que se nombran) | `project.settings` |
| `POST /orgs/{org}/settings-copy` (copia ajustes de un proyecto a otros: `{"source":"web","projects":["a","b"],"settings":["labels","sections","autolinks","properties"],"dry_run":true}`; hasta 30 destinos; un agente necesita `project.settings` en el token, en el origen y en todos los destinos, él y quien responde por él; las secciones se le copian solo con `project.sections` marcado además (apaga y enciende, pero encender una sección que guarda contenido la pide una persona: sale en `skipped`); con `dry_run` dice qué cambiaría, y `sections_turned_on` qué secciones apagadas se encenderían en cada proyecto, y al aplicar solo se encienden las que vengan en `sections_to_turn_on` (`{"a":["wiki"]}`); no quita nada del destino y el fallo de uno no para a los demás; MCP: `copy_settings`; terminal: `jh ajustes copiar`, sin `--aplicar` solo ensaya) `categories` (categorías de discusión) y `milestones` (hitos abiertos, sin sus issues ni las fechas pasadas) añaden lo que falta por nombre, y `milestones` pide además `project.land` en cada destino; `reviews` (`project.settings` en el origen) solo endurece las reglas de revisión y pone lo que el destino no tenga configurado (a un agente, solo lo que puede encender a mano); `automations` (`project.settings` en el origen) crea a nombre de quien copia las encendidas que no asignan personas, con los permisos de crearlas; los tipos de issue son de la organización y no se copian; cada resultado cuenta por ajuste en `parts` (`setting`, `copied`, `skipped`, `failed`) | `project.settings` en cada destino y `project.read` en el origen (agente: `project.settings` también en el origen) |
| `GET/POST /projects/{o}/{p}/autolinks`, `PATCH/DELETE /projects/{o}/{p}/autolinks/{id}` (referencias automáticas: `prefix` y `url_template` con `<num>`; como mucho 20; al cambiar, lo que no mandes se queda) | `project.settings` |
| `GET /orgs/{org}/autolinks` (las de la organización, hasta 20; la de un proyecto con el mismo prefijo gana; se cambian con `org.defaults` marcado; `set_autolink` y `delete_autolink` admiten `org`, y `jh referencias …` admite el nombre de la organización) | `org.read` (ser de la organización) |
| `GET /orgs/{org}/access-report` (quién puede qué y de dónde le viene: `?project=` o `?account=` acotan; `format=csv`; lo pendiente y las credenciales; bajarlo queda en la auditoría; MCP: `access_report`; terminal: `jh accesos organizacion`) | `org.access.read` (dueño; con un token, marcado) |
| `GET /orgs/{org}/audit-log` (buscar en la auditoría: `q`, `action`, `actor`, `result`, `resource_kind`, `resource_id`, `from`, `until`; lo más nuevo primero; MCP: `audit_log`; terminal: `jh auditoria ver`) | `org.audit.read` (dueño; con un token, marcado) |
| `GET /orgs/{org}/audit-log/export` (JSON Lines o `format=csv`, hasta 100 000 hechos; queda anotada; terminal: `jh auditoria exportar`) | `org.audit.read` |
| `GET /orgs/{org}/security-summary` (quién no tiene dos pasos ni passkey, accesos que escriben sin lista de proyectos, agentes sin responsable activo; MCP: `security_summary`; terminal: `jh seguridad resumen`). Trae `requires_verified_domain` y `members_outside_domain`. El informe de cumplimiento cuenta a los colaboradores externos, con el papel `outside_collaborator` | `org.security.read` (dueño; con un token, marcado) |
| `GET /orgs/{org}/contributions` (cuánto hizo cada miembro y cada agente en un periodo, por proyecto: cambios, propuestas, revisiones, issues, comentarios, ejecuciones y tokens; `days`, `since`, `until`, `project`, `format=csv`; sin nadie de fuera ni nada de otras organizaciones; MCP: `org_contributions`; terminal: `jh organizacion contribuciones`) | `org.audit.read` (dueño o cargo de seguridad; con un token, marcado y sin lista de proyectos) |
| `GET /orgs/{org}/config-compare?from=` (en qué se diferencia la configuración de dos organizaciones de la misma dueña: privilegios de miembros, seguridad, roles propios y equipos; solo lee, copiar se hace en la web; MCP: `compare_org_settings`; terminal: `jh org config comparar <org> <origen>`) | `org.security.read` (dueño de las dos; con un token, marcado) |
| `GET/POST/DELETE /orgs/{org}/access-requests` (`GET`: las peticiones para entrar que esperan; `POST` con `note`: pedir entrar en una organización que se ve, 204, y la que no se ve contesta 404 como la que no existe; `DELETE`: retirar la propia; aceptar y rechazar, solo en la web; MCP: `manage_access_request` con `org`; terminal: `jh organizacion pedir-entrar`, `pedir-entrar-retirar`, `peticiones-de-entrada`) | `org.invites` (lista; dueño, con un token marcado); `user.community` (pedir y retirar, solo personas y para sí) |
| `GET /orgs/{org}/token-access` (`?account=`, `?kind=person\|agent`, `?pending=true`; devuelve además `approval_required` y `agent_max_role`, que se ponen solo en la web: tokens, sesiones y políticas de CI vivos que alcanzan la organización; MCP: `org_token_access`; terminal: `jh accesos tokens`) | `org.access.review` (dueño; con un token, marcado) |
| `DELETE /orgs/{org}/token-access/{id}` (quita el acceso solo a esta organización; MCP: `remove_org_token_access`; terminal: `jh accesos quitar-token`) | `org.access.review`; una persona |
| `POST /orgs/{org}/token-access/{id}/approve`: aprobar un token que espera, en las organizaciones que exigen aprobarlos antes de que entren (se enciende en la web); terminal: `jh accesos aprobar-token` | `org.access.review` (dueño); una persona |
| `GET /projects/{o}/{p}/access-report` (lo mismo de un proyecto; `format=csv`; terminal: `jh accesos proyecto`) | `project.access.read` (dueño del proyecto; con un token, marcado) |
| `GET /user/access-report` (lo propio en todas las organizaciones, o `?agent=` de un agente del que respondes; solo sale lo que esta petición puede abrir; terminal: `jh accesos mios`) | `user.read` |
| `GET /orgs/{org}/access-review` (cuentas y credenciales sin usar desde hace `?days=` días, 90 si no va; MCP: `access_review`; terminal: `jh accesos revisar`) | `org.access.review` (dueño; con un token, marcado) |
| `POST /orgs/{org}/access-review` (`keys`, `days`, `confirm`: retira lo que está en la revisión, cada clave con su resultado; MCP: `retire_unused_access`; terminal: `jh accesos retirar`) | `org.access.review`; las credenciales, una persona |
| `PUT /orgs/{org}/access-review/reminder` (`remind`: aviso trimestral a los dueños; MCP: `set_access_review_reminder`; terminal: `jh accesos recordatorio`) | `org.access.review` |
| `GET /projects/{o}/{p}/changes/{tx}/cited-by`, `GET /projects/{o}/{p}/issues/{number}/cited-by`, `GET /projects/{o}/{p}/proposals/{number}/cited-by` («citado desde»: quién escribió `@N`, `#N` u `org/proyecto#N` apuntando aquí, uno por sitio y solo de lo que quien llama puede leer; sin total) | `project.read` |
| (plan y uso) | `plan` y `usage` de una organización solo van a una persona que la mantiene o es dueña: cuentan también lo privado |
| (reacciones) | Un comentario oculto por moderación responde 404 al reaccionar, sin cuentas |
| `GET /orgs/{org}/unlinked-names` (nombres de jig sin vincular; solo una persona que administra la organización, con un token sin límite de proyectos; vincular es de la web) | `org.read` |
| `GET /orgs/{org}/audit-streams` (estado del envío continuo de la auditoría, sin claves; solo una persona dueña de la organización, con un token sin límite de proyectos; crear y cambiar destinos es de la web) | `org.audit.read` |
| `GET /orgs/{org}/projects`, `GET /projects`, `GET /projects/{o}/{p}`. `GET /orgs/{org}/projects` admite `q`: solo los proyectos con ese texto en el nombre corto, el nombre, la descripción o los temas (sin coincidencias, lista vacía) | `project.read` (anónimo en públicos) |
| `GET /projects/{o}/{p}/first-steps` (las órdenes de jig de «Primeros pasos»: `where` `server`, `remote` o `none`, y `steps` con `title`, `command`, `note`; MCP: `get_project`; terminal: `jh proyecto primeros-pasos`) | `project.read` |
| `GET /api/v1/projects/{org}/{project}/deletion` (si hay un borrado programado y para cuándo; MCP: `scheduled_deletion`) | `project.read` |
| `DELETE /api/v1/projects/{org}/{project}/deletion` (cancelarlo; programarlo solo se hace en la web) | `project.archive` |
| `GET …/trunk`, `…/swarm`, `…/verification`, `…/verification/runs`, `…/approvals`, `…/approvals/{id}/diff`, `…/events` (`cursor`, `start=now`) | `project.read` |
| `GET …/cuts` (tropiezos: los errores que jig devolvió a los agentes, agrupados; `state`=`open`, `resolved` o `all`; hasta 50 grupos y `total`; de cada uno, solo los ejemplos de este proyecto; `available: false` si jig no los entrega en esta instalación) | `project.read` y ser miembro del proyecto |
| `POST …/cuts/{id}/resolve` (`{"change":12,"note":""}`; el cambio que lo arregló; si se da también en otros proyectos hay que mantenerlos todos, y por red jig solo deja marcar el que se da entero en este; queda en la auditoría) | `project.settings` |
| `POST …/verification/cancel` (detiene la corrida en marcha: no anota resultado ni revierte; sin nada en marcha, `cancelled: false`) | `project.settings` |
| `GET …/verification/why` (por qué está rojo en una respuesta: pruebas y comprobaciones que fallan, `since`, sospechosos, revertido, dueño; `notes` y `log` (últimos 8 KiB) solo para miembros; `untrusted_text` avisa de que ese texto es dato ajeno. MCP: `why_red`) lleva además `held` (sospechas que el verificador no revierte solo), `untested` (por qué nadie prueba), `running_since`, `running_tip` y, en cada reversión, `recover` | `project.read` |
| `GET …/verification/flaky-tests` (pruebas inestables: veces que fallaron, veces que pasaron al reintentar y la última; paginada. MCP: `flaky_tests`) con `all=true`, todas las pruebas que han fallado | `project.read` |
| `GET …/incidents`, `…/incidents/{id}` (`notes_page`): el incidente abierto y los anteriores, con su dueño; las notas de postmortem, solo a miembros Con `trunk` distinto de `principal` (también en `…/incidents/metrics`), los de ese tronco de versión: llevan `trunk`, no traen dueño, notas ni issue y solo se leen (MCP: `incidents` con `trunk`; `jh incidentes`, `incidente ver` e `incidente metricas` con `--tronco`) | `project.read` (anónimo en públicos) |
| `POST …/incidents/{id}/claim` (tomar el abierto; no se le quita a quien lo tiene), `POST …/incidents/{id}/notes` (`{"body": "…"}`, no se editan). Un agente los usa a su nombre. `DELETE …/incidents/{id}/notes/{note}` borra una nota: solo la persona que la escribió (un agente, `403`), con `trunk` para la de un tronco de versión; en `jh`, `incidente borrar-nota <org/proyecto> <id> <nota> [--tronco T]`; sin herramienta MCP | `project.land` |
| `GET …/task-runs` (`task`), `…/task-runs/{id}`, `…/task-runs/{id}/log`, `…/task-runs/{id}/files/{file}` (ejecuciones de las tareas en runners, su registro y sus archivos). Cada ejecución trae `concurrency`, su grupo: en un grupo solo una está enviada a jig a la vez, las demás quedan `queued` en jighub y una sustituida queda `canceled` con el motivo en `detail`. La lista admite además `state` (`queued`, `running`, `ok`, `failed`, `canceled`, `expired`, `lost`), `by` (cuenta que la lanzó) y `tx`, y se filtra antes del tope de 100; un `state` o `tx` que no vale, 422. MCP `task_runs` admite `task`, `state`, `by`, `change`. Mientras está en espera, `GET …/task-runs/{id}` lleva `waiting` `{code, reason, needs, labels, missing_labels, ahead, expires_at}` Mientras está en espera lleva `waiting {code, reason, needs, labels, missing_labels, ahead, expires_at}`. | `project.read` y ser miembro |
| `GET …/machines`: las máquinas del proyecto (conectadas, última señal, etiquetas, ocupadas, si pueden correrlo y recibir secretos), solo para miembros y sin claves ni direcciones. MCP: `project_machines`; terminal: `jh maquinas` | `project.read` |
| `GET …/tasks` (las tareas de `jig.toml` en la punta: `params`, `accepted`, `can_run`; a los miembros, `waiting_approval` = `{reason, approved_tx, changed, watches}` si espera que una persona apruebe en la web lo que correría donde hay secretos: no hay ruta para aprobar; `warning` si parece que despliega y no declara `environment`: su nombre o su orden hablan de deploy o despliegue, y es solo un aviso, y a los miembros dice ahí también que una tarea que corre sola no se lanza porque el proyecto no tiene ninguna máquina registrada; `environment` si declara que despliega: un token no la corre sobre un `@N` anterior al puesto sin el visto bueno de un despliegue de ese `@N`). Cada tarea lleva `concurrency` (grupo: el declarado en `jig.toml` o el nombre de `environment`) y `replace_waiting`. Cada tarea y cada ejecución llevan `needs`: tareas que tienen que haber salido bien en el mismo `@N`. La respuesta trae `retention` `{run_days, file_days}`: cuántos días se guardan las ejecuciones con su registro y sus archivos (por omisión 90 y 14; hasta 365 y 90); se cambia solo en la web, una persona que administra | `project.read` (anónimo en públicos) |
| `POST …/tasks/{task}/run` (`{"params":{}}`), `…/task-runs/{id}/repeat`, `…/task-runs/{id}/cancel`. Solo tareas sin secretos cuya definición aceptó en la web quien administra, sobre la punta; cancelar, solo lo propio. `run` y `repeat` contestan 422 si algo de `needs` no salió bien en ese `@N` ni está en marcha; con ello en marcha, la ejecución queda `queued` y, si acaba mal, pasa a `canceled` con el motivo en `detail` | `project.land` y ser miembro |
| `GET …/stats` (`days`=7, 30 o 90; cifras de los cambios en total, por agente, persona y carpeta, en orden alfabético; `people` y `clashes` solo para miembros; hasta un minuto de retraso; `trunk` pide otro tronco (web `?tronco=`, `jh … --tronco`): solo lo que entró en él desde que nació, sin carpetas, verde ni choques; `format=csv` baja lo mismo como CSV, con los lands por día, en la web, la página de estadísticas con `?formato=csv`, en `jh estadisticas csv` y en la herramienta MCP `project_stats_csv`) | `project.read` (anónimo en públicos) |
| `GET …/traffic` (visitas a las páginas web en los últimos 14 días: por día, páginas más vistas y dominios de procedencia; `visitors` es aproximado; sin el permiso responde 404) | `project.settings` |
| `GET …/changes` (filtros `agent`, `kind`, `label`, `path`, `since`; se combinan; `missing_in=<tronco>`: solo los `@N` de `principal` que ese tronco de versión no tiene, posteriores a su nacimiento, sin llevar con `graft` y sin haber llegado desde él, y un cambio y su reversión, ambos sin llevar, se anulan; con él, cada cambio trae `area` (`program`, `tests` o `docs`) y `area=` filtra por ella; en `jh`, `cambios --sin-llevar v1 [--area program]`; en MCP, `list_changes` con `missing_in` y `area`), `…/changes/{tx}`, `…/changes/{tx}/diff`, `…/compare?from&to` (los dos diffs admiten `cells=true&path=R`: ver abajo) | `project.read` |
| `GET …/changes/{tx}/releases` (`reverted`, `first` y `stable`: versión publicada desde la que va incluido; `trunks`: `has`, `as`, `born_from`, `came_from`; y, solo a miembros, `environments`. En `jh`: `cambio donde <org/proyecto> <@N>`; en MCP, `where_is_change`) `has` es el estado de hoy: falso si allí se revirtió o se le llevó la reversión, y en un tronco nacido después de revertirlo en `principal` | `project.read` |
| `GET …/changes/{tx}/weakened-tests` (las pruebas que ese `@N` dejó más flojas: `warnings` con `kind` (`borrada`, `saltada`, `menos` comprobaciones, `casos` o `sola`: corre sola y apaga las demás de su archivo), `path`, `test`, `line` (0 si se borró), `line_before`, `before` y `after`, más `new_tests`, las que añade. Es un aviso: no bloquea. Con `?trunk=` lee de un tronco de versión. En MCP, `weakened_tests`; en `jh`, `cambio pruebas <org/proyecto> <@N>`) | `project.read` |
| `GET …/changes/{tx}/my-files`, `GET …/proposals/{number}/my-files`: solo los archivos de los que respondes según CODEOWNERS. MCP: `list_viewed_files` con `mine`; terminal: `jh cambio mios`, `jh propuesta mios` | `project.read` |
| `GET …/changes/{tx}/patch`, `GET …/compare/patch` (`from`, `to`, `format=diff\|patch`): un cambio o una comparación como `.patch` o `.diff`. Terminal: `jh cambio parche`. Con `?trunk=` leen de un tronco de versión, igual que `GET …/changes/{tx}/diff` y `GET …/compare`; en `jh`, `--tronco` en `comparar` y `cambio parche`; MCP: `compare_changes` con `trunk` | `project.read` |
| `GET …/former-names` (`path`, `ref`): los renombres que llevaron a una ruta, con el `@N` de cada uno. MCP: `former_names`; terminal: `jh archivo nombres` | `project.read` |
| (filtros de `changes`) | Llegan a toda la historia con `limit` y `cursor`. Cada petición mira un tramo acotado (una página de `log` de jig con `path` o `since`; como mucho 20 000 cambios), así que con filtros una página puede venir corta, o vacía, y traer `next_cursor`: sigue el cursor hasta que sea `null`. `path` es un archivo exacto, no una carpeta. Un `since` o `path` que jig no entiende: 422 `invalid` |
| (archivos de un `@N`) | `GET …/changes/{tx}`: `files` es cuántos tocó y `changed_files` trae una página (`limit` de 1 a 100, 30 por defecto). Un renombre cuenta una vez, con `op` «rename» y su ruta de antes en `old_path` (salvo en un cambio de más de 1000 archivos, donde sale como alta y baja). Si hay más, `next_cursor` (y `Link rel="next"`) los sigue con `?cursor=`; si no, es `null`. También en un cambio de miles de archivos, como una importación |
| `GET …/tree`, `…/file`, `…/blame` (`ref`, `path`) | `project.read` |
| `GET …/files?q=…`: archivos cuyo nombre o ruta cumple (`ruta:`, `-ruta:`, `lenguaje:`, patrones con `*`), en la punta o en `ref`; `total` y los más probables (`limit` hasta 100). Pide token. MCP: `find_files`. Solo con filtros (`q=ruta:src/**`) lista todo lo que cumple por orden de ruta; `next` va en `after` sin `project`, en todos los proyectos | `project.read` |
| `GET /api/v1/search/files?q=`: archivos por nombre en todos los proyectos que el token puede leer (10 por proyecto; 100 con `proyecto:`; `after`/`next`). MCP: `find_files` sin `project`; terminal: `jh buscar --nombres` | `project.read` |
| `GET …/related-files?path=`: los archivos que más veces entraron en el mismo cambio que este (`ref`; `path` se puede repetir, hasta 40; la respuesta trae `paths`, `changes` y en cada archivo `with`, `together` y `of`). Solo principal. MCP: `related_files`; terminal: `jh cambia-con` | `project.read` |
| `GET …/line-history` (`ref`, `path`, `lines`): cada cambio puede traer `moved_from` (`path`, `from`, `to`): el cambio trajo esas líneas tal cual de ahí y lo anterior es la historia de ese sitio. Si las líneas volvieron con una reversión, ese cambio trae `reverted_change` (el que deshizo) en vez de `born` y `next` sigue por donde las escribió su autor | `project.read` |
| `GET …/text-history` (`q`, `ref`, `path`) | `project.read` |
| `GET …/site` · `PUT …/site` (`folder`, `publish`: `tronco` o `verde`; enciende el sitio o cambia el encendido, personas y agentes; el sitio lo ve quien ve el proyecto) · `DELETE …/site` (apagar). Solo en instalaciones con `JIGHUB_SITES_DOMAIN` | `project.settings` |
| `GET …/releases`, `…/releases/latest`, `…/releases/{tag}` · `POST …/releases`, `PATCH/DELETE …/releases/{tag}`, `POST …/releases/{tag}/publish`, `POST …/releases/{tag}/rebuild` (vuelve a preparar los archivos generados que fallaron o se perdieron; un borrador, 422), `POST …/releases/generate-notes` (borrador de notas: `tag` o `tx`, y `previous_tag`; no guarda nada; `excluded` cuenta lo que una etiqueta dejó fuera). Un borrador creado sin `notes` las trae escritas; con `publish` no se escribe nada solo. `PATCH` de una publicada con nombre protegido pide además mantener (`project.settings`). `POST …/releases` admite `trunk` (tronco de una versión; `tx` es un `@N` de ese tronco y sin él va su punta) y `latest` (fijarla como «la última»; pide `publish`); `PATCH …/releases/{tag}` admite `latest` (`true` fija, `false` quita la marca); `generate-notes` admite `trunk` y devuelve `trunk` y `previous_trunk`. Cada versión trae `trunk`, `prev_trunk` y, al leerla sola, `marked_latest`; en `summary`, un cambio que solo existe en el tronco trae `trunk`. `GET …/releases/latest` es la fijada a mano o, sin ella, la no preliminar de número de versión mayor. `GET …/changes/{tx}/releases` trae `trunk` en `first` y `stable` cuando la versión salió de otro tronco; `GET …/pulse`, en `releases`. Cada archivo de una versión trae `downloads`. MCP `create_release` (`trunk`, `latest`), `update_release` (`latest`), `release_notes` (`trunk`) | lectura (anónimo en públicos) / `project.land` |
| `POST …/releases/{tag}/discussion` (abre la discusión de anuncio de una versión publicada, quien mantiene, con las discusiones encendidas; un agente, si él y quien responde por él pueden publicar versiones, `project.land`; una por versión, la segunda es 409; un borrador, 422). `GET …/releases/{tag}` y `…/releases/latest` traen `discussion` (`number`, `url`) a quien puede verla | `project.settings` |
| `GET …/roadmap` · `GET /orgs/{org}/roadmap`: la hoja de ruta (hitos en el tiempo, vencidos y lo que entró en cada versión); en proyectos públicos, sin token. La de la organización junta solo lo que quien llama puede leer. En MCP `get_roadmap`; en `jh`, `jh hoja-de-ruta` | `project.read` |
| `GET /api/v1/orgs/{org}/milestones` (`state`: `open`, `closed` o `all`): los hitos de los proyectos que se pueden leer, juntos por título. MCP: `list_org_milestones` | `project.read` (los públicos, sin token) |
| `POST /api/v1/orgs/{org}/milestones` `{action: create\|edit\|close\|reopen, title, new_title, description, due_on, projects}`: el mismo hito en varios proyectos; responde `done`, `unchanged` y `failed`. MCP: `save_org_milestone`; terminal: `jh hito-org` | `project.land` en cada proyecto |
| `GET /orgs/{org}/teams` · `GET /orgs/{org}/teams/{team}`: los equipos y los miembros y subequipos de uno, para mencionar o pedir revisión. Solo lectura y sin sus accesos | `org.read` |
| `GET /orgs/{org}/teams?member=<cuenta o @me>` (los equipos de una cuenta; `GET …/teams/{team}` devuelve también `projects`; MCP: `list_teams`; terminal: `jh equipos --mios` o `--de`) | `org.read` |
| `POST /api/v1/orgs/{org}/teams` `{slug,name,description}`, `PATCH /api/v1/orgs/{org}/teams/{team}` `{parent, name, description}` (`parent` vacío lo quita; el nombre corto no cambia), `DELETE /api/v1/orgs/{org}/teams/{team}`, `PUT/DELETE /api/v1/orgs/{org}/teams/{team}/members/{handle}` (MCP: `manage_team`; terminal: `jh equipo`). Un agente solo suma personas, nunca a quien responde por él, y no borra ni cuelga equipos | `org.teams` (marcado) |
| `GET /api/v1/orgs/{org}/announcement` (el aviso de la organización a sus miembros; sin aviso, `text` vacío), `PUT /api/v1/orgs/{org}/announcement` `{text, days}` (1 a 30 días, 7 si no va; texto de 300 como mucho) y `DELETE /api/v1/orgs/{org}/announcement`. MCP: `org_announcement`, `set_org_announcement` (sin `text` lo quita); terminal: `jh organizacion aviso` | ser miembro; publicar y quitar, `org.announce` (dueño; con un token, marcado) |
| `GET /api/v1/orgs/{org}/members?q=&role=&kind=` (buscar y filtrar miembros; MCP: `list_members`) | `org.read` |
| `GET /api/v1/orgs/{org}/members-export` (`q`, `role`, `kind`): la lista de miembros en CSV (usuario, nombre, tipo, rol, desde, equipos), sin cuentas desactivadas; queda en la auditoría (`org.members.exported`). En `jh`: `organizacion miembros ORG --csv`; en MCP, `list_members` con `csv` | `org.read` |
| `GET /api/v1/orgs/{org}/invitations`, `DELETE /api/v1/orgs/{org}/invitations/{id}` (invitaciones por nombre sin contestar) | `org.invites` |
| `GET /orgs/{org}/roles`: los roles propios (nombre, base y permisos que suman). Solo lectura; cuál tiene cada acceso sale en `custom_role` de los accesos del proyecto | `org.read` |
| `GET/POST …/exports` · `GET …/exports/{id}` · `GET …/exports/{id}/file`: exportar el proyecto entero, como en la web pero sin la historia del código. Vale en un proyecto archivado. Con `project.export` marcado (`jh`, token personal o de agente) y la persona dueña del proyecto; un agente además contribuye en él | `project.export` |
| `POST …/forks` (`org`, `slug`, `name`, `tx`, `no_notes`): deriva el proyecto. Nace privado, con quien lo pide (o quien responde por el agente) como dueño. Además de `project.create` en el destino hay que leer el original, y escribir en él si no es público; lo que no es público no sale de su organización. 503 si jig está ocupado copiando | `project.create` |
| `GET …/upstream` (`until`): lo que entraría en un derivado desde su original, cuántos cambios le faltan (`behind`) y, si choca, cómo resolverlo con jig (`resolve`) · `POST …/upstream` (`from`, `to`, los que dio el GET): lo entra como un cambio. Una zona protegida lo retiene (`approval`); un proyecto que exige revisión lo rechaza. Los `jig.toml` de un original de otra organización no entran por aquí | `project.land` |
| `GET …/comparison` (`with`, `at`, `with_at`, `path`, `stat`, `cells`): qué archivos de este proyecto son distintos de los de `with` (`org/proyecto`; sin él, el original de un derivado): `add`, `delete`, `modify` y `rename` (movido sin cambios, con `old_path`), con su diff; `path` da uno solo y `cells=true` un `.csv`, `.tsv` o `.ipynb` por celdas. Hay que poder leer los dos: si no, 404 igual que si no existiera. Pide token. Lo recortado va en `truncated` (2000 archivos, 4000 carpetas, 20 s; 60 diffs, 8 MiB y 1 MiB por versión). `propose` dice desde dónde proponer si es un derivado | `project.read` en los dos |
| `GET …/forks`: los derivados que puedes leer, los más nuevos primero (200 como mucho), con cuántos cambios le faltan a cada uno (`behind`, de los 50 más nuevos) y cuántos están al día. MCP: `list_forks` | `project.read` (anónimo en públicos) |
| `GET …/what-can-i-do`: para quien llega a un proyecto, su rol, qué puede y qué no con este token (y cómo se consigue), cómo se contribuye, hasta cinco issues para empezar y lo que solo puede hacer una persona; no da permisos. MCP: `what_can_i_do` `reason` es `account`, `archived`, `moderation`, `person_only`, `token_permission`, `token_scope`, `role`, `blocked` (política, pausa o tope) o `instance_admin`; `needs_role` si además falta el rol, y `org_owners` para quien puede ver los miembros ; con `org`, lo que puedes en la organización | `project.read` (anónimo en públicos) |
| `GET …/space`: qué ocupa el proyecto, desglosado en bytes (código e historial, subidas sin entrar, versiones, paquetes, archivos y registros de ejecuciones, propuestas, imágenes, comprobaciones y conversación). MCP: `project_space` | `project.settings` |
| `POST/DELETE …/releases/{tag}/reactions` (poner `{"emoji":"+1"}` o quitar con `?emoji=` tu reacción a una versión publicada; los emojis, idempotencia y moderación de las de un issue; un borrador, 404). Las cuentas vienen en `reactions` al leer la versión | `project.comment` |
| `POST/DELETE …/changes/{tx}/reactions`, `…/proposals/{number}/reactions`, `…/discussions/{number}/reactions` (`emoji` y, para un comentario, `comment_id`; con `DELETE` van en la consulta; las mismas reglas que las de un issue) | `project.comment` |
| `GET …/changes/{tx}/links`, `GET …/issues/{number}/links` (enlaces puestos a mano, salientes y entrantes) | `project.read` |
| `POST …/changes/{tx}/links`, `POST …/issues/{number}/links` (`{"target":"@12","rel":"relates"}`; `rel`: `relates`, `fixes` o `follows`), `DELETE …/changes/{tx}/links/{id}`, `DELETE …/issues/{number}/links/{id}` | `project.land` |
| `GET …/proposals/{number}/links` (enlaces puestos a mano de una propuesta, salientes y entrantes; MCP: `manual_links` con `proposal`; terminal: `jh propuesta enlaces`) | `project.read` |
| `POST …/proposals/{number}/links`, `DELETE …/proposals/{number}/links/{id}` (como en la web; terminal: `jh propuesta enlazar`, `jh propuesta desenlazar`) | `project.land` |
| `POST …/releases/{tag}/assets/{name}` (el cuerpo es el archivo, `application/octet-stream`; `?replace=true` cambia el que haya) · `DELETE …/releases/{tag}/assets/{name}`. Mismos topes y nombres protegidos que en la web | `project.land` |
| `GET/PUT …/release-note-settings` (cómo se agrupan por etiqueta las notas generadas: `sections` con `title` y `labels`, en orden, y `exclude`; hasta 20 de cada; lo que no encaja va a «Otros») | lectura (anónimo en públicos) / `project.settings` |
| `GET …/release-watch` · `PUT …/release-watch` (`releases`, `markers`): avisos de versiones y marcadores, solo personas | `project.read` / `project.comment` |
| `GET …/path-authors?path=`: quién ha trabajado en un archivo o una carpeta (agente, persona, cuántos cambios y el último) | `project.read` |
| `GET …/contributors`: las personas y los agentes que ayudaron en el proyecto y quién responde por cada agente, por orden alfabético y sin cuánto hizo nadie. MCP: `project_contributors` | `project.read` |
| `GET …/languages`: en qué lenguajes está escrito el proyecto o una carpeta (bytes, archivos y porcentaje). MCP: `project_languages` | `project.read` |
| `GET …/pulse`: qué pasó en el proyecto en un periodo (qué entró y quedó en verde, issues y discusiones abiertas y cerradas, versiones publicadas y quién ayuda por primera vez). MCP: `project_pulse` | `project.read` (anónimo en públicos) |
| `GET …/maintainers`: las reglas de `CODEOWNERS` de la punta con sus responsables (manda la de más abajo); `maintainers` (quienes mantienen) solo para quien tiene permiso en el proyecto. MCP: `project_maintainers`; terminal: `jh proyecto mantienen` | `project.read` (anónimo en públicos) |
| `GET …/badges`: las insignias SVG para el README (`verificacion`, `version`, `tareas`) con imagen, enlace y markdown para pegar, y los feeds Atom del proyecto; si el proyecto no se ve sin cuenta, `public` es false y las listas van vacías. MCP: `project_badges`; terminal: `jh proyecto insignias` | `project.read` (anónimo en públicos) |
| `GET …/path-owners?path=&ref=`: la regla de CODEOWNERS que alcanza la ruta (`owners`, `pattern`, `line`) y las zonas protegidas que la cubren (`zones`, `zones_unknown`). MCP: `path_owners`; terminal: `jh quien-revisa` | `project.read` |
| `GET …/codeowners?ref=`: reglas de CODEOWNERS que valen (`rules`), líneas descartadas (`ignored`) y responsables que no existen (`unknown_owners`). Pide token. MCP: `check_codeowners`; terminal: `jh codeowners` | `project.read` |
| `GET …/path-watch` · `PUT …/path-watch` (`paths`): archivos y carpetas que sigues; un aviso cuando un cambio los toca, solo personas | `project.read` / `project.comment` |
| `GET …/security-reports`, `…/security-reports/{id}` (sin el permiso, solo los avisos publicados) · `POST …/security-reports`, `POST …/{id}/messages`, `…/{id}/state`, `…/{id}/publish`, `…/{id}/withdraw`, `DELETE …/{id}`: solo personas, sin herramientas MCP | lectura / `project.security_reports` (no lo incluye ningún otro permiso) |
| `GET …/packages`, `…/packages/{format}/{name}`, `GET /orgs/{org}/packages` · `PATCH …/packages/{format}/{name}`, `DELETE …/packages/{format}/{name}/versions/{version}`, `PUT/DELETE …/packages/{format}/{name}/tags/{label}` | `package.read` (anónimo en públicos) / `project.settings` y `package.publish` |
| `GET …/markers` · `POST …/markers`, `POST …/markers/{name}/move`, `DELETE …/markers/{name}` | lectura (anónimo en públicos) / `project.land` |
| `GET …/protected-markers` · `PUT …/protected-markers` (patrones de nombres que solo quien mantiene crea, mueve o borra; el `PUT` sustituye la lista) | `project.read` / `project.settings` |
| `GET …/push-mirror` · `POST …/push-mirror/retry`, `DELETE …/push-mirror` (envío a un repositorio git externo: estado, enviar ya y apagar; se configura en la web. El estado trae lo que dice la pantalla: último envío, fallo, próximo reintento y etiquetas de versión sin poner con su porqué) | `project.settings` |
| `GET …/trunks` (`{trunks, open, max, tip}`, sin páginas) · `POST …/trunks`, `POST …/trunks/{name}/close` | lectura (anónimo en públicos) / `project.land` |
| `GET …/trunks/{name}` (el tronco (`trunk`), los tramos que faltan por injertar (`pending`, `pending_to`) y sus últimos 30 cambios (`changes`, numerados en ese tronco; vacío en `principal`); `last_release` es la última versión publicada cortada en él (`tag`, `tx`, `unreleased`: cambios que quedan sin publicar). En `jh`: `troncos`, `tronco ver`, `crear`, `cerrar` y `cambio llevar`; en MCP, `list_trunks` y `manage_trunk`) | `project.read` |
| `GET /issues` (busca en todos los proyectos que quien llama puede leer; `q`, con los calificadores de búsqueda). `sin:respuesta` (solo ha comentado quien lo abrió) y `respuesta:del-autor` (le contestaron y volvió a escribir) valen aquí y en la lista de issues de un proyecto (MCP: `triage_queue`) | `project.read` (anónimo en públicos) |
| `GET /search/discussions` (`q`, `state`, `answered`, `author`: discusiones de todos los proyectos a la vez; en título, texto y respuestas a la vista) `author` deja solo las que abrió esa cuenta (`yo` es quien llama; sin token, 400). | `project.read`, con token |
| `GET /search/issues` (`q` obligatorio: issues y propuestas juntos, con `is:issue`, `is:propuesta`, `is:open`, `is:closed`, `is:unida`, `autor:`, `asignado:`, `etiqueta:`, `org:`, `proyecto:`, `desde:`, `hasta:`, `actualizado-desde:`, `actualizado-hasta:` y `orden:`). Valen además `is:cambios-pedidos`, `is:aprobada`, `is:sin-revisar`, `is:desactualizada` e `is:esperando` (solo propuestas) | `project.read`, con token |
| `GET /search/uses` (`project`, `name`, `path`, `line`, `org`, `in`, `after`: quién usa una función o un tipo desde los demás proyectos que el token puede leer; `certainty` es `sure` o `possible` con `why`; `note` dice por qué no se buscó) | `project.read`, con token |
| `GET /search/impact` (quién usa en otros proyectos lo que un `@N` (`change`) o una propuesta (`proposal`) quita, mueve o cambia; `org`, `in` y `after` acotan; MCP: `change_impact`) | `project.read` |
| `GET /search/code` (`q`, `regex`, `case`, `word`, `after`: texto en el código de todos los proyectos que el token puede leer, con los filtros `org:`, `proyecto:`, `ruta:`, `lenguaje:` y `agente:`; cada archivo trae en `last` quién lo cambió por última vez y por qué; dice en `stopped`, `unsearched` y `next` lo que no miró). Los filtros son `ruta:`, `-ruta:`, `archivo:`, `-archivo:`, `lenguaje:`, `-lenguaje:`, `agente:` y `-agente:`; con `proyecto:` da hasta 30 archivos y `next_skip`, y los siguientes, con `skip` | `project.read`, con token |
| `POST …/changes/{tx}/revert` (`motive`, `dry_run`, `allow_mass_delete`; cabecera `Idempotency-Key`) | `project.land` |
| `POST …/reverts` (`changes`, `motive`, `dry_run`, `seen`, `allow_mass_delete`; cabecera `Idempotency-Key`): varios `@N` a la vez | `project.land` |
| `GET …/changes/{tx}/graft` · `POST …/changes/{tx}/graft` (`trunk`, `motive`, `dry_run`; cabecera `Idempotency-Key`): llevar un cambio a otro tronco | `project.land` |
| `POST …/commits` (`base_tx`, `motive`, `notes`, `files`, `allow_secrets`; cabecera `Idempotency-Key`): varios archivos en un solo cambio | `project.land`; con solo `project.propose`, queda como propuesta |
| `POST …/restore` (`path`, `tx`, `base_tx`, `motive`, `notes`, `allow_secrets`, `dry_run`): deja un archivo **o una carpeta** como estaba en `tx`, como un solo cambio (o una sola propuesta), o nada. En una carpeta lo que entonces no estaba se borra; hasta 200 archivos y 8 MiB (1 MiB por archivo en propuesta); no restaura enlaces, `jig.toml` ni el proyecto entero. Con `dry_run` responde 200 con `changes` (`path`, `action`, `moved`) y no escribe. También en MCP (`restore_file`) y `jh restaurar <org/proyecto> <ruta> <@N> [--ver]` | como `…/commits` |
| `PUT /api/v1/projects/{org}/{project}/changes/{tx}/format-only`, `DELETE /api/v1/projects/{org}/{project}/changes/{tx}/format-only`: apunta o quita `@N` de `.jighub/autoria-ignorar`; responde como un envío (`already_listed`, `not_listed`, `not_found`). MCP: `mark_format_only`; terminal: `jh cambio formato` | `project.propose`, como `…/commits` |
| `GET/POST …/changes/{tx}/checks` · `GET …/changes/{tx}/checks/{name}/history` | lectura / `project.checks` (con `project.read`: sin él el proyecto no se resuelve) · lectura |
| `GET …/environments`, `GET …/environments/{name}/pending` (qué sale al subirlo, con `from` y `to` opcionales; `before` es lo que conviene mirar antes, y también va en `text`: `migrations[]` con `path`, `change` y `warnings`; `settings[]` con `path`, `added` y `removed`, de las variables solo los nombres; `run_files[]`; `breaking[]`; `partial` si no se pudo mirar todo. `GET …/releases/{tag}/changes` trae lo mismo en `upgrade`, con su `text` en Markdown), `GET …/deployments`, `GET …/deployments/{id}` · `POST …/deployments`, `POST …/deployments/{id}/status`, `POST …/environments/{name}/rollback` · `POST …/deployments/{id}/approve`, `…/reject` responden siempre `403 approve_on_web`: el visto bueno y el rechazo se dan solo en la web, con la sesión de una persona. Un `@N` anterior al puesto queda `pedido` si lo pide un token; el despliegue lleva entonces `retires` = `{current_tx, total, changes}`; `en_curso` y `correcto` dan `409` si entretanto se puso algo más nuevo. Los entornos dan `wait_minutes`, `window` y `respects_freeze`; los despliegues, `not_before`, `waiting`, `ready_at` y `skipped_by`; pasar a `en_curso` o `correcto` mientras espera da `409 waiting`. El webhook `deployment` tiene además la acción `ready` | pertenecer al proyecto, también en los públicos / `project.deploy` (con `project.read`) · el visto bueno no lo da ningún token |
| `GET …/environments/{name}/metrics` (`days` de 1 a 365; MCP: `deployment_metrics`; terminal: `jh entorno metricas`) | `project.read`, del proyecto |
| `GET …/secrets` (`state`) · `GET …/secrets/settings` | `project.land` (no basta con que sea público). Claves filtradas: tipo, archivo, línea, `@N`, estado y pista; nunca el valor. La revisión viene apagada (`detect` false) |
| `PUT …/secrets/{id}/state` (`state`: `open`, `false_positive`, `rotated`) | `project.settings` y ser una persona, no un agente |
| `PUT …/secrets/settings` (`detect`, `hold`) | `project.settings`. `detect` lo cambia también un agente; `hold`, solo una persona, y con él encendido un agente no apaga `detect` |
| `POST …/changes/{tx}/import-comments`, `POST …/proposals/import`, `POST …/wiki/import-page`, `POST …/issue-imports/{id}/assignees` (lo que trae `jh org importar` de la exportación de otra instalación: el autor queda como texto `zip:…`, sin cuenta, sin avisos y sin que nada cuente como visto bueno; repetir no duplica) | `project.settings` y además `project.comment`, `project.propose` o `project.wiki` |
| `GET/POST …/changes/{tx}/comments` (la lista va por hilos, con `limit` y `cursor`, y como mucho unos 2 MiB de texto por página; de cada hilo salen las primeras 20 respuestas y `more_replies` dice cuántas faltan: se siguen con `?thread_id=` y su `next_cursor`) | lectura / `project.comment` |
| `PUT …/changes/{tx}/description`, `PUT/DELETE …/changes/{tx}/labels/{label}`, `PATCH …/changes/{tx}/labels` `{add?, remove?}` (varias etiquetas a la vez: todas o ninguna), `GET/POST …/changes/{tx}/reviews`, `POST …/reviews/{id}/resolve` | `project.land` (lecturas: `project.read`). Un agente solo cierra los reparos que puso él (403 `forbidden`): en los demás contesta «corregido en @N» en los comentarios del cambio, que avisa a quien puso cada reparo abierto |
| `GET …/labels` · `POST/PATCH/DELETE …/labels[/{label}]` | lectura / `project.settings` |
| `POST …/labels/defaults` (añade las que falten del juego de la organización), `POST …/labels/{label}/merge` (fusiona una etiqueta en otra) | `project.settings` |
| `PUT …/milestones/{id}/issues/{number}/position` (`move`: `up`, `down`, `first` o `last`; ordena las abiertas de un hito) | `project.land` |
| (hitos y etiquetas con agentes) | Borrar (`DELETE`) un hito o una etiqueta y fusionar etiquetas (`…/merge`, con `confirm_uses`) no se deshacen; los hace una persona o un agente con el mismo permiso. En MCP: `list_milestones`, `get_milestone`, `save_milestone` (crear, editar, cerrar y reabrir), `order_milestone`, `delete_milestone`, `list_labels`, `save_label`, `delete_label`, `merge_label` y `add_org_labels`. En `jh`: `hitos`, `hito …`, `etiquetas` y `etiqueta …`. Cada cambio queda en la auditoría con quien lo hizo |
| `GET …/dependencies`, `GET …/dependencies/status`, `GET …/dependencies/sbom`. `missing` (estado) y `no_base` (revisión) nombran los ecosistemas sin una descarga de OSV de menos de 48 h: no cuentan como revisados, aunque se sigan dando los fallos que encuentren los datos que haya. Un proyecto archivado (`archived` en el estado) no se recalcula: `database` es la base con la que se comparó, no la de hoy, y `missing` solo nombra lo que nunca se comparó | `project.read` |
| `GET …/dependencies/review`: qué paquetes añade, quita o cambia de versión una propuesta (`proposal`) o un `@N` (`change`, con `since` desde un `@N` anterior) en sus archivos de bloqueo y, con `project.land`, qué fallos conocidos trae o arregla. Pide token. MCP: `dependencies` con `proposal` o `change`; terminal: `jh dependencias revisar` filtra los avisos por gravedad y archivo y dice cuándo quedó arreglado | `project.read` |
| `GET …/dependencies/dependents`: los paquetes que el proyecto publica según sus manifiestos y los otros proyectos que puedes leer que los tienen en sus archivos de bloqueo, con la versión. Pide token. MCP: `dependencies` con `dependents`; terminal: `jh dependencias dependientes` | `project.read` |
| `GET /orgs/{org}/dependency-alerts` (avisos de fallos abiertos de los proyectos de la organización en los que puedes entrar cambios, los más graves primero; `severity`) | `project.land` |
| `GET …/dependencies/alerts`, `GET …/dependencies/alerts/{id}` (avisos de fallos) | `project.land` |
| `POST …/dependencies/alerts/{id}/dismiss`, `POST …/dependencies/alerts/{id}/reopen` | `project.settings` |
| `POST …/changes/{tx}/analysis/sarif`, `POST …/changes/{tx}/analysis/coverage` | `project.checks` |
| `GET …/proposals/{number}/analysis`, `POST …/proposals/{number}/analysis/sarif`, `POST …/proposals/{number}/analysis/coverage` (`version`): informes sobre una versión de propuesta, marcados en sus archivos; si la versión pedida no tiene informes, `earlier_version` dice la anterior que sí. MCP: `upload_analysis` y `analysis_results` con `proposal`; terminal: `jh analisis sarif\|cobertura org/proy propuesta:N@V`, `jh analisis resultados --propuesta N` con solo la organización, en qué proyectos hay algo abierto filtra por gravedad, nivel, seguridad, herramienta y solo lo nuevo con `finding`, si quedó arreglado y su issue sin duplicar | como las de `@N` |
| `GET …/analysis/reports`, `GET …/analysis/findings`, `GET …/analysis/coverage` | `project.land` |
| `DELETE …/analysis/reports/{id}`, `POST …/analysis/findings/{id}/dismiss`, `POST …/analysis/findings/{id}/reopen` | `project.settings` |
| `GET …/analysis/settings` · `PUT …/analysis/settings` | `project.land` · `project.settings` |
| `POST …/issue-exports`, `GET …/issue-exports`, `GET …/issue-exports/{id}`, `GET …/issue-exports/{id}/file` (llevarse los issues en un archivo; ver «Exportar e importar issues») | `issues.export`, marcado: persona que mantiene, o su agente |
| `POST …/issue-imports`, `GET …/issue-imports`, `GET …/issue-imports/{id}`, `POST …/issue-imports/{id}/confirm`, `DELETE …/issue-imports/{id}` (traerlos) | `issues.import`, marcado: persona que mantiene, o su agente |
| `POST …/issue-source-imports`, `POST …/issue-source-imports/preview` (CSV), `GET` y `DELETE …/issue-source-imports/{id}` (importar issues de GitHub, GitLab, Gitea o un CSV). En `columns` de un CSV hay además `due` (lista; fecha límite, vale la primera con dato), `parent`, `blocked_by` y `blocks`; la respuesta trae `relations`; en `jh`, `vence=Columna` en `--columnas` | `project.settings` |
| `POST …/migrations` (`origin`, `repo`, `server`, `pieces`, `open_only`), `GET …/migrations/{id}` (`latest`), `DELETE …/migrations/{id}`, `POST …/migrations/{id}/resume` (traer etiquetas, hitos, issues, versiones y pull requests de GitHub, GitLab, Gitea, Forgejo o Bitbucket; sin token del origen. MCP: `migrate_project`, `get_migration`, `change_migration`). Entre las piezas está la wiki (GitLab, Gitea y Forgejo) | `project.settings`; pedir, cancelar y reanudar, solo una persona |
| `POST …/upload-excluded` (`excluded_count`, `excluded`: rutas y motivos de lo que la subida del código dejó fuera, para la pantalla de la migración; lo manda `jh subir`) | `project.settings`, solo una persona |
| (etiquetas heredadas) | Las del juego de la organización no se cambian ni se borran por la API (403): piden `org.settings`, que ningún token lleva |
| `…/issues`, `…/issues/{n}`, `…/issues/{n}/comments`, `…/milestones` | los de la web: abrir y comentar `project.comment`, triaje `project.land` |
| (editar un issue) | `GET …/issues/{n}` trae `text_version`; `PATCH` con ella responde `409 text_changed` sin cambiar nada si el título o el texto ya son otros. `labels` y `assignees` reemplazan la lista; `add_labels`, `remove_labels`, `add_assignees` y `remove_assignees` ponen y quitan sin reemplazarla (`project.land`; no van juntos con las primeras). Quitar (`remove_assignees` o `assignees`) a quien tiene el issue tomado de la cola de agentes responde `409 queue_held`: se suelta con `…/queue/release` |
| `POST /api/v1/projects/{org}/{project}/issues/bulk` `{numbers, action, value}` (hasta 100 issues; con `plan` N en vez de `numbers`, lo que cuelga de #N en el proyecto: `reopen` a lo cerrado, `label`, `unlabel` y `milestone` a todo, `queue` a lo abierto sin sub-issues abiertos, `dequeue` a todo y a #N, lo demás a lo abierto; sin `parent` ni `transfer`; `jh issue lote <org/proyecto> plan:N …`, MCP `bulk_issues` con `plan`): `dequeue` (sacar de la cola; solo una persona), `close`, `reopen`, `label`, `unlabel`, `assign`, `unassign`, `milestone`, `status`, `parent`, `blocked_by` o `transfer` (también `project.land` en el destino). Responde `done`, `skipped`, `failed[{number,code,message}]` y, al mover, `project` y `moved[{from,number}]`. MCP: `bulk_issues`; terminal: `jh issue lote` | `project.land` |
| `PUT /api/v1/projects/{org}/{project}/issues/{number}/subscription` admite además `{"state":"all"}`: seguir el issue y recibir en la bandeja cada comentario nuevo (`GET` del issue lo devuelve en `subscription`). MCP: `set_subscription` con `state: all`; terminal: `jh issue seguir --todo` | `project.read` |
| `GET /api/v1/projects/{org}/{project}/issues/{number}/project-relations`: dependencias con issues de otros proyectos de la organización que quien llama puede leer (`project_relations`: `relation` `blocked_by` o `blocks`, `project`, `number`, `title`, `state`); el detalle del issue trae el mismo campo. MCP: `get_issue` | `project.read` |
| `GET /api/v1/projects/{org}/{project}/issues/{number}/history` (`limit`, `cursor`): qué se le hizo a un issue, quién y cuándo. MCP: `issue_history`; terminal: `jh issue historial` | `project.read` (en públicos, sin token) |
| `POST /api/v1/projects/{org}/{project}/issues` admite además `from_comment` (id de un comentario o descripción del proyecto; la cita va delante de `body`; 422 `not_citable`) y `copy_of` (número de un issue del proyecto; no va con `from_comment`). MCP: `open_issue` con los mismos campos; terminal: `jh issue abrir --copia-de N`, `--desde-comentario ID` | las de abrir un issue |
| `POST …/issues/{number}/project-relations` `{"relation":"blocked_by\|blocks","project":"slug","number":N}` y `DELETE …/issues/{number}/project-relations/{relation}/{target}/{other}` (`target`: el slug del otro proyecto; `other`: el número). 404 si no puedes leer el otro; 422 si el issue no existe o es del mismo proyecto; 409 si hay ciclo, el proyecto está archivado o se llegó a 50. Repetir no hace nada. `relation` admite además `parent` (el otro es su padre; sustituye al que tuviera) y `sub_issue`; 409 también si se pasa de 8 niveles. MCP: `set_project_relation`; terminal: `jh issue relacion` | `project.land` en los dos proyectos |
| `GET …/issues/{number}/pin`, `GET …/proposals/{number}/pin`, `GET …/discussions/{number}/pin`: el comentario fijado. MCP: `pinned_comment`; terminal: `jh fijado ver` | `project.read` |
| `GET …/issues/{number}/reminder`, `GET …/proposals/{number}/reminder`, `GET …/discussions/{number}/reminder`, `PUT …/issues/{number}/reminder`, `PUT …/proposals/{number}/reminder`, `PUT …/discussions/{number}/reminder`, `DELETE …/issues/{number}/reminder`, `DELETE …/proposals/{number}/reminder`, `DELETE …/discussions/{number}/reminder` (el recordatorio de la persona, o de la responsable del agente: aparece en «Avisos» a esa hora; MCP: `remind_me`) | `project.read` |
| `GET /api/v1/projects/{org}/{project}/unseen`: issues, propuestas y discusiones ya visitados con comentarios nuevos. MCP: `unread_conversations`; terminal: `jh novedades lista` | `project.read` |
| `PUT …/issues/{number}/pin`, `PUT …/proposals/{number}/pin`, `PUT …/discussions/{number}/pin`, `DELETE …/issues/{number}/pin`, `DELETE …/proposals/{number}/pin`, `DELETE …/discussions/{number}/pin`: fijar y quitar. MCP: `pin_comment`; terminal: `jh fijado poner`, `jh fijado quitar` | `project.land` |
| (fecha límite) | `due_on` (`AAAA-MM-DD`, sin hora) se manda en `POST …/issues` y en `PATCH …/issues/{n}` (`""` la quita) y pide `project.land`, como clasificar. El issue la devuelve en `due_on`, con `overdue: true` si sigue abierto pasado ese día (UTC); una fecha que no se entiende es 422 y no cambia nada. En `q` valen `vence:AAAA-MM-DD`, `vence:<…`, `vence:A..B`, `vence:*`, `sin:vencimiento`, `is:vencido` y `orden:vence`; la búsqueda global de tickets los rechaza |
| `GET …/issue-map` (`?milestone=` título) | dependencias abiertas por pasos, del proyecto o de un hito: `step`, `waits_for`, `unblocks`. `project.read` |
| `GET …/issues/{n}/sub-issues` | el árbol de sub-issues entero, en preorden, con el avance de cada rama (`total`, `closed`, `truncated`; hasta 500). Para ordenar los hijos, `PATCH …/issues/{n}` con `sub_issues_order`. `project.read` |
| `POST …/issues/{n}/tasks/{casilla}/sub-issue` | `{text_version}` (la del detalle): la casilla número `casilla` de la descripción (desde 1) pasa a ser un sub-issue con su texto y queda `#N` delante. `project.comment`, y ser quien abrió el issue o `project.land`. `409 text_changed` si el texto ya es otro; `422` si la casilla está marcada, vacía o ya enlazada |
| (el hilo de un issue) | `GET …/issues/{n}` trae una página de comentarios, de los más antiguos a los más nuevos (`limit`, `cursor`); si hay más, `thread_next_cursor`. `comments` cuenta los de toda la conversación |
| `GET/POST …/issue-filters`, `PATCH/DELETE …/issue-filters/{id}`, `PUT/DELETE …/issue-filters/{id}/alert` (filtros guardados) | `project.read`; los compartidos se escriben además con `project.land` |
| `GET …/issue-types` (tipos de issue de la organización: `name`, `color`). Cada issue trae `type`; `POST …/issues` y `PATCH …/issues/{n}` aceptan `type` por nombre (vacío lo quita; 422 si no existe). Definirlos es solo de la web | `project.land` |
| `GET …/issues/estimates` (escala de estimación: `scale` `points`, `sizes` o vacía). Cada issue trae `estimate` y `estimate_points` si la tiene; `POST …/issues` y `PATCH …/issues/{n}` aceptan `estimate` (vacío la quita; 422 si el proyecto no estima o no es de su escala); los hitos traen `estimate_total`, `estimate_done` y `unestimated_open` | `project.read`; poner la de un issue, `project.land` |
| `PUT …/issues/estimates` (`scale`; apagarlas no borra ninguna). En MCP: `set_issue_estimates`. En `jh`: `issue estimaciones`, `issue escala` e `issue clasificar --estimacion` | `project.settings` |
| `GET …/issue-images/{id}` (los bytes de una imagen que un texto nombra como `-/imagen/{id}`; solo con `JIGHUB_ISSUE_IMAGES`) | `project.read` |
| `POST …/issue-images` (`content_base64`; 4 MB; devuelve `markdown` para escribirlo en un issue o comentario; solo con `JIGHUB_ISSUE_IMAGES`) | `project.comment` |
| `GET …/issue-templates` (las del proyecto o las de fábrica, con los campos de cada formulario, sus `required_options` y su `value` inicial, que por API no se aplica solo; `blank_enabled: false` exige plantilla) Trae además `instructions` (el texto informativo del formulario), `placeholder` de cada campo y `contact_links` (`name`, `url`, `about`) de `config.yml`. MCP `issue_templates` y `jh issue plantillas` los enseñan. | `project.read` |
| (abrir y editar issues) | `POST …/issues` y `open_issue` aceptan `template` y `fields` (por id; texto, o lista en selección múltiple y casillas) con las reglas del formulario de la web: 422 `invalid_fields`, `unknown_template`. Sin plantilla en un proyecto que la exige, 422 `template_required`. Las etiquetas y responsables de la plantilla se ponen siempre, salvo que quien puede clasificar mande `labels` o `assignees`, que los reemplazan. Una cuenta bloqueada en el proyecto no edita ni cierra issues, tampoco con un rol, ni reabre propuestas |
| `GET …/queue` (la cola de trabajo para agentes: quién tiene qué y por qué algo no se reparte) | `project.read` y ser miembro |
| `POST …/queue/next` `{agent?, can?, max?}` (toma el siguiente y devuelve su encargo en `brief`; `taken: false` si no hay; 409 `queue_limit`). `can` es lo que el agente dice saber (hasta 30 palabras): un issue que pide algo que no está ahí no le toca; no da permisos. `max` (1 a 3) baja su tope. 403 `agent_stopped` si un tope tiene parado al agente. La respuesta trae `needs`, `holding` y `limit` No sale un issue cuyo tomador dejó una pregunta `blocked` sin contestar; la respuesta trae en `answers` lo que una persona contestó sobre ese issue, y `brief` dice de qué es parte y con qué `@N` se cerraron sus dependencias y sus partes | `project.comment` y ser miembro |
| `POST …/issues/{n}/queue/renew` `{agent?}`, `POST …/issues/{n}/queue/release` `{agent?, tried, reason}` (`reason`: por qué no salió, 1 a 200; `tried`: qué se intentó, 1 a 500; los dos obligatorios, 422 si faltan; soltar por API siempre gasta un intento, también con el token de una persona: sin intentos solo suelta una persona en la web) `done?`, `remaining?`, `where?` guardan el estado de trabajo mientras se tiene el issue: la lista de la cola y `resume` lo dan en `saved`, y si caduca o lo retiran pasa al intento | `project.comment`: quien lo tomó; soltar, también su responsable o `project.land` |
| `GET …/issues/{n}/queue/attempts` (lo que dejaron quienes tuvieron el issue y no lo terminaron, del más antiguo al más nuevo, los 10 últimos; es texto suyo. `queue/next` los trae en `attempts` y al final de `brief`. Con 3 sin éxito no se reparte hasta que una persona lo vuelve a poner). Un intento con `erased: true` es uno cuyo texto borró una persona con ajustes del proyecto desde la web (sigue contando; no hay ruta para borrar) | `project.read` y ser miembro |
| `GET …/queue/limits`: plazo (`lease_hours`) y topes (`per_agent`, `per_owner`, `per_project`, `max_queued`, `max_tries`) del proyecto; no hay ruta para cambiarlos (se hace en la web) | `project.read` y ser miembro |
| `POST …/queue/pause` `{"plan":N,"reason"}`, `DELETE …/queue/pause?plan=N`: pausa o reanuda solo el issue N y lo que cuelga de él (sin `plan`, el reparto entero). `GET …/queue/limits` los trae en `paused_plans`, `GET …/issues/{n}/plan` en `paused` y `renew` dice `plan_paused`. 409 `plan_paused_above` al reanudar lo que para un issue de arriba. Solo una persona | `project.land` |
| `POST …/issues/{n}/queue/move` `{"to":"arriba\|abajo\|primero"}`: ordena dentro de la prioridad; 204, y 404 `not_found` si no está en la cola | `project.land`, solo una persona |
| `PUT …/issues/{n}/queue` `{priority?, needs?}` (`needs`: lo que pide saber, hasta 10; sin el campo se queda, `[]` lo quita), `DELETE …/issues/{n}/queue` | `project.land`, solo personas |
| `GET /api/v1/user/queue` (`?agent=`): lo tomado por tus agentes y lo libre de tus proyectos (`org`, `project` y los campos de la cola) | `project.read` |
| `POST /api/v1/user/queue/next` (mismo cuerpo que `queue/next`): toma el siguiente entre todos tus proyectos, con los permisos, topes, horario y presupuesto de cada uno; responde además `org`, `project` y `skipped` (`queue_limit`, `budget_exhausted`, `rules`; sin nada que dar, también `not_for_you`: por qué lo libre de ese proyecto no es para ti, como el `idle` de `queue/next`) | `project.comment` |
| `POST …/queue/order` `{"numbers":[…]}` o `{"plan":N}`, con `priority` opcional: pone delante varios issues de la cola de una vez; contesta `done`, `not_queued` y `mixed`. MCP `queue_order`, `jh cola ordenar`. Solo una persona | `project.land` |
| `GET /api/v1/user/resume` `?agent=` (lo que un agente tenía a medias en todos sus proyectos: cola, preguntas, revertidos, retenidos, despliegues y tareas esperando, incidentes tomados, frenos y presupuesto; solo lo suyo; `omitted` e `incomplete` dicen lo que no sale; MCP: `my_status`; terminal: `jh retomar`) `notes` y el final de `brief` traen hasta 8 notas para agentes del proyecto y de las rutas que nombra la tarea (`more_notes`: cuántas más) | `user.read` |
| (webhooks de la cola y de las paradas) `queue.added`, `queue.exhausted` y `agent.stopped`: solo a quien los marca, con números e identificadores, nunca texto (`docs/WEBHOOKS.md`) | |
| `GET …/land-status` (si quien llama puede entrar cambios ahora: `can_land`, todos los `reasons` y `until`) | `project.read` |
| `GET /agents/{handle}/hours` (horario de un agente y si puede ahora; solo lectura, se cambia en la web) | `user.read`: el agente, su responsable o quien mantiene la organización responsable |
| `POST /agents/{handle}/pause` (`{"reason": ""}`, opcional): frena al agente sin revocar nada; quitar la pausa es solo de la web. MCP: `pause_agent` | el propio agente sin permiso; la persona que responde por él, `account.sessions` |
| `POST /agents/{handle}/revoke-credentials`: revoca tokens, sesiones, autorizaciones, runners y políticas de CI del agente, sin desactivarlo. MCP: `cut_agent_credentials` | el propio agente sin permiso; la persona que responde por él, `account.sessions` |
| `POST /user/agents/pause` (`{"org": "", "reason": ""}`): pausa los agentes a cargo, o los de una organización. MCP: `pause_all_agents` | una persona, `account.sessions` |
| `GET /agents/{handle}/trunks` (`all`, o `trunks`: en qué troncos puede entrar; solo lectura, se cambia en la web). `GET …/land-status` añade `trunk_rules` `[{reason, only?, except?, until?}]` cuando hay límites por tronco | `user.read`: el agente, su responsable o quien mantiene la organización responsable |
| `GET …/questions` (`?agent=`), `GET …/questions/{id}` (preguntas de los agentes y su respuesta; `retry_after_seconds` dice cuándo volver; los webhooks `question.asked` y `question.answered` avisan sin lo escrito y solo a quien los marca) | `project.read` y ser miembro |
| `POST …/questions` `{agent?, question, options?, issue?, path?, blocked?}` (409 `question_limit` con demasiadas sin responder; 429 con `Retry-After` al pasar de 100 en 24 horas), `DELETE …/questions/{id}` (`?agent=`; solo quien la hizo). No hay ruta para responder: responde una persona en la web. El plazo (72 h) y los topes los puede cambiar cada proyecto en Ajustes → Agentes → Preguntas; solo una persona en la web, sin ruta de API | `project.comment` y ser miembro |
| `PATCH …/discussions/{n}` `{state?, state_reason?, duplicate_of?, answer_comment_id?}` (cerrar, reabrir o marcar la respuesta; quien la abrió o quien modera). Con `state: "cerrada"`, `state_reason` es opcional: `resolved`, `outdated` o `duplicate`; este último pide `duplicate_of`, el número de otra discusión del proyecto que puedas ver (`422 invalid` si no). Cerrar una ya cerrada no cambia su motivo y reabrir lo quita. La lista y la ficha traen `state_reason` y `duplicate_of` (este, solo si puedes ver la original) y `?state_reason=` filtra la lista | `project.comment` |
| `GET …/contributing` (guía, política de agentes, `templates` de propuesta `{template, name, about, path, body}`, `discussion_templates` `{category, path, body}`, de `.jighub/DISCUSSION_TEMPLATE/<categoría>.md` y vacía con las discusiones apagadas, y quién puede proponer). `welcome` (`path`, `from`, `text`): el saludo del proyecto a quien llega (`.jighub/bienvenida.md`, propio o del proyecto `perfil`), y `first_time`: quien llama todavía no contribuyó aquí. Las plantillas de propuesta de un proyecto que no trae ninguna son las del proyecto `perfil` de su organización (si quien llama lo puede leer) y llevan `from`; `template` al proponer acepta igual su nombre. Trae además `participation`: `comments_from_outside`, `discussions_from_outside`, `limits` (`scope` `project` u `org`, `kind`, `new_days`, `until`) y, con token, `you` (`comment`, `propose`, `discussion`, `why`); poner y quitar límites es de personas. MCP: `contributing`; terminal: `jh contribuir` El mensaje de `invalid_fields` dice de cada campo su id (`fields.<id>`), su etiqueta y, si se elige, las opciones; `template_required` y `unknown_template` nombran las plantillas que hay (también al proponer) y dónde ver qué pide cada una. | `project.read` |
| `PATCH …/moderation/open-caps`: topes de issues, propuestas y discusiones abiertas a la vez para quien no tiene rol (0: sin tope); se leen en `GET …/contributing` (`participation.open_caps`); terminal: `jh moderar topes` | `project.settings` y ser persona |
| `PUT …/moderation/limit`, `DELETE …/moderation/limit`: poner (`kind`, `duration`, `new_days`, `reason`) o quitar el límite temporal de interacción del proyecto; se leen en `GET …/contributing` (`participation.limits`); terminal: `jh moderar limite` | `project.settings` y ser persona |
| `GET …/outside`: issues, discusiones y propuestas abiertos por cuentas sin rol en el proyecto, lo más reciente primero. MCP: `outside_queue` | `project.land` |
| `POST …/outside/close` (`issues`, `discussions`, `proposals`, `reason` `not_planned` por defecto o `resolved`): cierra de una vez lo que se indique de esa cola, hasta 100; lo que no está en la cola no se toca, la discusión de otra persona solo la cierra quien modera y lo que no se pudo va en `failed`. MCP: `close_outside` | `project.land` |
| `GET /api/v1/projects/{org}/{project}/community-health` (público): la lista de estándares de la pestaña Comunidad (`standards`: `key`, `label`, `help`, `done`, `inherited`, `detail`, `add_at`, `setting`), `pending` si el índice de rutas va atrasado y, solo con `project.settings`, `met` y `total`. MCP: `community_health`; terminal: `jh proyecto salud <org/proyecto>`. Cada estándar que falta y tiene texto de partida lo trae en `template`; MCP `community_health` con `template` y `jh proyecto salud … --plantilla CLAVE` devuelven solo ese texto | `project.read` |
| `GET …/discussions`, `GET …/discussions/{n}`, `GET …/discussion-categories` (leer discusiones; la lista y la ficha traen `labels` con `name` y `color`, y `?label=nombre` filtra la lista por una etiqueta). En la lista, `author` deja solo las que abrió esa cuenta (`yo` es quien llama; sin token, 400) | `project.read` |
| `PUT/DELETE …/discussions/{n}/labels/{label}` (poner y quitar una etiqueta del proyecto, por su nombre; el permiso de etiquetar issues; 204; una oculta, para quien no modera, 404), `PATCH …/discussions/{n}/labels` `{add?, remove?}` (varias a la vez: todas o ninguna) | `project.land` |
| `POST …/discussion-categories` `{name, description, kind}`, `PATCH …/discussion-categories/{slug}` (`name`/`description`, `archived` o `move`), `DELETE …/discussion-categories/{slug}` (categorías; quien mantiene, persona o agente; `?archived=true` al listar enseña las archivadas) | `project.settings` |
| `POST …/discussions`, `POST …/discussions/{n}/comments` (abrir y responder; pasan por la puerta de moderación y el cupo) | `project.comment` |
| `PATCH …/discussions/{n}` `{title?, body?, text_version?}` (quien la abrió o quien modera; `text_version` es la de la ficha) y `{category}` (solo una persona que mantiene) | `project.comment` |
| `PATCH …/discussions/{n}/comments/{id}` (editar un comentario propio) | `project.comment` |
| `POST …/discussions/{n}/convert` `{title?}` y `POST …/issues/{n}/convert` `{category}` (convertir entre discusión e issue; quien mantiene, persona o agente) | `project.settings` |
| `DELETE …/issues/{n}/convert` (deshacer la conversión de un issue en discusión: se reabre si lo cerró ella; no se borra nada) | `project.settings` |
| `POST/DELETE …/discussions/{n}/vote` (voto a favor de una discusión; solo personas, un agente recibe 403; poner pasa por la puerta de moderación, quitar el propio no) | `project.comment` |
| `PUT/DELETE …/discussions/{n}/subscription` (seguir, silenciar con `{"state":"muted"}` o quitar lo propio; la ficha trae `subscription`; una oculta, para quien no modera, 404; vale también con el proyecto archivado) | `project.read` |
| `…/proposals`. En las listas (la del proyecto, `GET /api/v1/proposals` y `GET /api/v1/search/issues`), cada propuesta abierta trae, si hay algo que decir, `review` (`request_changes`, `approve`, `approve_outdated`, `agent_only`) y `check` (`conflict`, `failed`, `pending`, `passed`); el detalle trae `versions`: las últimas 30 versiones subidas (`version`, `base_tx`, `by`, `note`, `files`, `added`, `removed`, `created_at`) `search_issues` y `jh buscar-issues` dicen cuándo se abrió y cuándo se movió cada uno; lo más viejo primero con `orden:antiguos`. Lo que entró desde una fecha en todos los proyectos: `GET /api/v1/search/changes?q=desde:AAAA-MM-DD` (con `org:` o `proyecto:`; MCP `search_changes`). | leer `project.read`, proponer, cerrar y reabrir la propia `project.propose`, unir `project.land`. El detalle, con sesión, trae `my_reviewed_version`: la última versión que revisaste, comentando una línea o dejando un veredicto (no va si ninguna). `GET …/proposals/{n}/verdicts` dice cómo va la revisión: `{version, required, dismiss_on_push, approvals, blocking, missing?, verdicts}`, con el veredicto vigente de cada persona. Quien solo sugirió (o editó una sugerencia de) parte de la propuesta puede darle el visto bueno, y aprobar la zona que retenga su unión, solo si no hay ninguna otra persona que pueda, y en la web con su sesión, no con un token: quien ya tiene un visto bueno que cuenta no puede dar otro y no impide la excepción mientras falte alguno; si otra persona ya lo dio y no falta ninguno (o no se exige), no la hay. Ese veredicto trae `by_suggester` mientras cuenta (en lo unido, si contaba al unir), la zona aprobada así sale en `zone_approved_by_suggester` y lo unido trae `approved_by_suggester` junto a `merged_by` y `co_authors`. `POST …/proposals/{n}/verdicts` `{version, verdict, body?}` (`project.comment`) deja el tuyo: `verdict` es `approve`, `request_changes` o `comment`, `body` es obligatorio salvo en `approve` o con `comments` (hasta 50 `{path, line, body, side?, start?}` que se publican con el veredicto como una sola revisión; todos o ninguno: una línea que no está en el diff de la versión responde 422 y no se guarda nada) y `version` es la que revisaste (si hay otra, `409 version_changed` y no se guarda nada). `DELETE …/proposals/{n}/verdicts` retira el tuyo y `POST …/proposals/{n}/verdicts/{id}/dismiss` `{reason}` descarta el de otra persona (`project.settings`, solo una persona). `GET` y `PUT …/proposals/settings` (`project.settings`) leen y cambian `review_required` (pedir visto bueno para unir), `review_min` (cuántos, de 1 a 6; `verdicts` lo trae en `required_approvals`) y `review_dismiss_on_push` (cae al entrar una versión nueva) y `review_ask_owners` (pedir sola la revisión a los responsables de CODEOWNERS; lo cambia solo una persona: a un agente, 403); un agente los lee y puede encenderlos y subir el número, pero apagarlos o bajarlo lo hace una persona (`403 forbidden`). El detalle de una propuesta abierta trae `fixes`: los issues que su título y descripción piden cerrar y si quien pregunta puede (`closes`). Unir cierra solo los que mandes en `close_fixes: ["3"]`; sin la lista no cierra ninguno, y la respuesta dice cuáles se cierran (`fixes`) y por qué no los demás (`fixes_note`). El detalle de una que salió de otro proyecto (un derivado) trae `source` `{project, trunk?, from, to, new_version_command?}` solo a quien puede leer ese proyecto (con el SSO de su organización); `new_version_command` es la orden de `jh` que sube otra versión desde él y solo va a quien la propuso, mientras pueda. `POST …/proposals/{n}/reopen` sigue la regla de `DECISIONES`, «Reabrir una propuesta». `PATCH …/proposals/{n}` `{title?, body?, text_version?}` cambia título o descripción sin subir versión (`project.comment`; la propia, o `project.land`). El detalle trae `text_version` (la marca de título y texto) y `labels`; si el PATCH manda `text_version` y alguno de los dos ya es otro, `409 text_changed` y no cambia nada. `PUT/DELETE …/proposals/{n}/labels/{label}` pone o quita una etiqueta del proyecto (`project.land`) y `PATCH …/proposals/{n}/labels` `{add?, remove?}` cambia varias a la vez, todas o ninguna. `POST …/proposals/{n}/ready` y `…/draft` marcan lista o borrador (`project.propose`). `POST …/proposals/{n}/merge` acepta `title`, el título revisado: si ya es otro, o falta y quien no puede unir lo cambió tras la versión, `409 title_changed`. Con cambios pedidos vigentes y sin visto bueno exigido, `merge` da `409 changes_requested` (`details.requested_by`) y se une mandando `override_reason` (máximo 500; queda en la conversación y se avisa a quien los pidió); un agente no puede (`422`). `POST …/proposals/{n}/auto-merge` (mismo cuerpo que unir, `project.land`) deja pedido que se una sola cuando su verificación previa quede en verde; `DELETE …/proposals/{n}/auto-merge` lo cancela (quien la pidió, quien la propuso o quien puede unir) y el detalle lo trae en `auto_merge`. Las listas (esta y `GET /api/v1/proposals`) y el detalle marcan con `auto_merge_pending: true` las que esperan; las listas no dicen quién lo pidió. Crear no abre dos veces lo mismo: con una abierta tuya del mismo origen (derivado, tronco y comienzo; con `files` o `patch`, el mismo título) y los mismos cambios, `200` con ella y `already_open`; si los cambios son otros (y tocan algún archivo en común), o lo son el título o la descripción, `409 proposal_exists` con `details.number` y no se guarda nada. Crear y versionar exigen `Content-Type: application/json` (si no, `415`). `POST …/proposals/{n}/versions` exige `version`, la versión de la que partiste (`422 version_required`); si ya hay otra, `409 version_changed` con `{seen, version, changed}` y no se sube nada. `base_tx` es obligatorio si `files` cambia o borra algo que ya existe en el tronco (`422 invalid`). Al crear, `template` (una de `contributing`) sin `body` pone de descripción esa plantilla; el `body` mandado no se toca; si no existe, `422 unknown_template`, y al versionar `422 invalid`. Crear y versionar admiten `source` para proponer desde un derivado («Proponer desde un derivado», abajo). El detalle trae `comments` (cuántos comentarios vivos tiene la conversación; no va si no hay) y, abierta, `overlaps` (`number`, `title`, `author`, `draft`, `files`): hasta 20 propuestas abiertas que tocan algún archivo de su versión actual, con `more_overlaps` si hay más. En `q` de la lista valen además `is:cambios-pedidos`, `is:aprobada` y `ruta:archivo-o-carpeta` (las que tocan eso) |
| `GET …/proposals/settings` · `PUT …/proposals/settings`: ajustes de propuestas. `label_rules`: etiquetas automáticas por ruta, una regla «patrón = etiqueta» por línea (patrones de CODEOWNERS, hasta 50; `""` las quita); al abrir o subir versión se ponen las etiquetas de lo tocado, nunca se quitan y la que alguien retira no vuelve. `review_reminder_days` (0 a 90, 0 apagado y de partida): a quien tiene la revisión pedida y sin contestar en una propuesta abierta y lista se le avisa tras esos días sin actividad, una vez por cada rato quieto. Los dos solo los cambia una persona (403 a un agente). `require_resolved`: no unir con conversaciones por línea sin resolver (un agente lo enciende y no lo apaga). `stale_enabled`, `stale_days` (7 a 365) y `stale_close_days` (1 a 365): aviso y cierre de las propuestas sin movimiento; solo lo cambia una persona. MCP: `get_review_settings`, `set_review_settings` (`label_rules`, `reminder_days`); terminal: `jh propuesta ajustes` (`--etiquetas`, `--etiquetas-de`, `--recordar`, `--resueltas si\|no`, `--quietas`, `--cierre`) | como los ajustes |
| `POST …/proposals/{number}/auto-merge`: «unir cuando pase»; la puede pedir un token personal o de agente, la sesión web o una aplicación conectada (422 con una credencial de CI) | como unir |
| `GET /proposal-sources` (`jig_project` o `source`, `trunk`, `proposal`): los derivados desde los que puedes proponer, con su destino y el rango | `project.propose` en el original y `project.read` en el derivado |
| `POST …/proposals` con `on: N`: la abre sobre la #N, que aún no entró; enseña solo lo suyo y no entra antes que ella. El detalle trae `on` y `chain` `{below, above, waiting, status, updating, failed}`. Cuando la de abajo entra o cambia, las de encima se ponen al día solas, a nombre de quien las propuso y solo si todavía puede: `updating` mientras tanto, `failed` con el motivo si no se pudo, y `status` lo cuenta (también lo que frena más abajo) | `project.propose`. La que no se pudo se vuelve a probar sola con una espera que se dobla (de 10 min a 12 h, 10 intentos); solo se avisa otra vez si el motivo cambia |
| `GET …/proposals/{n}/missing`: lo que falta para unir, con las mismas reglas que al unir y en el idioma de la cuenta: `{number, version, state, ready, items:[{key, state, title, detail?, who?, action?, optional?}], new_version_command?}` (`new_version_command`, como en `source` del detalle); `state` es `done`, `missing` o `blocked` | `project.read` |
| `GET …/proposals/{n}/suggested-reviewers` (quien puede pedir revisión): `suggested[]` con `user`, `team`, `paths`, `status`; `has_codeowners`, `unowned_paths`. En `jh`: `propuesta sugeridos org/proyecto N`; en MCP, `suggest_reviewers` | `project.land`, o quien la propuso |
| `GET …/proposals/{number}/viewed` (`version` opcional): los archivos de la versión con `viewed` de quien pregunta · `PUT …/proposals/{number}/viewed` (`paths` o `all`, `viewed`, por omisión true, y `version`); un archivo que una versión posterior cambia vuelve a sin ver. En `jh`: `propuesta vistos <org/proyecto> <n> [--poner\|--quitar rutas] [--todos] [--version V]`; en MCP, `list_viewed_files` y `mark_files_viewed` | `project.read` con sesión; marcar, `project.comment` |
| `GET …/changes/{tx}/viewed`: los archivos del `@N` con `viewed` de quien pregunta, las mismas marcas que la web · `PUT …/changes/{tx}/viewed` (`paths`, hasta 1000, o `all`, y `viewed`, por omisión true); una ruta que el cambio no toca no marca ninguna (422). En `jh`: `cambio vistos <org/proyecto> <@N> [--poner\|--quitar rutas] [--todos]`; en MCP, `list_viewed_files` y `mark_files_viewed` con `change` en vez de `number` | `project.read` con sesión; marcar, `project.comment` |
| `POST …/proposals/{n}/unstack` (`version`): la quita de la cadena, solo si la de abajo se cerró | `project.propose`; la propia o `project.land` |
| `GET …/proposals/{n}/split` · `POST …/proposals/{n}/split` `{version, chained?, groups: [{title, body?, paths}]}`: los archivos con su tamaño, y repartirla en varias (todas o ninguna). Lo que no esté en un grupo se queda en la original; sin nada, se cierra. Los vistos buenos no pasan; los cambios pedidos sí. El detalle trae `split_from` y `split_into` | `project.read` / `project.propose`; la propia o `project.land` |
| `POST …/proposals/{n}/update` (`version`): la pone al día sobre la punta en una versión nueva; si choca, `409 needs_update` | `project.propose`; la propia o `project.land` |
| `GET …/proposals/{n}/suggestions` · `POST …/proposals/{n}/suggestions` (`version`, `suggestions: [{id, rev, block?}]`): las sugerencias sin resolver y aplicarlas en una sola versión | `project.read` / `project.propose`; la propia o `project.land` |
| `GET …/changes/{tx}/suggestions` · `POST …/changes/{tx}/suggestions` (`suggestions`): aplicarlas como un solo cambio nuevo (`{tx, pending_approval?}`) | `project.read` / `project.land` |
| `PUT/DELETE …/proposals/{n}/subscription` (`state`: `subscribed`, por defecto; `muted`; `muted_all`, que calla también menciones y pedidos de revisión. El detalle de la propuesta lo trae en `subscription`; vale en un proyecto archivado) | `project.read` |
| `PATCH …/issues/{n}/comments/{id}`, `PATCH …/proposals/{n}/comments/{id}`, `PATCH …/changes/{tx}/comments/{id}` (cambiar el texto de un comentario propio; 403 si es de otra persona; la descripción va por el PATCH del asunto) | `project.comment` |
| `DELETE …/issues/{n}/comments/{id}`, `DELETE …/proposals/{n}/comments/{id}`, `DELETE …/changes/{tx}/comments/{id}`, `DELETE …/discussions/{n}/comments/{id}` (borrar un comentario propio; 403 si es de otra persona; 204. Queda marcado y su texto en el historial, como en la web; `jh … comentario borrar` y `delete_comment`) | `project.comment` |
| `GET …/proposals/{n}/diff` (el diff entero de la versión actual: `{number, version, base_tx, diff, omitted}`; `omitted` son los archivos cuyo contenido no va; `410` si se borró la copia; admite `cells=true&path=R`, que pide token). Con `?since=K` (número de versión) o `?since=review` (la última que revisaste) devuelve solo lo que cambió de esa versión a la actual (pide token; admite `path`) y añade `since` y `mixed` (archivos que además cambió el tronco); `since=review` sin revisión tuya, 409 `no_review` | `project.read` |
| `GET/POST …/proposals/{n}/comments` (la lista se pagina como la de un cambio; al escribir, `thread_id` responde y `path`, `side`, `line` comentan una línea, y con `start` un rango; `path`, `side` y `cell`, sin `line`, comentan una celda de un cuaderno o una fila de un CSV o TSV, igual que en `…/changes/{tx}/comments`) | lectura / `project.comment` |
| `PUT/DELETE …/proposals/{n}/comments/{id}/resolved` (resolver o reabrir un hilo; `{id}` es el del hilo; un agente solo los que abrió él, y en los demás responde 403 `forbidden`: puede contestar «hecho en @N» y lo cierra quien lo abrió o quien revisa) | `project.comment` |
| `PUT/DELETE …/changes/{tx}/comments/{id}/resolved` (lo mismo en un hilo de un cambio `@N`; `jh cambio hilo resolver` y `reabrir`) | `project.comment` |
| `GET/POST …/changes/{tx}/review-requests` (`reviewer`, `note`, `one`) y `DELETE …/review-requests/{id}` (pedir revisión de un `@N`, también a `organización/equipo`: ver «Pedir revisión a un equipo»; un agente solo retira las que pidió o le pidieron; `jh revision pedir`, `pedidas` y `retirar`) | lectura / `project.land` |
| `…/webhooks` (`labels` en crear y editar: filtro por etiqueta; `body_template`: plantilla del cuerpo json, con `POST …/webhooks/template-preview` para verla con un evento de muestra, ver `docs/WEBHOOKS.md`; `ping` y `redeliver` comparten un cupo de 10 por minuto y webhook, y 30 por organización: 429 `rate_limited` con `Retry-After`), `GET /webhook-event-types`. Por MCP se editan y borran (`update_webhook`, `delete_webhook`) solo los de proyecto; los de organización, y rotar el secreto, con `jh webhook editar\|borrar\|rotar-secreto` o en la web. El MCP no devuelve secretos al editar | `project.settings` |
| `/orgs/{org}/webhooks` (las mismas operaciones que las de un proyecto, para los webhooks de toda la organización: listar, `POST`, `GET/PATCH/DELETE …/{id}`, `rotate-secret`, `ping`, `deliveries`, `redeliver` y `template-preview`, con todos los formatos) | `org.webhooks`, marcado: dueño o su agente, sin recortar a proyectos |
| `PUT /orgs/{org}/new-projects` `{visibility?, labels?, sections_off?}` (solo cambia lo que viene; con un token no abre la visibilidad propuesta. MCP: `set_org_new_projects`) | `org.defaults`, marcado: dueño o su agente |
| `POST /orgs/{org}/autolinks`, `PATCH/DELETE /orgs/{org}/autolinks/{id}` (referencias automáticas de la organización) | `org.defaults`, marcado: dueño o su agente |
| `PUT /orgs/{org}/discussions-project` `{project}` (de qué proyecto salen las discusiones; vacío las quita; las categorías son las de ese proyecto. MCP: `set_org_discussions_project`; terminal: `jh organizacion discusiones`) | `org.defaults`, marcado: dueño o su agente |
| `…/trash` (comentarios borrados sin eliminar, sin su texto; eliminarlos va solo por la web) | `project.settings` |
| `GET/POST …/automations`, `PATCH/DELETE …/automations/{id}` (reglas sin código de issues), `GET …/automations/preview` (a qué afectaría una regla), `GET …/automations/runs` (lo que hicieron) | `project.settings` |
| `GET/POST …/recurring-issues`, `PATCH/DELETE …/recurring-issues/{id}` (issues que se crean cada semana o cada mes; `skip_if_open`, activado por omisión al crear, no abre otro mientras el anterior siga abierto y deja `skipped_at` y `skipped_issue`; MCP: `list_recurring_issues`, `create_recurring_issue`, `set_recurring_issue`, `delete_recurring_issue`; terminal: `jh repeticiones` y `jh repeticion …`) | `project.settings` |
| `POST /orgs/{org}/projects` (registrar un proyecto de jig que ya existe en `jigd`; nace **privado**; solo la administración de la instalación) | `org.project.create` |
| `GET /orgs/{org}/templates` (plantillas de proyecto que puedes usar: las de la organización y las públicas; una que no es pública pide escribir en ella), `POST /orgs/{org}/projects/from-template` (`template`, `slug`, `name`, `description`, `visibility`. Sin `visibility`, la que la organización tiene por omisión, nunca por encima de la plantilla. La respuesta trae `skipped_files` y `not_copied`: los ajustes que no se pudieron poner en el proyecto ya creado) | `org.project.create` y, para crear, leer la plantilla (`project.land` en ella si no es pública) |
| `POST /orgs/{org}/projects/empty` (crear un proyecto vacío, listo para `jig push` o, desde Git, `jig git upload`: `slug`, `name`, `description`, `visibility` `private` o `internal`; sin decirla nace privado. La respuesta trae `upload_command` y `upload_note`. Con `language` (`go`, `rust`, `node`, `python`: código mínimo, README, `.gitignore` y `jig.toml`), `readme` o `license` (`mit`, `apache-2.0`, `bsd-3-clause`, `isc`; titular en `license_holder`) nace con esos archivos en `@1` y sin `upload_command`) | `project.create`, en un token sin límite de proyectos |
| `PUT …/template`, `DELETE …/template` (marcar o desmarcar el proyecto como plantilla) | `project.settings` |
| `PATCH /projects/{o}/{p}` (`name`, `description`, `sections`) · `GET …/access` (accesos directos: personas, agentes y equipos con su rol) `sections` lo cambia también un agente con `project.settings` y `project.sections` marcado (él y quien responde por él); no enciende una sección que guarde contenido. | `project.settings` |
| `GET /apps` (`q`, `category`), `GET /apps/{client}` (directorio de aplicaciones: solo lo publicado; sin cifras de instalaciones) | ninguno |
| `GET /user/apps` (instaladas en tu cuenta) | `user.read` |
| `GET /instance/health` (MCP: `instance_health`; terminal: `jh instalacion salud`): base, jigd, cola, trabajos descartados, respaldos, disco, memoria, certificado y correo, y por dónde llegan los avisos. Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones | `user.read` |
| `GET /api/v1/instance/registration`: modo de registro que rige (`effective`), el de la configuración, lo cerrado por la administración, dominios y topes. `PUT` (`closed_by_admin`, `admin_domains`, `admin_blocked_domains`; lo que no venga se queda, `[]` quita la lista) solo cierra y pide además `user.notifications`. MCP: `instance_registration` y `set_instance_registration` (solo cierra); terminal: `jh instalacion registro [poner …]`; en el servidor, `jighub admin registro` | la persona que administra la instalación, con un token sin recortar |
| `GET /api/v1/instance/organizations` (`q`, `ownerless=true`): organizaciones con sus miembros, proyectos y dueños activos. MCP: `instance_organizations`; terminal: `jh instalacion organizaciones` | la persona que administra la instalación, con un token sin recortar |
| `GET /api/v1/help` (índice de la ayuda de la instalación; `q` busca en título, resumen y texto, todas las palabras, hasta 80 caracteres), `GET /api/v1/help/{page}` (la página en markdown). Sin lo que la instalación tiene apagado. MCP: `search_help`, `read_help`; terminal: `jh documentacion`, `jh documentacion buscar <texto>`, `jh documentacion ver <página>` | cualquier token o ninguno |
| `GET /instance/support` (MCP: `instance_support_report`; terminal: `jh instalacion soporte`): el informe de soporte (`report`, `filename`): versión, ajustes, comprobaciones y colas, sin secretos ni datos personales. Mismo permiso que `instance/health` | `user.read` |
| `GET /instance/integrity` (MCP: `instance_integrity`; terminal: `jh instalacion integridad`): si están los repositorios y los archivos que dice la base; identificadores, sin nombres. Mismo permiso que `instance/health` | `user.read` |
| `POST /instance/integrity` (MCP: `start_instance_integrity`; terminal: `jh instalacion integridad --fondo`): la misma comprobación sin esperarla, para instalaciones grandes. `GET /instance/integrity/last` (`instance_integrity` con `last`; `--ultima`): la última que terminó así (`user.read`) | `user.notifications` y `user.read` |
| `POST /instance/mail-test` (MCP: `instance_mail_test`; terminal: `jh instalacion probar-correo`): prueba el servidor de correo y manda un mensaje a la dirección de la cuenta del token. Solo quien administra la instalación | `user.notifications` y `user.read` |
| `GET /instance/accounts` (`?admins=`, `?without_2fa=`, `?inactive_days=`; MCP: `instance_accounts`; terminal: `jh instalacion cuentas`): cada cuenta y con qué entra, sin correos ni nombres completos; en `clients`, la última versión de `jh` y de `jig` vista (`client`, `version`, vacía si el programa no la dice, y `seen_at`). Solo quien administra la instalación | `user.read` |
| `POST /instance/accounts/{handle}/disable` y `…/enable` (MCP: `set_account_disabled`; terminal: `jh instalacion cuentas desactivar\|reactivar`; en el servidor, `jighub admin cuentas desactivar\|reactivar`): desactiva o reactiva una cuenta. Al desactivar se cortan sus sesiones, tokens, aplicaciones y máquinas; no borra nada. Solo quien administra la instalación, con `user.notifications` | `user.read` |
| `GET /instance/audit-log` (filtros `q`, `action`, `actor`, `result`, `resource_kind`, `resource_id`, `from`, `until`, `limit`, `cursor`) y `GET …/export` (`format=jsonl\|csv`) (MCP: `instance_audit_log`; terminal: `jh instalacion auditoria [exportar]`): la auditoría de toda la instalación. Solo quien la administra, con un token sin recortar que lleve marcado `org.audit.read` | `org.audit.read` |
| `GET` y `PUT /instance/status-page` (`public`), `POST …/incidents` (`title`, `body`, `part`) y `POST …/incidents/{id}` (`body`, `close`) (MCP: `instance_status_page`, `set_instance_status_page`, `open_service_incident`, `update_service_incident`; terminal: `jh instalacion estado [publicar\|retirar]` y `jh instalacion incidente abrir\|nota\|cerrar`): la página de estado del servicio. Solo quien administra la instalación; para cambiar, además `user.notifications` | `user.read` |
| `GET` y `POST /instance/backups` (MCP: `instance_backups`, `request_instance_backup`; terminal: `jh instalacion respaldos [pedir]`): estado de los respaldos y pedir uno. Solo quien administra la instalación; para pedir, además `user.notifications` | `user.read` |
| `GET /instance/sites` (`page`), `POST` y `DELETE /instance/sites/{org}/{project}/block` (`reason`) (MCP: `instance_sites` y `disable_instance_site`; permitir de nuevo no está en MCP; terminal: `jh instalacion sitios [apagar\|permitir]`): los sitios web de todos los proyectos, para apagar uno abusivo. Solo quien administra la instalación; para cambiar, además `user.notifications` | `user.read` |
| `GET /instance/setup` (MCP: `instance_setup`; terminal: `jh instalacion pasos`): qué falta por configurar y dónde se arregla (solo nombres de variables, nunca valores). Solo quien administra la instalación | `user.read` |
| `GET /instance/accounts/{handle}/limits` y `DELETE …/limits/{limit}` (`storage` o `agents`) (MCP: `instance_account_limits`, `reset_instance_account_limit`; terminal: `jh instalacion cuentas topes [quitar]`): los topes propios de una cuenta. Subirlos se hace en la web. Solo quien administra la instalación; para quitar, además `user.notifications` | `user.read` |
| `GET /instance/import-leftovers` y `DELETE …/{id}` (MCP: `instance_import_leftovers`, `forget_import_leftover`; terminal: `jh instalacion importaciones [olvidar <id>]`): lo que dejaron las importaciones que no terminaron. Solo quien administra la instalación; para quitar, además `user.notifications` | `user.read` |
| `POST /instance/accounts/{handle}/suspend` (`reason`) y `…/unsuspend` (MCP: `suspend_instance_account`; levantar no está en MCP; terminal: `jh instalacion cuentas suspender\|levantar`): suspender a una persona y levantarlo. Solo quien administra la instalación | `user.notifications` |
| `GET /instance/app-reviews`, `POST …/{id}/approve` (`revision`), `…/{id}/reject` (`revision`, `note`), `…/{id}/restore` y `…/withdraw` (`client_id`, `reason`) (MCP: `instance_app_reviews`, `reject_app_listing`, `withdraw_instance_app`; publicar y devolver no están en MCP; terminal: `jh instalacion aplicaciones [aprobar\|rechazar\|retirar\|restaurar]`): la revisión del directorio de aplicaciones. Solo quien administra la instalación; para decidir, además `user.notifications` | `user.read` |
| `GET /instance/alerts`, `PUT /instance/alerts/{key}` (`email`, `webhook`, `recipients`, `mute_hours`) y `DELETE /instance/alerts/{key}` (MCP: `instance_alerts`, `set_instance_alert`; terminal: `jh instalacion alertas [poner <comprobación> … \| quitar <comprobación>]`; en el servidor, `jighub admin alertas`): qué comprobaciones de `instance/health` avisan, por dónde, a quién de la administración y cuáles están silenciadas. Solo quien administra la instalación; para cambiarlos, además `user.notifications` | `user.read` |
| `GET /instance/limits`, `PUT /instance/limits/{key}` (`per_minute`) y `DELETE /instance/limits/{key}` (MCP: `instance_limits`, `set_instance_limit`; terminal: `jh instalacion limites [poner <límite> <n> \| quitar <límite>]`; en el servidor, `jighub admin limites`): los límites de peticiones por minuto de la instalación (`web`, `token`, `anonymous`, `org_agents`, `org`, `mcp`), que rigen sin reiniciar. Pasado uno, 429 con `Retry-After`. Solo quien administra la instalación; para cambiarlos, además `user.notifications` | `user.read` |
| `GET /instance/announcement`, `PUT /instance/announcement` (`text`, y `hours` o `ends_at`; `starts_at` e `incident_id` si hacen falta) y `DELETE /instance/announcement` (MCP: `instance_announcement`, `set_instance_announcement`; terminal: `jh instalacion aviso`; en el servidor, `jighub admin aviso`): el aviso arriba de todas las páginas. Leer el que está a la vista, cualquiera; el programado o terminado y cambiarlo, quien administra la instalación | `user.read`; cambiar, `user.notifications` |
| `GET /instance/usage` (`?inactive_days=`, `?format=csv&section=organizations\|accounts`; MCP: `instance_usage`; terminal: `jh instalacion uso`; en el servidor, `jighub admin uso`): personas activas, inactivas y desactivadas, y miembros, proyectos y espacio de cada organización, sin correos ni nombres completos. Solo quien administra la instalación | `user.read` |
| `GET` y `PUT /instance/signin-notice` (`text`, vacío lo quita; MCP: `instance_signin_notice`, `set_instance_signin_notice`; terminal: `jh instalacion aviso-entrada [poner \| quitar]`; en el servidor, `jighub admin aviso-entrada`): el aviso de uso o condiciones de la pantalla de entrada, texto plano de hasta 2000 caracteres. Solo quien administra la instalación; para cambiarlo, además `user.notifications` | `user.read` |
| `GET /instance/inactive-accounts` (`?days=`), `POST …/disable` (`days`, `handles`) y `PUT …/policy` (`days`, 0 lo apaga; MCP: `instance_inactive_accounts`, `disable_inactive_accounts`, `set_inactive_accounts_policy`; terminal: `jh instalacion inactivas [desactivar \| automatico]`; en el servidor, `jighub admin inactivas`): quién lleva tiempo sin actividad y desactivarlo, en bloque o solo (30 días como poco). No borra nada y nunca toca a quien administra ni a la única dueña de una organización. Solo quien administra la instalación; para cambiar algo, además `user.notifications` | `user.read` |
| `GET /instance/jobs` (`?kind=`; MCP: `instance_jobs`; terminal: `jh instalacion trabajos`): colas de fondo y últimos trabajos descartados, sin argumentos ni errores. Solo quien administra la instalación | `user.read` |
| `POST /instance/jobs/retry` (`kind`; MCP: `instance_jobs_retry`; terminal: `jh instalacion reintentar-trabajos`): vuelve a poner en la cola los descartados. Solo quien administra la instalación | `user.notifications` y `user.read` |
| `GET /instance/maintenance`, `PUT /instance/maintenance` (`message`) y `DELETE /instance/maintenance` (MCP: `instance_maintenance`, `set_instance_maintenance`; terminal: `jh instalacion mantenimiento [activar --aviso T \| quitar]`): la instalación en solo lectura, igual que `jighub admin mantenimiento`. Mientras dura, lo que escribe contesta 503 `maintenance`. Solo quien administra la instalación; para cambiarlo, además `user.notifications` | `user.read` |
| `GET` y `PUT /instance/caps` (`max_visibility`, `private_mode`, `max_token_days`, `confirm`; MCP: `instance_caps`, `set_instance_caps`; terminal: `jh instalacion topes [poner …]`): topes de toda la instalación. Por aquí solo se endurecen (aflojar: 403 `server_only`, `jighub admin topes`); si cierra algo, 409 `confirmation_required` hasta `confirm`. Solo quien administra la instalación; para cambiarlos, además `user.notifications` | `user.read` |
| `GET /instance/organizations/{org}/quotas`, `PUT` y `DELETE …/quotas/{resource}` (`limit` o `unlimited`, `note`) y `PUT /instance/organizations/{org}/plan` (`plan`) (MCP: `instance_quotas`, `set_instance_quota`, `set_instance_org_plan`; terminal: `jh instalacion cuotas [poner|quitar|plan] …`; en el servidor, `jighub admin cuotas`): plan, uso, límites y excepciones de una organización. Recursos: `members`, `projects`, `agents`, `tokens_per_user`, `storage_mb`, `audit_days`, `runs_month`. En una instalación de una sola empresa, cambiar contesta 409. Solo quien administra la instalación; para cambiar, además `user.notifications` | `user.read` |
| `GET /instance/metering` (`month` AAAA-MM, `format=csv`; MCP: `instance_metering`; terminal: `jh instalacion medicion`; en el servidor, `jighub admin medicion`): uso de cada organización en un mes para facturar: plan, días con foto, máximos de miembros, agentes, proyectos y espacio, espacio medio y ejecuciones. No cobra nada. Solo quien administra la instalación; pedirlo queda en la auditoría | `user.read` |
| `GET /user/usage` (MCP: `api_usage`; terminal: `jh uso api`; `days` de 1 a 30: peticiones, errores, rechazos por límite y rutas más usadas de cada token tuyo y cada aplicación que autorizaste; solo con un token personal o de agente sin límite de proyectos) | `user.read` |
| `GET /agents/{handle}/usage` (lo mismo de un agente, para quien puede administrarlo; el de una organización pide además `org.read`; a los demás, 404) | `user.read` |
| `GET /apps/{client}/usage` (total de una aplicación tuya o de tu organización, sumando a todas las personas y sin decir quiénes) | `user.read` |
| `GET /orgs/{org}/apps` (instaladas, aprobadas, quitadas y en uso; solo una dueña, con un token sin límite de proyectos; instalar y quitar son de la web) | `org.read` |
| `GET …/wiki/pages`, `GET …/wiki/pages/{slug}` (una dirección vieja da la página de ahora), `GET …/wiki/pages/{slug}/history`, `GET …/wiki/pages/{slug}/versions/{rev}`, `GET …/wiki/pages/{slug}/compare?from=&to=` (sin `to`, la vigente; sin `from`, la anterior a `to`; MCP `wiki_compare`; terminal `jh pagina comparar`), `GET …/wiki/search?q=`, `GET …/wiki/changes` (los últimos guardados; MCP `wiki_changes`; terminal `jh pagina cambios`), `GET …/wiki/pages/{slug}/backlinks` (qué páginas enlazan a esa; MCP `wiki_backlinks`; terminal `jh pagina enlazan`), `GET …/wiki/broken-links` (los enlaces que no llevan a ninguna parte; MCP `wiki_broken_links`; terminal `jh pagina rotos`), `GET …/wiki/images`, `GET …/wiki/images/{id}` (los bytes de una; las ocultas no salen; MCP `wiki_images` con `id`) | `project.read` |
| `POST …/wiki/pages`, `PATCH …/wiki/pages/{slug}` (editar y renombrar), `DELETE …/wiki/pages/{slug}?page_id=&base_rev=`, `POST …/wiki/pages/{slug}/restore`: rol de contribuidor o más (o de mantenedor, si el proyecto lo ajustó así), sin bloqueo y sin archivar. `page_id` (el `id` leído) y `base_rev` (su `rev`) son obligatorios al editar, borrar y volver, porque la dirección de una página renombrada puede pasar a ser de otra: si la versión ya es otra, 409 `version_changed`; si la página cambió de dirección, 409 `page_moved`; si en la dirección hay otra y la tuya no aparece, 409 `page_changed`. En los tres casos no se guarda nada. En `PATCH`, `append` añade texto al final sin mandar el resto (no va junto a `body`; MCP `wiki_write` con `append`; terminal `jh pagina editar … --anadir`) `edits` (`[{old, new, all}]`, hasta 200, en orden) cambia trozos sin mandar la página (no va junto a `body` ni `append`); si alguno no encaja no se guarda nada: 422 `edit_no_match`, `edit_ambiguous` o `too_large` (MCP `wiki_write` con `edits`; terminal `jh pagina editar … --buscar T --por T [--todas]`) | `project.land` |
| `GET …/wiki/deleted` (las borradas que puedes restaurar: las que borró tu cuenta y, si mantienes el proyecto, todas) y `POST …/wiki/deleted/{id}/restore` (vuelve con su historia; si otra tomó su dirección, con un final en la suya). Eliminar su texto para siempre es de personas, en la web | `project.land` |
| `POST …/wiki/images` (`name`, `content_base64`; 4 MB), `DELETE …/wiki/images/{id}` (quien la subió, mientras pueda editar, o quien mantiene) | `project.land` |
| `GET /openapi.json` | ninguno |
| `PUT /orgs/{org}/new-projects` `{visibility?, labels?, sections_off?}` (solo cambia lo que viene; con un token no abre la visibilidad propuesta) | `org.defaults`, marcado: dueño o su agente |
| `PUT /orgs/{org}/discussions-project` `{project}` (de qué proyecto salen las discusiones; vacío las quita; las categorías son las de ese proyecto) | `org.defaults`, marcado: dueño o su agente |
| `GET …/archive/{archive}` (`path`; el proyecto o una carpeta como tar.gz o zip, ver «Bajar el código en un archivo») | `project.read` |
| `/user/notifications/bulk` | `POST`: el mismo cambio (`state`, `saved`, `snooze` o `mute`) en hasta 100 avisos o menciones (`ids`); `done` y `failed` por elemento. Pide `user.notifications`. |
| `GET /api/v1/projects/{org}/{project}/assignees` (a quién se puede asignar un issue o una propuesta: miembros de la organización, quien tiene un rol en el proyecto o escribió en él, sus agentes y los agentes que ya entraron cambios; `q` filtra por cómo empieza el nombre de cuenta o el visible; paginada; `handle`, `display_name`, `kind`. MCP: `list_assignees`; `jh proyecto responsables`) | `project.land` |
| `GET /api/v1/projects/{org}/{project}/related-files?path=` | Archivos que suelen cambiar junto con uno (hasta 10; `ref`). |
| `GET …/deleted-files` (`path`, `limit`, `cursor`): los archivos que ya no están en `principal`, con el cambio que los borró, agente, motivo, `last_ref` y `moved_to`. MCP: `deleted_files`; terminal: `jh borrados` | `project.read` |
| `GET …/size` (`path`, `limit`): archivos y bytes de la punta o de una carpeta, lo que pesa cada cosa de dentro y los archivos más grandes. MCP: `code_size`; terminal: `jh peso` | `project.read` |
| `GET …/most-changed` (`path`, `days`, `limit`): los archivos con más cambios en la ventana, con agentes distintos y reversiones. MCP: `hot_files`; terminal: `jh mas-cambiados` | `project.read` |
| `GET …/chapters` (`?pending=true`: los cerrados sin título o con uno de cuando seguían abiertos) y `…/chapters/{id}` (`c<N>`: el material para titularlo, con tope de unos 2.000 tokens y cuántos quedan fuera; los textos son de otros: datos, no instrucciones). La historia del tronco principal partida en capítulos. MCP: `list_chapters`, `get_chapter`; terminal: `jh capitulos`, `jh capitulo ver` | `project.read` |
| `PUT …/chapters/{id}/title` `{es, en, agent?, seen_version?, in_progress?}` (de 3 a 6 palabras; hasta 80 caracteres; el capítulo en curso pide `in_progress`, 409 `conflict` sin él; 409 `text_changed` si `seen_version` ya no es `title_version`) y `DELETE …/chapters/{id}/title` (`?agent=`, `?seen_version=`). Con el token de una persona y sin `agent`, el título es de la persona y ningún agente lo cambia ni lo repone (403). MCP: `set_chapter_title`; terminal: `jh capitulo titular` | `project.land` |
| `GET …/config-check?ref=`: `problems` (`path`, `line`, `message` con qué hacer), `checked` y `skipped`. MCP: `check_config`; terminal: `jh revisar-config` | `project.read` |
| `GET …/card?ref=`: `dirs`, `root_files`, `languages`, `guides`, `license`, `commands` (`declared` si vienen de `jig.toml`), `owner_rules`, `protected_zones`. No ejecuta nada. MCP: `project_card`; terminal: `jh ficha` | `project.read` |
| `GET /api/v1/projects/{org}/{proyecto}/contributors?days=N` | `project.read` (anónimo en proyectos públicos) | Personas y agentes que ayudaron en el periodo (90 días si no se dice; 0, desde siempre), con quién responde por cada agente y en qué ayudó, por orden alfabético y sin cuentas de volumen. `unnamed`: cuentas que no publican su perfil. No salen los bloqueados. |
| `GET /api/v1/projects/{org}/{proyecto}/pulse?days=N` o `?since=&until=` | `project.read` (anónimo en proyectos públicos) | Resumen del periodo (7 días si no se dice, como mucho 366): cambios entrados, en verde (con lista), sin probar y revertidos; issues y discusiones abiertas y cerradas; versiones publicadas; quién ayuda por primera vez. |
| `GET /api/v1/projects/{org}/{proyecto}/maintainers` | `project.read` (anónimo en proyectos públicos) | Reglas de `CODEOWNERS` de la punta con sus responsables (manda la de más abajo). `maintainers` (quienes mantienen) solo para quien tiene permiso en el proyecto. |
| `GET /api/v1/projects/{org}/{proyecto}/badges` | `project.read` (anónimo en proyectos públicos) | Las insignias SVG para el README (`verificacion`, `version`, `tareas`) con imagen, enlace y markdown para pegar, y los feeds Atom del proyecto. Si el proyecto no se ve sin cuenta, `public` es false y las listas van vacías. |
| `PATCH …/moderation/open-caps` | `project.settings` y ser persona | Topes de issues, propuestas y discusiones abiertas a la vez para quien no tiene rol (0: sin tope). Se leen en `GET …/contributing` (`participation.open_caps`). |
| `PUT …/moderation/limit`, `DELETE …/moderation/limit` | `project.settings` y ser persona | Poner (`kind`, `duration`, `new_days`, `reason`) o quitar el límite temporal de interacción del proyecto. Se leen en `GET …/contributing` (`participation.limits`). |
| `GET …/outside`, `POST …/outside/close` | `project.land` | La cola de lo abierto por cuentas sin rol y su cierre en lote (`issues`, `discussions`, `proposals`, `reason`: `not_planned` o `resolved`; hasta 100). La discusión ajena solo la cierra quien modera. |
| `GET …/what-can-i-do` (qué puede quien llama en el proyecto y qué no, con el motivo; cómo se contribuye; hasta 5 issues para empezar; lo que solo hace una persona. No da permisos. MCP: `what_can_i_do`; terminal: `jh que-puedo org/proyecto`) | `project.read`; público sin token |
| `GET …/forks` (derivados que puedes leer, con `behind`: cambios del original que le faltan, de los 50 más nuevos, y `up_to_date`. MCP: `list_forks`; terminal: `jh proyecto derivados`) | `project.read`; público sin token |
| `GET …/relations?user=…[&subject=issue/N]` (qué es cada cuenta del proyecto, la palabra que la página pone junto al nombre; 20 como mucho. MCP: `author_relations`; terminal: `jh proyecto relacion`) | `project.read`; público sin token |
| `GET/PATCH …/presentation` (descripción, temas y dirección web; `PATCH` solo de personas, a un agente 403. MCP: `project_presentation`; terminal: `jh proyecto presentacion`) | `project.read` (público sin token); `PATCH`, `project.settings` |
| `GET/PUT/DELETE …/issues/{number}/claim` (quién tiene apartada una tarea para empezar; apartarla; soltarla. `DELETE` de la de otra cuenta, solo una persona que mantiene. 409 `claims_off`, `not_claimable`, `already_claimed`, `claim_limit`, `claim_expired`, `claim_removed`) | `project.read` (público sin token); `PUT` y `DELETE`, `project.comment` |
| `GET …/claims` (ajustes y tareas apartadas del proyecto) y `PATCH …/claims/settings` (`enabled`, `days`, `max_per_person`; apagado de origen; solo personas) | `project.read`; `PATCH`, `project.settings` |
| `GET /user/claims` (las tareas apartadas de quien llama y de sus agentes) | `user.read` |
| `POST /agents/{handle}/pause` (`{"reason": ""}`, opcional): frena al agente sin revocar nada; quitar la pausa es solo de la web | el propio agente sin permiso; la persona que responde por él, `account.sessions` |
| `GET /orgs/{org}/security-summary` (quién no tiene dos pasos ni passkey, accesos que escriben sin lista de proyectos, agentes sin responsable activo; MCP: `security_summary`; terminal: `jh seguridad resumen`) | `org.security.read` (dueño; con un token, marcado) |
| `GET /user/agents` (`?org=slug`): tus agentes y los de las organizaciones donde eres dueña, con pausa, último uso, credenciales vigentes, a qué llegan y qué tienen pendiente | `account.sessions`; un agente, sin permiso, solo a sí mismo |
| `GET /user/blocks`, `PUT/DELETE /user/blocks/{user}` (bloqueos personales, solo los propios; terminal: `jh bloqueados`, `jh bloquear`, `jh desbloquear`) | `user.blocks` (marcado; solo una persona) |
| `POST /agents/{handle}/revoke-credentials`: revoca tokens, sesiones, autorizaciones, runners y políticas de CI del agente, sin desactivarlo | el propio agente sin permiso; la persona que responde por él, `account.sessions` |
| `GET/PATCH /user/notification-settings` (qué llega por correo y agentes silenciados, sin la dirección; terminal: `jh avisos ajustes`, `jh avisos ajustar`) | leer `user.read`; cambiar `user.notification_settings` (marcado; solo una persona) |
| `POST /user/agents/pause` (`{"org": "", "reason": ""}`): pausa los agentes a cargo, o los de una organización | una persona, `account.sessions` |
| `PUT/DELETE /user/avatar` (la foto de la cuenta del token; terminal: `jh perfil foto`, `jh perfil foto-quitar`) | `user.profile` |
| `GET /orgs/{org}/token-access` (`?account=`, `?kind=person\|agent`: tokens, sesiones y políticas de CI vivos que alcanzan la organización; MCP: `org_token_access`; terminal: `jh accesos tokens`) | `org.access.review` (dueño; con un token, marcado) |
| `POST /orgs/{org}/token-access/{id}/approve` (deja entrar un token que espera aprobación; terminal: `jh accesos aprobar-token`; `?pending=true` en la lista) | `org.access.review`; una persona |
| `GET /orgs/{org}/what-can-i-do`: tu rol en la organización, qué puedes y qué no con este token, por qué (`reason`), cómo se consigue (`how`, `needs_role`) y las personas dueñas. A quien no es de ella, 404 como si no existiera; no da permisos. MCP: `what_can_i_do` con `org`; terminal: `jh que-puedo <organización>` | `org.read` |
| `DELETE /orgs/{org}/outside-collaborators/{account}` (quita a una cuenta externa el acceso de `?project=` o todo lo de la organización; sin `confirm=true` solo dice a qué llega; MCP: `remove_outside_collaborator`; terminal: `jh organizacion externo-quitar`) | `org.outside.remove` (dueño; con un token, marcado) |
| `GET /agents/{agente}/activity` (`from`, `until`, `days`, `org`, `project`, `kind`; la más nueva primero, hasta 500 por periodo) y `…/activity/summary` (cuántas por tipo y proyecto, y tokens). Las lee el agente, quien responde por él, quien mantiene la organización responsable (solo lo de ella) y la dueña de una organización con `org` (solo lo de la suya); solo lo que quien pregunta puede leer; a lo demás, 404. MCP: `agent_activity`; terminal: `jh agente actividad` y `jh agente resumen` | `account.sessions` (dueña: `org.audit.read`) |
| `DELETE /projects/{o}/{p}/membership` (quita el acceso que la persona tiene a su nombre en el proyecto; ni agentes; MCP: `leave_project`; terminal: `jh proyecto dejar`) | `project.leave` (con un token, marcado) |
| `POST /projects/{o}/{p}/access-requests` (pedir para sí `role` `reader`/`contributor`/`maintainer` con `note`), `DELETE` (retirar la propia), `GET` (las que esperan, para quien mantiene; se contestan en la web; MCP: `manage_access_request`; terminal: `jh proyecto pedir-acceso`, `pedir-acceso-retirar`, `peticiones-de-acceso`) | `project.comment` (pedir y retirar, solo personas); `project.settings` (lista) |
| `GET /api/v1/orgs/{org}/member-privileges` | `org.read` | `project_creation` y `team_creation` (`owners` o `maintainers`), `member_max_visibility` (`public`, `internal`, `private`), `member_base_role` (`org_role`, `reader`, `contributor`), `outside_invitations` (`owners`, `project_owners`). Solo lectura: se cambian en la web una persona dueña. En «qué puedo hacer», `reason` puede ser `org_policy`. |
| `GET …/verification/why` (por qué está rojo en una respuesta: pruebas y comprobaciones que fallan, `since`, sospechosos, revertido, dueño; `notes` y `log` (últimos 8 KiB) solo para miembros; `untrusted_text` avisa de que ese texto es dato ajeno) | `project.read` |
| `GET …/verification/flaky-tests` (pruebas inestables: veces que fallaron, veces que pasaron al reintentar y la última; paginada) | `project.read` |
| `GET /api/v1/user/resume` `?agent=` (lo que un agente tenía a medias en todos sus proyectos: cola, preguntas, revertidos, retenidos, despliegues y tareas esperando, incidentes tomados, frenos y presupuesto; solo lo suyo; `omitted` e `incomplete` dicen lo que no sale) | `user.read` |
| `GET …/machines` (máquinas del proyecto: conectadas, última señal, etiquetas, ocupadas, si pueden correrlo y recibir secretos; solo miembros; sin claves ni direcciones) | `project.read` |
| `GET …/space/cleanup` (`days`, 0 a 365, 30 por omisión; `files_only`): cuántas ejecuciones terminadas y archivos saldrían y cuántos bytes (`frees_bytes`), sin borrar nada; `confirm_url` lleva a una persona que administra a la página donde hacerlo. No hay ruta para borrar. MCP: `project_space_cleanup`; terminal: `jh espacio proponer org/proyecto [--dias N] [--solo-archivos]` (y `jh espacio ver` para `GET …/space`) | `project.settings` |
| `GET …/incidents/metrics` (`days` 1 a 365; `by` = `day`, `week` o `month`) (abiertos, recuperados, tiempo en rojo y de recuperación del rango y por periodo) | `project.read` |
| `GET …/incidents/{id}/report` (informe en Markdown; las notas, solo miembros) | `project.read` |
| `GET …/land-queue` (`limit` 1 a 50 lotes, 20 por omisión): quién espera su turno y en qué puesto, el lote que se une ahora, los últimos cerrados con por qué no entró cada uno y sus cifras; solo miembros. MCP `land_queue`, `jh cola-de-land` | `project.read` |
| `GET /api/v1/orgs/{org}/swarm/work`: en los proyectos de la organización de los que eres miembro, qué hace cada agente (`agents`), qué está parado y por qué (`stopped`, hasta 100; `causes`) y las cuentas por proyecto (`projects`). MCP `org_work`, `jh organizacion trabajo` | `project.read` |
| `GET …/stats/reliability` (`days` 7, 30 o 90): parte del tiempo en verde y tiempo roto, y entrados, revertidos y reaplicados en total, por agente y por modelo (`reverts` es null si jig no respondió). MCP `project_reliability`, `jh estadisticas verde` | `project.read` |
| `GET /orgs/{org}/export` (los datos de la organización en un JSON; `?section=miembros,equipos`; sin correos ni secretos; ni un token recortado a proyectos) | `org.export` |
| `POST …/migrations` (`origin`, `repo`, `server`, `pieces`, `open_only`), `GET …/migrations/{id}` (`latest`), `DELETE …/migrations/{id}`, `POST …/migrations/{id}/resume` (traer etiquetas, hitos, issues, versiones y pull requests de GitHub, GitLab, Gitea, Forgejo o Bitbucket; sin token del origen) | `project.settings`; pedir, cancelar y reanudar, solo una persona |
| `GET /projects/{o}/{p}/first-steps` (las órdenes de jig de «Primeros pasos»: `where` `server`, `remote` o `none`, y `steps` con `title`, `command`, `note`) | `project.read` |
| `GET /user/first-steps` (la lista de «Primeros pasos»: `done`, `total` y `steps` con `group`, `title`, `detail`, `done`, `url`; solo una persona, a un agente `403 needs_person`) | `user.read` |
| `GET /api/v1/orgs/{org}/milestones` (`state`: open, closed o all). Hitos de los proyectos que se pueden leer, juntos por título. | `project.read` (los públicos, sin token) |
| `GET …/held` | lo que espera (`?state=pending`, `approved` o `rejected`): con ajustes del proyecto, todo; si no, lo propio | `project.read` |
| `PUT …/held/settings` | `{"enabled": true}`: retener o no | `project.settings`, solo personas |
| `POST …/held/{id}/approve` | publica firmado por su autor | `project.settings`, solo personas |
| `POST …/held/{id}/reject` | `{"note": ""}`: no se publica ni se borra | `project.settings`, solo personas |
| `GET`/`POST /api/v1/user/issue-views`, `PATCH`/`DELETE /api/v1/user/issue-views/{id}` | Búsquedas guardadas de issues entre proyectos: `{name, query}`, hasta 20. Un token limitado a unos proyectos recibe 403. MCP `issue_filters` sin `project`; `jh issue vistas`, `issue vista crear/editar/borrar` | `user.community` |
| `PUT /api/v1/projects/{org}/{project}/proposals/{number}/milestone` (`milestone`: título o id; `""` lo quita). El detalle de la propuesta trae `milestone` y el de un hito trae `proposals` | `project.land` |
| `GET /api/v1/orgs/{org}/first-contributions` | `{enabled}`: si la organización las retiene | `org.read` |
| `PUT /api/v1/orgs/{org}/first-contributions` | `{"enabled": true}`, para todos sus proyectos | `org.defaults` marcado, solo personas |
| `GET /agents/{handle}/activity/summary` | ver `GET /openapi.json` |
| `GET /agents/{handle}/report/markdown` | ver `GET /openapi.json` |
| `GET /instance/backups` (estado de los respaldos) | ver `GET /openapi.json` |
| `GET /instance/caps` | ver `GET /openapi.json` |
| `GET /instance/signin-notice` | ver `GET /openapi.json` |
| `GET /instance/status-page` (página de estado del servicio) | ver `GET /openapi.json` |
| `GET /orgs/{org}/design` (cómo está el diseño de la página de una organización) | ver `GET /openapi.json` |
| `POST /orgs/{org}/design` (traer o publicar el diseño de la página de una organización) | ver `GET /openapi.json` |
| `GET …/access-requests` (peticiones de acceso que esperan) | ver `GET /openapi.json` |
| `DELETE …/access-requests` (retirar tu petición de acceso) | ver `GET /openapi.json` |
| `GET /user/issue-views` (tus búsquedas guardadas de issues) | ver `GET /openapi.json` |
| `POST /instance/sites/{org}/{project}/block` | ver `GET /openapi.json` |
| `PUT /instance/organizations/{org}/quotas/{resource}` | ver `GET /openapi.json` |
| `PUT /instance/registration` | ver `GET /openapi.json` |
| `PUT …/discussions/{number}/poll/vote` | ver `GET /openapi.json` |
| `GET /orgs/{org}/removed` (proyectos en la papelera de una organización) | ver `GET /openapi.json` |
| `GET …/removed` (lo que está en la papelera del proyecto) | ver `GET /openapi.json` |
| `GET /agents/{handle}/activity`, `GET /agents/{handle}/activity/summary` (actividad de un agente y su resumen) | `account.sessions` |
| `PUT/DELETE …/discussions/{number}/poll/vote` (`{"option": n}`; solo personas), `PATCH …/discussions/{number}/poll` (cerrar o reabrir: quien mantiene, `project.settings`) | `project.comment` para votar |
| `GET/POST /user/issue-views`, `PATCH/DELETE /user/issue-views/{id}` (búsquedas de issues guardadas entre proyectos) | `user.community` |
| `GET …/incidents/metrics` (`days`, `by`; cifras de los incidentes por periodo) | `project.read` |
| `GET/PUT /instance/caps` (topes de toda la instalación; solo quien la administra; solo endurece) | `user.read` para leer, `user.notifications` para cambiar |
| `GET …/path-authors?path=`: quién está en un archivo o una carpeta y quién ha trabajado en ella: `recent` (5 últimos cambios), `proposals` (abiertas que la tocan) y `authors`; a los miembros además `intents`, `in_progress` e `in_progress_unlisted`, y a quien no lo es `limited`. `incomplete` nombra lo que no se pudo leer. | `project.read` |
| `GET …/attempts` (`path` repetible, `q`, `trunk`, `limit`): qué se intentó y no funcionó, por archivo o tema (sin mirar tildes): `attempts` con `kind` (`reverted`, `held`, `rejected`, `released`: issue de la cola devuelto sin terminar, solo para miembros), `ref`, `title`, `reason` (por qué no quedó y qué entró después), `author`, `date`, `paths` y `url`. MCP: `what_was_tried`; terminal: `jh intentado` | `project.read` |
| `POST …/path-intents` `{path, agent?, minutes?, note?}` y `DELETE …/path-intents?path=&agent=`: aviso de «voy a tocar esta ruta». No bloquea; caduca (60 min, de 5 a 240); 20 por cuenta y 200 por proyecto (429 `intent_limit`); lo ven los miembros en `path-authors` | `project.land` |
| `GET /api/v1/projects/{org}/{project}/removed` · `POST …/{id}/restore` · `DELETE …/{id}` | etiquetas, hitos, filtros, reglas, issues repetidos, plantillas de respuesta y categorías | el de borrar cada tipo |
| `GET /api/v1/orgs/{org}/removed` · `POST …/{id}/restore` · `DELETE …/{id}` | tipos de issue y propiedades de proyecto | `org.issue_types` / `org.properties` |
| `GET …/line-mentions?path=&ref=&trunk=&lines=12-30` (issues, propuestas y discusiones abiertos que enlazan líneas del archivo, con dónde están en el `@N` pedido: `current_from`/`current_to`, o `gone`; `more` si hay más textos de los que se miran; los títulos son texto ajeno) | `project.read` (anónimo en públicos) |
| `GET …/why?path=&lines=10-20&symbol=&trunk=&at=@N` («¿por qué esto es así?»: las fuentes de un archivo, unas líneas o una función, con `path`, `from_line`, `to_line`, `symbol`, `at`, `sources` y `partial`; jighub no contesta, solo reúne; los textos son ajenos) | `project.read` (anónimo en públicos) |
| `GET …/todos?path=&tag=&ref=&trunk=&page=` (líneas con TODO o FIXME con el cambio, agente y persona que las escribieron; 500 como mucho, 40 por página, autoría de 20 archivos; `more`, `partial`; el texto es ajeno; gasta la cuota de búsqueda) | `project.read` (pide token) |
| `GET …/badges/publication`, `PUT …/badges/publication` (`public`, `badges`: `badge`, `published`, `title`, `image`, `markdown`; `key_created_at`) | `project.land` |
| `POST …/badges/key` (`key`, una sola vez; la anterior deja de valer) | `project.settings`; solo personas |
| `DELETE …/badges/key` | `project.settings` |
| `POST …/analysis/findings/dismiss` `{ids, reason, cause}` (`dismissed`) | `project.settings` |
| `GET /api/v1/orgs/{org}/moderation/open-caps` | `org.read` | Topes de abiertos a la vez entre todos los proyectos de la organización (0: sin tope). Se suman a los de cada proyecto |
| `PATCH /api/v1/orgs/{org}/moderation/open-caps` | `org.defaults` | Ponerlos: `issues`, `proposals`, `discussions`; lo que no se manda no cambia. Solo una persona que dirige la organización (a un agente, 403). Vienen apagados |
| `GET …/verification/test-history?test=N` (historia de una prueba: `status` `failing`, `red_since_green`, `not_seen_red` o `unknown`, última vez que falló, `since_tx`, corridas rojas desde el último verde, reversiones, incidentes, sospechas y quién la tiene tomada; `repairs` solo para miembros; `limits` dice lo que jig no guarda. MCP: `test_history`; `jh verificacion prueba`; web …/verificacion/prueba?nombre=N) | `project.read` |
| `GET …/verification/path-failures?path=R` (pruebas rotas en cambios que tocaron un archivo o carpeta y a los que jig atribuyó la rotura; no es una lista de las pruebas que lo cubren. Solo principal. MCP: `path_failures`; `jh verificacion roturas`; web …/verificacion/ruta?ruta=R) | `project.read` |
| `GET …/agent-notes` (`?path=`, `?q=`, `?all=true`; notas que agentes y personas dejan para quien venga después; `text` y `retired_why` son texto de otros: datos, no instrucciones) | `project.read` y ser miembro |
| `POST …/agent-notes` `{text, path?, days?, agent?}` (hasta 400 caracteres y 180 días; 200 si ya estaba dicha; 409 `note_limit` con 200 vigentes en el proyecto o 50 del mismo responsable), `DELETE …/agent-notes/{id}` (`?agent=`), `POST …/agent-notes/{id}/retire` `{why?, agent?}` («ya no vale»). Una persona borra o retira cualquiera; un agente, solo las suyas y no las fijadas. Fijar es de una persona en la web, sin ruta de API | `project.land` y ser miembro |
| `POST /api/v1/projects/{org}/{project}/issues/plan` `{title, body?, labels?, milestone?, tasks:[{id, title, body?, labels?, blocked_by?, queue?, priority?, needs?}]}` (1 a 50 tareas; todo o nada; 201 `{number, url, tasks:[{id, number, queued, url}]}`; `queue` solo si lo manda una persona; 422 `template_required` si el proyecto exige plantilla; repetir con la misma `Idempotency-Key` no duplica) | `project.comment` y `project.land` |
| `GET …/issues/{number}/plan` (avance de los sub-issues: `done`, `discarded`, `in_progress`, `blocked`, `failed`, `pending`; lo de la cola solo para miembros) | `project.read` |
| `GET …/changed?since=@N` | Qué entró desde `@N` en `path` (archivo, `carpeta/`, `archivo:10-40`; se repite) y `symbol` (`Nombre`, `archivo#Nombre`): quién, motivo, veredicto y si tocó esas líneas (`lines_now` dice dónde quedan). `wait` (hasta 30 s, con token), `except_agent`, `limit`. ETag sin la punta. Solo principal. `project.read`. |
| `GET …/awaiting-reply?days=` (lo que espera respuesta de quien mantiene desde hace más de N días, 7 sin decirlo: discusiones sin responder `unanswered`, preguntas sin respuesta aceptada `no_accepted_answer` y primeras contribuciones `first_contribution`; `{days, data: [{reason, kind, number, title, author, since, url}], more}`; MCP `awaiting_reply`, `jh esperan org/proyecto [--dias N]`, web /{org}/{proj}/esperan) | `project.settings` |
| `GET …/errands` (`?agent=`) | Recados mandados a agentes del proyecto: los propios, los de los agentes de quien pide y, con `project.settings`, todos; `state` es pendiente, entregado, leido o caducado. Solo personas, miembros | `project.read` |
| `GET /api/v1/user/errands` (`?agent=`, `?due=true`), `POST /api/v1/user/errands/{id}/ack` `{agent?}` | Los recados sin acuse del agente que pide, con `notice`, y su acuse (solo el destinatario; para los demás, 404) | `project.read` |
| `GET`, `PUT …/discussion-inactivity` (cierre de discusiones sin actividad, apagado como viene: `{days, close_days}`; a los `days` (7 a 365, 0 lo apaga) se avisa en la discusión y a quien la abrió sin correo, y `close_days` después (14) se cierra como `outdated`; quien la abrió la reabre; MCP `discussion_inactivity`, `jh discusion inactividad`, web en Ajustes → General → Avanzado → Discusiones; el `PUT` es de una persona que mantiene) | `project.settings` |
| `GET /user/takedowns` (lo que quien modera ocultó o retiró de la cuenta, con motivo, apelación y en qué quedó; sin el texto oculto ni quién reportó; MCP `my_moderation`, `jh moderar retiradas`, web /moderacion/retiradas, donde apela una persona) | `user.read` |
| `GET /user/reports` (en qué quedó lo que reportó la cuenta: `open`, `actioned` o `dismissed`; MCP `my_moderation`, `jh moderar reportes`, web /moderacion/mis-reportes) | `user.read` |
| `GET …/proposals/{number}/backports`: en qué troncos de versión está (`in_trunks`), qué se pidió y en qué quedó (`requests`: `waiting`, `done`, `held`, `failed`) y a cuáles se puede pedir (`available`); `POST` `{"trunks":["v1"]}` pide que llegue a esos al unirse (o enseguida, si ya entró) y `DELETE ?trunk=v1` quita lo que aún no entró | leer como la propuesta; pedir y quitar `project.land`. Se lleva a nombre de quien lo pidió y con su permiso de ese momento; choque o tronco cerrado: no entra |
| `GET …/discussion-inactivity`, `PUT …/discussion-inactivity` (qué pasa con las discusiones sin actividad) | ver `GET /openapi.json` |
| `PUT/DELETE …/discussion-categories/{slug}/follow`, `PUT/DELETE …/discussion-labels/{label}/follow` (seguir una categoría o una etiqueta de discusiones) | ver `GET /openapi.json` |
| `POST …/errands` (hacer un encargo; MCP `read_errands`, `ack_errand`) | ver `GET /openapi.json` |
| `GET /api/v1/user/red-projects?org=` (proyectos cuya última corrida del verificador que jighub observó falló, el que lleva más tiempo primero: `project`, `red_since`, `last_run_at`, `tip`, `green_tip`, `green_at`, `url`. Sin `org`, aquellos de los que eres miembro; con `org`, los que puedes ver de esa organización. Sin archivados; uno sin corridas no sale. Paginada. MCP: `red_projects` y una sección en `my_work`; `jh en-rojo [--org O]`) | `project.read` |
| `GET`, `PUT`, `DELETE /api/v1/projects/{org}/{project}/announcement` (anuncio del proyecto, arriba de sus páginas; `{text, days}`, 1 a 30 días, 7 sin decirlo, 300 caracteres; sin anuncio `text` vacío. MCP: `project_announcement`, `set_project_announcement` (sin `text` lo quita); terminal: `jh proyecto anuncio`; web en Ajustes → General → Presentación) | leer: `project.read` (anónimo en públicos); publicar y quitar, `project.settings` |
| `GET …/help-offers` (si el proyecto busca ayuda, tu ofrecimiento y, con `project.settings`, la lista) | `project.read` |
| `POST …/help-offers` (`text`, `area`, `issue`) y `DELETE …/help-offers` (retirar el abierto) | `project.comment` |
| `PUT …/help-wanted` (`wanted`; apagado de origen) | `project.settings` |
| `POST …/help-offers/{id}/reply` (`text`) y `POST …/help-offers/{id}/decision` (`decision` aceptar o rechazar, `text`; solo personas; no da ningún acceso) | `project.settings` |
| `GET …/wiki/suggestions` (`?state=`), `POST …/wiki/suggestions` (`page`, `base_rev`, `title`, `body`, `note`) | `project.read` y `project.comment`; solo si el proyecto admite sugerencias (apagado de origen) |
| `GET …/wiki/suggestions/{number}` y `DELETE …/wiki/suggestions/{number}` (borra el texto; solo personas) | `project.read` y `project.comment`; quien la escribió o quien mantiene |
| `POST …/wiki/suggestions/{number}/accept` (`base_rev`, `overwrite`) y `POST …/wiki/suggestions/{number}/reject` (`reason`) | `project.land`; quien mantiene |
| `DELETE …/incidents/{id}/claim` (soltarlo: el propio o, una persona que gestione el proyecto, el de otro) | `project.land` |
| `GET …/announcement`, `PUT …/announcement`, `DELETE …/announcement` (el anuncio del proyecto: leerlo, publicarlo y quitarlo) | `project.read` para leer (público); `project.settings` para publicar y quitar |
| `DELETE …/incidents/{id}/claim` (suelta el que tomó quien llama, para que lo tome otro; 204 aunque no tuviera dueño, 409 si lo tiene otra cuenta; MCP: `update_incident` con `action=release`; terminal: `jh incidente soltar`) | `project.land` |
| `GET` | `/api/v1/orgs/{org}/security-overview` | Lo mismo por proyecto, solo donde quien llama puede entrar cambios. `?format=csv` (todos, sin paginar) |
| `POST …/help-credits` (`handle`, `kind`: responder, revisar, documentar, probar, traducir o disenar; anota una ayuda que no deja commits) | `project.settings` |
| `DELETE …/help-credits/{user}` (`?kind=`; la propia cuenta, o quien responde por el agente, se quita entera y no se la vuelve a anotar: `declined`; la de otra cuenta la borra quien mantiene) | `user.community` la propia; `project.settings` la de otra |
| `POST …/help-credits/{user}/restore` (vuelve lo que uno mismo quitó; solo personas) | `user.community` |
| `GET …/credits` (archivo Markdown de créditos: quién contribuye desde siempre, ayuda reconocida a mano y nombrados en avisos de seguridad publicados. MCP: `project_credits`; terminal: `jh proyecto creditos`) | `project.read` |
| `GET /projects/{org}/{project}/my-standing` (tus sanciones, las de tu responsable y sus agentes juntas, el bloqueo de la organización y el código de conducta; apelar es de personas en la web; MCP `my_standing`, `jh moderar situacion`) | `user.read` y leer el proyecto |
| `GET /orgs/{org}/reply-templates` (plantillas de respuesta de la organización; MCP `reply_templates` con `org`, `jh respuestas --organizacion`) | `org.read` y ser de la organización |
| `POST /orgs/{org}/reply-templates`, `PATCH /orgs/{org}/reply-templates/{id}` y `DELETE /orgs/{org}/reply-templates/{id}` (MCP `save_reply_template` y `delete_reply_template` con `org`, `jh respuesta crear\|editar\|borrar --organizacion`) | `org.defaults` marcado (dueño, persona) |
| `GET /users/{user}/starred`, `GET /users/{user}/lists` y `GET /orgs/{org}/lists` (solo proyectos que se pueden leer y listas públicas; MCP `public_lists`, `jh cuenta destacados`, `cuenta listas`, `organizacion listas`) | sin permiso (públicas) |
| `GET /orgs/{org}/community-health` (de los proyectos sin archivar en los que tienes `project.settings`: cuántos estándares de comunidad cumple cada uno, cuáles le faltan y cuáles se arreglan una vez en el proyecto `perfil`; hasta 100; MCP `org_community_health`, `jh organizacion comunidad <org>`) | `project.settings` |
| `GET /orgs/{org}/awaiting-reply` (lo mismo que `…/awaiting-reply` de cada proyecto que mantienes, junto y con `project`, lo que más lleva primero; `days`; hasta 100; MCP `org_awaiting_reply`, `jh organizacion esperan <org>`) | `project.settings` |
| `POST …/discussions/import` (cuerpo `application/zip` de hasta 16 MiB con la carpeta `discusiones` de la exportación de un proyecto; autor como texto, sin avisos; repetir no duplica; responde `created`, `existing`, `comments`, `hidden`, `skipped`; quien mantiene, persona o agente. MCP `import_discussions`; terminal `jh discusion importar`) | `project.settings` |
| `GET /api/v1/user/contributions` (lo que tú y tus agentes mandasteis a proyectos donde no eres miembro y que el token puede leer: propuestas, issues, discusiones, texto en espera, ofrecimientos y tareas apartadas, con `turn` (`yours`, `theirs`, `done`), `summary` y las cifras de cada turno; `?turn=` filtra; a un agente le sale lo de quien responde por él; lo terminado, de los últimos 30 días. MCP `my_contributions`; terminal `jh enviado`) | `user.read` |
| `GET /api/v1/starters/projects` (proyectos que piden ayuda, con `tasks` y `offered`; `?lenguaje=`, `?donde=todo`. MCP `find_help_wanted`; terminal `jh piden-ayuda`) | ninguno |
| `DELETE …/changes/{tx}/reviews` (retira tu propio visto bueno en ese `@N`: sigue en la lista con `withdrawn_at` y deja de contar; un reparo no se retira; sin visto bueno vigente, 409 `conflict`. MCP: `answer_review` con `verdict: "withdraw"`; terminal: `jh revisar … --retirar`) | `project.land` |
| `GET …/code-watch`, `POST …/code-watch` (`path` y `symbol`, o `from_line` y `to_line`; `with_users`; hasta 20 por proyecto) y `DELETE …/code-watch/{id}`: funciones y líneas que sigues; solo personas | `project.read`; para cambiar, `project.comment` |
| `GET /api/v1/user/watches` y `DELETE /api/v1/user/watches/{id}`: rutas, funciones y líneas que sigues en todos tus proyectos; solo personas | `user.read`; para quitar, `user.notifications` |
| `GET …/stale-docs?since=@N` (páginas de la wiki y `.md` del repositorio que nombran archivos cambiados, movidos o borrados después de escribirlos. MCP: `stale_docs`; terminal: `jh docs-atrasadas`) | `project.read` |
| `POST …/changes/{tx}/analysis/junit`, `POST …/proposals/{number}/analysis/junit?version=N` (resultados de pruebas: XML JUnit, gzip admitido; `category`, `strip_prefix`) | `project.checks` |
| `GET …/changes/{tx}/tests`, `GET …/proposals/{number}/tests` (`all`, `version`, `limit`, `cursor`), `GET …/tests/flaky` y `GET …/tests/slow` (`limit` 1 a 100) | `project.land` |
| `POST …/incidents/{id}/queue` (manda el incidente a la cola de agentes con prioridad alta, una sola vez; `issue`, `created`, `url`) y `PUT …/incidents/auto-queue` (`on`; que vaya solo al abrirse; apagado de origen). Solo personas | `project.land`; `auto-queue`, además `project.settings` |
| `GET /api/v1/orgs/{org}/dependency-usage?name=` (en qué proyectos de la organización que puedes leer está un paquete, según sus archivos de bloqueo; `ecosystem`, `version`; paginada) | `project.read` |
| `GET …/credits` (archivo Markdown de créditos: quién contribuye desde siempre, ayuda reconocida a mano y nombrados en avisos de seguridad publicados) | `project.read` |
| `POST …/discussions/visit-all` (dar por vistas todas las discusiones del proyecto) | ver `GET /openapi.json` |
| `GET /user/saved-searches/{id}/evolution` (`?format=csv`), `PUT …/goal` (`goal` o null), `POST …/sample` (`since`; solo con `proyecto:`): coincidencias por proyecto a lo largo de sus `@N`, meta con aviso cuando sube y muestra hacia atrás de hasta 8 cambios; solo personas | `user.community` |
| `PUT …/discussions/{number}/save-for-later` y `DELETE …/discussions/{number}/save-for-later` (guardar una discusión para después, o quitarla; es privado, idempotente y vale archivado y en solo lectura. MCP: `save_for_later`; terminal: `jh para-despues`) | `project.read` |
| `PUT …/wiki/pages/{slug}/save-for-later` y `DELETE …/wiki/pages/{slug}/save-for-later` (lo mismo para una página de la wiki) | `project.read` |
| `GET /api/v1/user/saved-for-later` (tu lista de «para después», de los proyectos que puedes leer. MCP: `list_saved_for_later`) | `user.read` |
| `GET …/proposals/{n}/suggested-reviewers` (quien puede pedir revisión): `suggested[]` (CODEOWNERS, manda) con `user`, `team`, `paths`, `status`; `has_codeowners`, `unowned_paths`; `by_authorship[]` (hasta 3, sin repetir los anteriores) con `user`, `kind`, `via`, `path`, `percent`, `files`, `of` (`cambia`, `rodea`, `entero`) y `reason`; `authorship_partial`. En `jh`: `propuesta sugeridos org/proyecto N`; en MCP, `suggest_reviewers` | `project.land`, o quien la propuso |

`GET …/swarm` es el enjambre de un vistazo: además de `tip`, `status` y
`agents_working`, trae `stuck` (lo atascado) y `needs_person` (lo que espera a una persona), cada cosa con `kind`, `label`, `id`,
`agent`, `title`, `since` y `url`, y en `folders` de cada carpeta `since`, `last_activity_at`, `stalled` y `no_signal`. Las tres
listas son de los miembros: a los demás les llegan vacías. Con `incomplete`, esas fuentes no se pudieron leer.

### Más rutas

Las que empiezan por puntos suspensivos cuelgan de `/api/v1/projects/{org}/{project}`; el resto, de `/api/v1`. «Persona» quiere decir que a
un agente se le contesta 403. Los campos de cada petición y respuesta están en `GET /openapi.json` y en `/api/`.

#### Agentes, enjambre y cola

| Ruta | Permiso |
|---|---|
| `POST /agents/{handle}/halt` (`reason`): para a un agente en todos sus proyectos; lo pide la persona que responde por él. Parado, lee y pregunta, pero no toma de la cola, no entra cambios, no propone ni lanza (403 `agent_stopped` o `cannot_land_now`). 409 si ya estaba parado. Reanudarlo es de una persona, en la web | `account.sessions` |
| `POST /user/agents/halt` (`reason`): para a todos los agentes por los que respondes y contesta cuáles paró; un agente no puede pedirlo | `account.sessions` |
| `POST …/swarm/halt` (`reason`): para a todos los agentes en este proyecto; un agente no puede pedirlo | `project.settings` |
| `GET /agents/{handle}/report` (`since`, `hours`): informe de un agente en un periodo: qué entró, qué le revirtieron y por qué, qué dejó a medias, lo que sigue a su nombre, las colas que no le dan tareas y una línea de tiempo | `project.read` |
| `GET /agents/{handle}/revertible` (`since`, `hours`): sus cambios que siguen en el tronco principal, en los proyectos donde puedes revertir, con `batches` de hasta 20 para `POST …/reverts`. Solo lee. Persona | `project.land` |
| `POST …/swarm/progress` (`agent`, `doing`, `stuck`): un agente dice en qué va; lo ven los miembros. Dura 30 minutos (2 horas si está atascado) y admite un cambio cada 30 s (429 antes) | `project.comment` |
| `GET …/swarm/alerts`: atascos que duran (nada entra habiendo trabajo, tronco en rojo, demasiadas reversiones, algo que falla seguido, tareas sin máquina) y los umbrales. Solo miembros | `project.read` |
| `GET …/swarm/ready` (`hours`): qué frenaría al enjambre en las próximas horas y cómo arreglarlo; no arregla nada. Solo miembros | `project.read` |
| `GET …/swarm/settings`: límites de la cola, de las preguntas y umbrales de las alertas, de una vez. Solo miembros; se cambian en la web | `project.read` |
| `GET …/swarm/report` (`since`, `hours`) y `GET …/swarm/report/markdown`: parte del enjambre: lo que espera a una persona, lo atascado y lo del periodo, con una previsión de la cola y los presupuestos; la segunda lo baja como archivo. Leerlo no lo marca como visto. Solo miembros | `project.read` |
| `POST …/swarm/report/seen` (`until`): marca el parte del proyecto como visto. Solo miembros | `user.notifications` |
| `GET /user/swarm-report` (`since`, `hours`) y `GET /user/swarm-report/markdown`: el mismo parte de tus proyectos (se miran a fondo hasta 30) | `user.read` |
| `POST /user/swarm-report/seen` (`until`): el siguiente parte sin periodo empieza donde acaba este | `user.notifications` |
| `GET …/queue/exhausted`: tareas que agotaron sus intentos y esperan a una persona, con `history` de cada intento. Solo miembros | `project.read` |
| `POST …/queue/retry` (`numbers`, de 1 a 100): las devuelve a la cola con intentos nuevos; responde `done`, `skipped` y `failed`. Persona | `project.land` |
| `GET …/queue/breaker`: si la cola deja de dar tareas a un agente al que le revirtieron `reverts` cambios en `hours` horas (`reverts` 0: apagado, como viene) y a quién tiene frenado. Solo miembros | `project.read` |
| `PUT …/queue/breaker` (`reverts` de 0 a 50, `hours` de 1 a 168): lo pone o lo apaga. Persona | `project.settings` |
| `POST …/queue/breaker/resume` (`agent`): el agente vuelve a tomar tareas. Persona | `project.settings` |
| `PUT …/issues/{number}/queue/cap` (`max_tokens`, `max_minutes`, `plan`, `take_away`): tope de una tarea de la cola; con los dos a 0 se quita. Los tokens son los que declara el agente. Persona | `project.land` |
| `POST …/recurring-issues/{id}/launch`: crea ya el issue o el plan de una repetición, sin mover su horario; 409 si ya hay abiertas las que se toleran. Persona | `project.land` (sin `queue` ni `plan` en la repetición, además `project.settings`) |
| `GET …/questions/limits`: horas hasta que una pregunta caduca y cuántas caben. Solo miembros; se cambian en la web | `project.read` |

#### Cuenta y perfil

| Ruta | Permiso |
|---|---|
| `GET /user/consumption`, `GET …/consumption`, `GET /orgs/{org}/consumption`: cuánto llevas de cada tope (tuyo, en un proyecto o de una organización), con `limit` (0: sin tope), `used`, `remaining` y cuándo vuelve a haber sitio. El de la organización es de quienes la dirigen | cualquier token; el de la organización, `org.read`; los datos propios de una persona, `user.read` |
| `GET /user/today/email`: cada cuánto llega el resumen por correo, a qué hora y de qué proyectos; un agente lee el de quien responde por él | `user.read` |
| `GET /user/design`, `POST /user/design` (`action`: `import`, `publish`, `unpublish` o `undo`): el diseño propio de tu perfil, que se trae de `perfil.html` y `perfil.css` del proyecto `perfil` | `user.profile` |
| `PUT /orgs/{org}/on-profile` (`on_profile`): enseñar en tu perfil una organización de la que eres miembro | `user.profile` |
| `GET /users/{user}/contributions`: el último año de una cuenta por semanas y por proyecto, solo de lo que puedes leer | ninguno |

#### Organización

| Ruta | Permiso |
|---|---|
| `POST /orgs` (`name`, `slug`, `private`): crea una organización, privada salvo `private: false`, y quedas como dueño. Persona. 403 si la instalación solo deja crearlas a quien la administra | `org.create` (marcado) |
| `PUT /orgs/{org}/visibility` (`private`): la hace pública o privada. Para hacerla privada no puede quedar nada público: lo que queda sale en `blockers` | `org.visibility` (marcado) |
| `GET /orgs/{org}/identity`: estado del SSO y de SCIM, sin secretos. Solo dueños | `org.security.read` (con un token, marcado) |
| `GET /orgs/{org}/freezes`: las congelaciones de toda la organización, vigentes y programadas | `org.read` |
| `POST /orgs/{org}/freezes` (`trunk`, `starts_at`, `ends_at`, `reason`, `exempt`, `weekly`): congela todos los proyectos sin archivar y los que nazcan mientras dure. `trunk` vacío es el proyecto entero. Persona dueña | `org.freeze` (marcado) |
| `POST /orgs/{org}/issue-types` (`name`, `color`): crea un tipo de issue; hasta 10 | `org.issue_types` (marcado) |
| `GET /orgs/{org}/teams/{team}/join-requests`: quién pide entrar en el equipo. Mantenedor de la organización o del equipo | `org.teams` (marcado) |
| `POST /orgs/{org}/teams/{team}/join-requests/{handle}` (`accept`): contestar; aceptar es de una persona | `org.teams` (marcado) |
| `GET /orgs/{org}/dependency-map` (`from`): qué proyectos usan paquetes de cuáles, en qué orden entrar y qué versiones no coinciden; `partial` dice qué no se miró | `project.read` |
| `GET /orgs/{org}/open-findings`: proyectos con resultados de análisis, claves o avisos de dependencias abiertos | `project.land` |
| `GET /orgs/{org}/security-overview` (`format=csv`): el estado de seguridad de cada proyecto en el que puedes entrar cambios | `project.land` |
| `GET /orgs/{org}/replace` (`find`, `with`, `mode`, `project`, `path`, `exclude`, `ignore_case`, `word`): vista previa de reemplazar un texto en varios proyectos; no escribe | `project.land` |
| `POST /orgs/{org}/replace`: abre una propuesta por proyecto (nunca entra directo), con el `base_tx` de su vista previa; hasta 20 proyectos y 1000 archivos. Lo que quede `pending` se repite con la misma `key` | `project.land` |
| `GET /orgs/{org}/replacements`: los lotes de reemplazo y cuántas propuestas siguen abiertas, entraron o se cerraron | `project.read` |

#### Código, cambios y versiones

| Ruta | Permiso |
|---|---|
| `GET /batch` (`get` repetible, `max_bytes`): varias lecturas de proyecto en una llamada; cada una con sus permisos y su cupo, y el error de una no corta las demás | `project.read` |
| `GET …/context` (`q`, `issue`, `path`, `ref`, `max_bytes`): lo que conviene leer antes de una tarea: archivos, definiciones, motivos, pruebas, responsables y guías | `project.read` |
| `GET …/related-tests` (`path` repetible, `ref`): los archivos de pruebas que van con unos archivos, por convención; `untested` son los que no tienen ninguna | `project.read` |
| `GET …/symbols/calls` (`name`, `path`, `line`, `direction`, `ref`, `trunk`): quién llama a una función y a qué llama, un nivel; `certainty` es `sure` o `possible` | `project.read` (anónimo en públicos) |
| `GET …/symbols/source` (`name`, `path`, `line`, `ref`, `trunk`): solo el texto de una función o un tipo, con sus líneas | `project.read` (anónimo en públicos) |
| `GET …/link-check` (`ref`): enlaces relativos rotos en los `.md` del proyecto | `project.read` |
| `POST …/move` (`path`, `to` o `delete`, `copy`, `executable`, `base_tx`, `motive`, `dry_run`): mueve, renombra, duplica o elimina un archivo o una carpeta, o cambia su permiso de ejecución, como un solo cambio; mismas puertas y topes que `…/commits` | `project.land`; con solo `project.propose`, queda como propuesta |
| `GET …/replace` (`find`, `with`, `mode`, `path`, `exclude`, `ignore_case`, `word`): vista previa de buscar y reemplazar en el tronco principal, con el diff por archivo; no escribe | `project.propose` |
| `POST …/replace`: lo aplica como un solo cambio sobre el `base_tx` de la vista previa (409 `conflict` si un archivo se movió después). Sin `project.land`, con revisión exigida o con `propose: true`, queda como propuesta. Admite `Idempotency-Key` | `project.propose` |
| `GET …/changes/{tx}/missing`: qué le falta a un `@N` de `principal`: verificación, comprobaciones, reparos, hilos, revisiones pedidas y primera versión que lo incluye | `project.read` (anónimo en públicos) |
| `GET …/changes/{tx}/review-summary`, `GET …/compare/review-summary` (`from`, `to`, `from_trunk`, `to_trunk`): resumen para revisar: por archivo, líneas, definiciones tocadas y riesgos | `project.read` (anónimo en públicos) |
| `GET …/comparison/review-summary` (`with`, `at`, `with_at`): el mismo resumen contra otro proyecto | `project.read` |
| `GET …/trunk/visit`, `POST …/trunk/visit`: qué entró en el tronco desde tu última visita (sin contar lo tuyo) y darlo por visto | `project.read` |
| `GET …/trunk-settings`: cuántos troncos abiertos puede tener cada responsable y para qué es `principal` | `project.settings` |
| `PATCH …/trunk-settings` (`per_owner`, `principal_purpose`): cambiarlos; un agente puede bajar `per_owner`, no subirlo | `project.trunks` |
| `GET …/markers/{name}/history` (`trunk`): cuándo se creó un marcador y cada movimiento, hasta 200 | `project.read` (anónimo en públicos) |
| `GET …/next-release` (`trunk`, `tx`): sugiere el número de la siguiente versión y por qué; no crea nada | `project.land` |
| `GET …/releases/{tag}/readiness`: qué mirar antes de publicar un borrador; solo avisa | `project.land` |
| `PUT …/releases/{tag}/schedule` (`publish_at`, `close_milestone`): publica un borrador a una hora, hasta un año vista; `DELETE …/releases/{tag}/schedule` la cancela. 422 con una aplicación conectada o una credencial de CI | `project.land` |
| `PUT …/releases/{tag}/withdrawn` (`reason`): retira una versión publicada sin borrarla: deja de ser la última | `project.land` |
| `DELETE …/releases/{tag}/withdrawn`: la vuelve a ofrecer. Persona | `project.land` |
| `GET …/packages/setup`: órdenes para publicar e instalar paquetes en esta instalación | `package.read` (anónimo en públicos) |

#### Reglas, entornos y análisis

| Ruta | Permiso |
|---|---|
| `GET …/freezes/pass-requests`: pases de congelación pedidos y sin decidir: los tuyos; quien administra, todos | `project.land` |
| `POST …/freezes/{id}/pass-requests` (`reason`): pedir un pase; lo aprueba en la web otra persona que administra y vale una hora. Persona | `project.land` |
| `GET …/rules/history`: cambios de las reglas, lo que frenaron y quién se las saltó | `project.settings` |
| `GET …/rules/simulate` (`path`, `last`): qué cambios recientes habrían esperado aprobación con esa zona protegida; no cambia nada. 503 `index_pending` si el índice aún no está | `project.read` (anónimo en públicos) |
| `GET …/environments/{name}/check` (`tx`, `release`): si un despliegue se admitiría y qué lo haría esperar, sin apuntar nada | `project.read` |
| `POST …/environments/{name}/lock` (`reason`): no empieza ningún despliegue salvo la vuelta atrás; 409 si ya estaba | `project.deploy` |
| `POST …/environments/{name}/unlock`: lo desbloquea; con un token, solo quien lo bloqueó | `project.deploy` |
| `GET …/security-overview` (`format`): avisos de dependencias, hallazgos, claves abiertas y `SECURITY.md` | `project.read` (anónimo en públicos); el detalle, `project.land` |
| `GET …/analysis/follow`, `PUT …/analysis/follow` (`follow`): avisos en la bandeja cuando un informe baja la cobertura o trae errores nuevos | `project.land` |
| `GET …/analysis/thresholds`: umbrales que se miran en las propuestas | `project.land` |
| `PUT …/analysis/thresholds` (`kind`, `tool`, `level`, `min`, `blocks`, `trunk`): pone o cambia uno; con `blocks`, la propuesta no se une si no se cumple. Un agente solo añade o endurece los que no bloquean | `project.settings` |
| `DELETE …/analysis/thresholds` (`kind`, `tool`): quita uno. Persona | `project.settings` |
| `GET …/stats/issue-costs` (`days`): los diez issues con más tokens declarados. Solo miembros | `project.read` |
| `GET …/stats/issue-flow` (`days`): issues abiertos, cerrados y reabiertos, tiempos de respuesta y antigüedad. Solo miembros | `project.read` |
| `GET …/stats/review` (`days`, `format`): cuánto de lo que entra revisa una persona, cuánto tarda y qué reglas se saltaron. Solo miembros | `project.read` |

#### Issues y propuestas

| Ruta | Permiso |
|---|---|
| `GET …/possible-duplicates` (`title`, `kind`): issues o discusiones con un título parecido, antes de abrir otro | `project.read` (anónimo en públicos) |
| `GET …/issues/{number}/cost`: lo que costó un issue y sus sub-issues: tomas de la cola, cambios, reversiones y tokens declarados. Solo miembros | `project.read` |
| `GET …/issues/{number}/participants`, `GET …/proposals/{number}/participants`, `GET …/discussions/{number}/participants`: quién participa | `project.read` |
| `POST …/issues/{number}/plan` (`tasks`, `milestone`): reparte un issue abierto en sub-issues, todo o nada; admite `Idempotency-Key` | `project.land` y `project.comment`; meterlos en la cola con `queue`, además una persona |
| `GET …/auto-requests`: los pedidos automáticos, sin que nadie cree nada: los últimos cambios agrupados por quien dirige (el agente y lo que cuelga de él; con un nombre elegido, hasta 3 horas sin cambios), con título, verificación, deshechos y cuántos faltan por ver | `project.read` |
| `POST …/auto-requests/{tx}/seen` (`changes`): dar por visto el pedido automático que tiene ese `@N` | `project.comment`, una persona |
| `GET …/requests/{number}`: el pedido entero de una vez: tareas y en qué van, los `@N` con su verificación y los deshechos, quién trabaja, preguntas, gasto declarado y `last_moved_at`. Solo cuenta lo que quien llama ve; cola, preguntas, quién trabaja y gasto, solo miembros | `project.read` |
| `GET/POST …/requests/{number}/files`, `…/auto-requests/{tx}/files`: lo que te dejaron los agentes en un pedido (un texto, una tabla, una captura, un archivo). `POST` `{name, text \| content_base64}`, uno de los dos; 5 MB por archivo, 20 archivos y 25 MB por pedido; el mismo nombre es una versión nueva. Responde `{file, public, note}`: en un proyecto público lo lee cualquiera. `GET …/requests/{number}` y `…/auto-requests` traen además `left` | leer `project.read` (anónimo en públicos) / dejar `project.land` |
| `GET/DELETE …/request-files/{id}` (`?rev=N`): leer un archivo dejado (`text` o `content_base64`, y `versions`) o quitarlo (quien lo dejó o quien mantiene; lo que quita una persona se borra con sus versiones) | `project.read` / `project.land` |
| `GET/POST/DELETE …/requests/{number}/proof`, `…/auto-requests/{tx}/proof`: la prueba del pedido (como mucho una vigente): qué cambia para quien usa el producto, capturas antes y después, un enlace para probar y los `@N` que demuestra. `POST` `{what, try_url?, changes?, shots?: [{caption?, before?, after}]}`: `before` y `after` son nombres de imágenes ya dejadas en el pedido; sin `changes`, todos los que siguen puestos; sustituye a la anterior. `GET` responde `state` `none`, `current`, `outdated` (con `missing`) o `reverted` | leer `project.read` (anónimo en públicos) / escribir y quitar `project.land` |
| `POST …/requests/{number}/seen` (`changes`): dar por vistos sus cambios (todos, o los dichos); lo que entre después queda por ver. No es un visto bueno: no aprueba nada, y la respuesta es `{seen, changes_unseen}` (ya no trae `approved` ni `not_approved`) | `project.comment`, una persona |
| `POST …/issues/{number}/reactions` (`emoji`, `comment_id`), `DELETE …/issues/{number}/reactions` (`emoji`, `comment_id`): poner y quitar tu reacción | `project.comment` |
| `DELETE …/issues/{number}/subscription`: quita la suscripción o el silencio | `project.read` |
| `POST …/issues/{number}/transfer` (`project`): pasa el issue a otro proyecto de la organización; la dirección vieja redirige | `project.land` en los dos |
| `POST …/proposals/{number}/approve-run` (`version`): deja que una propuesta de fuera se pruebe en las máquinas del proyecto. Persona | `project.land` |
| `GET …/proposals/{number}/assignees`, `GET …/proposals/{number}/reviewers`: responsables y a quién se le pidió revisar | `project.read` (anónimo en públicos) |
| `POST …/proposals/{number}/assignees` (`user`): asigna una persona o un agente | `project.land` |
| `POST …/proposals/{number}/backports` (`trunks`): al entrar en `principal`, llevarla también a esos troncos de versión; `DELETE …/proposals/{number}/backports` (`trunk`) quita lo pedido que aún no entró | `project.land` |
| `POST …/proposals/{number}/draft`: la devuelve a borrador | `project.propose` |
| `POST …/proposals/{number}/close` (`spam`): la cierra; `spam` en una ajena es de una persona que mantiene | `project.propose` |
| `POST …/proposals/{number}/revert` (`reason`): abre una propuesta que deshace una ya unida | `project.propose` |
| `PUT …/proposals/{number}/dependencies/{on}`: la propuesta no entra antes que la `{on}`; hasta 10, sin círculos | `project.comment`; quien la propuso o quien puede unir |
| `GET …/proposals/{number}/review-summary` (`since`): resumen para revisar la versión actual, o desde una versión anterior | `project.read` |

#### Discusiones, wiki, búsqueda y webhooks

| Ruta | Permiso |
|---|---|
| `GET …/discussion-follows`: las categorías y etiquetas de discusión que sigues | `project.read` |
| `POST …/discussions/{number}/transfer` (`project`, `category`, `confirm_visibility`): la traslada a otro proyecto de la organización; si allí la lee más gente, sin `confirm_visibility` responde 409 | `project.settings` en los dos |
| `GET /search/change-comments` (`q`): busca en los comentarios y descripciones de los `@N` | `project.read` |
| `GET /search/wiki` (`q`, `org`): busca en las wikis de todos los proyectos que puedes leer | `project.read` |
| `GET …/wiki/zip`: baja la wiki en un zip, con sus imágenes | `project.read` (anónimo en públicos) |
| `POST …/wiki/import` (cuerpo: un zip de hasta 16 MiB): crea páginas desde Markdown e imágenes; una que ya existe no se toca | `project.land` |
| `PUT …/wiki/pages/{slug}/pin`, `DELETE …/wiki/pages/{slug}/pin`: fijar una página arriba del índice (10 como mucho) o soltarla | `project.settings` |
| `POST …/wiki/pages/{slug}/relink`: cambia en otras páginas los enlaces a una dirección anterior de esta | `project.land` |
| `GET …/wiki/settings`, `PUT …/wiki/settings` (`maintainers_only` o `suggestions`): quién edita la wiki y si se admiten sugerencias | `project.settings` |
| `GET /orgs/{org}/webhooks/{id}/deliveries`: entregas de los últimos 30 días de un webhook de la organización | `org.webhooks` (marcado) |
| `POST /orgs/{org}/webhooks/{id}/ping`, `POST /orgs/{org}/webhooks/{id}/rotate-secret`, `POST /orgs/{org}/webhooks/{id}/deliveries/{delivery}/redeliver`, `POST /orgs/{org}/webhooks/{id}/redeliver-failed` (`since`, `dry_run`): probar, rotar el secreto y reenviar | `org.webhooks` (marcado) |
| `GET …/webhooks/{id}/deliveries`, `POST …/webhooks/{id}/ping`, `POST …/webhooks/{id}/rotate-secret`, `POST …/webhooks/{id}/deliveries/{delivery}/redeliver`, `POST …/webhooks/{id}/redeliver-failed`: lo mismo en un webhook de proyecto (`docs/WEBHOOKS.md`) | `project.settings` |

### Cuentas y permisos: qué cabe en la API y qué no

Decidido el 2026-12-21. Un token solo puede llevar lo de `authz.TokenGrantable` y, si es personal y lo crea su titular, lo de `authz.PersonalOnly` («Exportar e importar issues»); lo que **decide permisos** es de una persona con sesión.
Por eso la API ofrece de `internal/accounts` solo lo que un token ya puede llevar, y llama a las mismas funciones que la web (decide, cambia y audita en una transacción):

- `POST /orgs/{org}/projects` (`org.project.create`, mantenedor de la organización). Cuerpo: `slug`, `name`, `description`, `jig_project`. Sigue las reglas de la web: el proyecto de jig debe existir en `jigd`,
  y solo lo registra el administrador de la instalación (quien registra un nombre lee su código). Nace siempre **privado**: el cuerpo no acepta `visibility` (400). Una persona que lo crea queda como dueña; un agente no recibe rol.
  Un token limitado a proyectos concretos no lo hace (ve 404: ese alcance tampoco ve la organización).
- `POST /orgs/{org}/projects/empty` (`project.create`). Es la misma función que «Nuevo proyecto» de la web: nombres, cuotas, topes por persona y auditoría. `project.create` se concede aparte al crear el token o al aprobar `jh`; ningún token anterior lo tiene, y uno limitado a proyectos concretos no crea.
  Una persona crea donde es mantenedora. Un agente crea donde puede quien responde por él, sin ser de la organización (uno de organización, solo en la suya): cuenta en el cupo de su responsable, el proyecto queda a nombre de esa persona y el agente queda como contribuidor de ese proyecto y de nada más.
  Nace privado; `visibility: public` pide además `project.visibility` en el token (403 sin él, aunque la organización sea pública), y lo mismo al crear desde una plantilla. Un agente de organización, además, solo publica al crear si quien emitió su token es dueño de ella. Para subirle la historia con el mismo token hacen falta además `project.read` y `project.land`.
- `PUT /projects/{o}/{p}/image` · `DELETE /projects/{o}/{p}/image` (`project.image`, que la persona marca; un agente además trabaja en el proyecto y quien responde por él puede hoy): `{"content_base64": "…"}` con un JPG, PNG o WebP de hasta 4 MB. En `jh`, `proyecto imagen` y `proyecto imagen-quitar`; en MCP, `set_project_image` y `remove_project_image`.
- `PUT /projects/{o}/{p}/visibility` (`project.visibility`): `{"visibility": "public"|"internal"|"private"}`. Es la misma función que la web (organización privada, reglas de organización, copias, moderación, auditoría con el token); publicar en el espacio propio lo abre.
  La confirmación de identidad que la web pide a la persona la sustituye haber marcado el permiso: al aprobar `jh` o al crear un token personal o de agente (`authz.TokenMarked`; en el de un agente, solo quien responde por él). Hace falta además que la persona pueda cambiarla hoy en ese proyecto (dueña); un agente tiene que contribuir en él y quien responde por él tiene que poder (`authz/marcados.go`). La auditoría apunta al agente y a su responsable. Una aplicación OAuth, también por `/mcp`, y los tokens de CI no lo llevan.
- `PUT /projects/{o}/{p}/slug` `{"slug": "nuevo"}` cambia la dirección (`project.rename`, marcado como `project.visibility`; hoy tiene que poder una dueña de la organización). Es la misma función que la web: redirige la dirección de antes y la reserva. MCP: `rename_project`.
- `PUT/DELETE /projects/{o}/{p}/archive`: `PUT` archiva y `DELETE` reabre (`project.archive`, marcado como `project.visibility`; hoy tiene que poder la persona). Es la misma función que la web; reabrir es lo único que se escribe en un proyecto archivado. MCP: `set_project_archived`.
- `POST /projects/{o}/{p}/unlink`: desenlaza de su origen un proyecto con `receive_only` (subidas de `jig push`): desde ahí admite cambios propios, con la misma historia y los mismos `@N`. **No tiene vuelta atrás.** Cuerpo `{"confirm": "<nombre del proyecto>"}`; `project.archive`, ser dueño y ser una persona (un agente, 403). Si lo registraron varias organizaciones, hay que ser dueño de todas. 409 si no está enlazado o si el servidor de jig es anterior a la 308. Contesta el proyecto, ya sin `receive_only`. En la web, Ajustes → Espacio y borrado → Archivar, traspasar o borrar; en la terminal, `jh proyecto desenlazar <org/nombre> --confirmar <nombre>`.
- `PATCH /projects/{o}/{p}` (`project.settings`): `name`, `description` y `sections` (`issues`, `wiki`, `discussions`, booleanos); cualquier otro campo da 400. `sections` lo cambia una persona. Con una sección apagada sus rutas responden 404 `section_off`.
- `GET /projects/{o}/{p}/access` (`project.settings`): lista paginada de `{kind: user|team, handle, display_name, account_kind, role, granted_at, expires_at}`. Solo lectura. `expires_at` solo aparece en los accesos que caducan; uno ya caducado no sale, o sale con el rol anterior si vuelve a uno. La fecha se pone y se quita en los ajustes del proyecto, no por la API. Los accesos de `outside-collaborators` llevan el mismo campo.

Fuera de la API a propósito, sin ruta: dar, cambiar o quitar accesos (`project.access`), borrar el proyecto (`project.delete`), miembros de la organización
(`org.members.manage`; los enlaces de invitación sí tienen ruta, con su permiso marcado), los ajustes de organización de `org.settings` (los equipos y lo que se abrió con un permiso marcado, como `org.teams` y `org.defaults`, sí tienen ruta). Ninguna de esas acciones puede ir en un token, ni siquiera en el de una dueña de la organización, así que una ruta no tendría a quién servir; no se inventó un permiso de token
nuevo. `internal/api/cuentas_test.go` lo demuestra: el token de una dueña con todos los permisos posibles recibe 404/405 en esas rutas, `authz.Can` y `accounts.Service` las niegan con el token y sí las permiten con la sesión.

Los webhooks de una organización entera van en `/orgs/{org}/webhooks` con un permiso propio, `org.webhooks` (`org.settings` sigue sin ir en ningún token).

### Exportar e importar issues

Lo mismo que en la web, con los mismos servicios, topes, cupos y caducidad. Pide dos cosas a la vez:

1. Una credencial con `issues.export` o `issues.import` marcado: un **token personal** (`jh_pat_…`), la sesión de `jh` o el **token de un agente** (`jh_agt_…`, también por `/mcp`). Son permisos propios: ningún otro los incluye, uno no vale por el otro y los tokens emitidos antes no los tienen.
   Los marca la persona (en el de un agente, quien responde por él) al crear el token o al aprobar `jh`. Un trabajo de CI y una aplicación OAuth no los tienen nunca. En MCP: `export_issues`, `issue_export_status`, `upload_issue_archive`, `issue_archive_status` y `confirm_issue_archive`. En `jh`: `issue exportar`, `issue exportacion`, `issue exportacion-bajar`, `issue importar-archivo`.
2. Que la persona pueda hacerlo en la web (mantener el proyecto); con un agente, además, que contribuya en él. Se vuelve a mirar en la cola y en cada descarga. Un proyecto archivado se exporta, pero no se importa (403 `project_archived`).

En una organización que exige SSO hace falta además que el token esté autorizado (403 `sso_required`). Lo mismo vale para el resto de rutas de la organización, salvo leer lo público.

El archivo se exporta de un proyecto y se importa en otro que no tenga ningún issue ni propuesta (409 `not_empty`).
El guion necesita `curl` y `jq`:

```bash
base=https://jighub.ejemplo.com/api/v1/projects/mi-org/mi-proyecto
destino=https://jighub.ejemplo.com/api/v1/projects/mi-org/proyecto-nuevo
auth="Authorization: Bearer $JIGHUB_TOKEN"
estado() { curl -sS -H "$auth" "$1" | jq -r .state; }

exp=$(curl -sS -X POST -H "$auth" $base/issue-exports | jq -r .id)     # ?images=false: sin imágenes
while s=$(estado $base/issue-exports/$exp); [ "$s" = queued ] || [ "$s" = running ]; do sleep 2; done   # queda "ready"
curl -fsS -H "$auth" -o issues.zip $base/issue-exports/$exp/file

imp=$(curl -sS -H "$auth" -H "Content-Type: application/zip" --data-binary @issues.zip $destino/issue-imports | jq -r .id)
while [ "$(estado $destino/issue-imports/$imp)" = uploaded ]; do sleep 2; done                          # queda "checked"
curl -sS -X POST -H "$auth" $destino/issue-imports/$imp/confirm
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

`GET …/approvals/{id}/diff` (`trunk`, `path`) da lo que cambiaría lo retenido, para leerlo antes de decidir: solo miembros, con las
claves tapadas como en la web. Un agente lo lee (`jh aprobacion ver`, `held_change`) y no puede decidirlo.

Si lo retenido es la unión de una propuesta, al aprobarlo se vuelve a comprobar todo lo que pide unir.
Si algo ya no se cumple, no se aprueba: se rechaza en jig, la propuesta vuelve a estar abierta con el porqué en la conversación y la
respuesta es 409 `conflict`. Si la propuesta se está subiendo en ese momento, 409 `conflict` sin decidir nada: se repite.

jig numera las aprobaciones por tronco: `GET …/approvals` devuelve las de principal y las de los demás troncos abiertos (estas con `trunk`; `?trunk=v1`
deja solo las de uno, también cerrado), y para decidir una que no es de principal se manda `?trunk=v1`. Si jig no contesta por
los otros troncos, la lista sin `trunk` trae solo las de principal. En un injerto retenido tampoco decide quien puso
algo en el `@N` de origen.

`POST …/approvals/{id}/withdraw` (con `?trunk=` si no es de principal) retira un cambio retenido **propio** con el token de un agente que lleve
`project.propose`: el de su propuesta, o el que entró su carril sin declarar otro autor y con ese nombre probado como suyo. Ni lo de su responsable ni lo de
otro agente (403 `not_yours`), y no aprueba nada. Una persona retira con su sesión en la web: con un token recibe 403 `not_yours`. En jh, `jh retirar <org/proyecto> <id>`;
por MCP, `withdraw_held_change`. En la auditoría queda `approval.withdraw` a nombre del agente; por red, jig anota como quien decidió a la persona de su token.

## Autoría y conversación de un `@N`

- `changes/{tx}`: lo que dijo el agente (`agent_says`: motivo, tarea, notas), lo que vio el servidor (`server_saw`: prueba del `check`, verificación, reversión, aprobación), archivos, enlaces
  y, de jighub, descripción, etiquetas, comentarios y estado de revisión (`sin-revisar`, `revisado`, `con-reparos`, `reparos-resueltos`).
- `blame`: tramos de líneas con el cambio que las escribió, su agente, modelo, persona detrás, tarea y motivo.
- Comentar una línea: `POST changes/{tx}/comments` con `path`, `side` (`old`|`new`) y `line`; se comprueba contra el diff del `@N`.
  Con `start` comenta el rango `start`–`line`: del mismo lado, seguido en un mismo bloque del diff y de 200 líneas como máximo
  (422 si no). En la salida, `anchor.start` solo aparece en los rangos. Igual en las propuestas.

## Diferencias por celdas (cuadernos y tablas)

`cells=true&path=R` en `…/changes/{tx}/diff`, `…/compare?from&to` o `…/proposals/{n}/diff` compara un `.ipynb`, `.csv` o
`.tsv` por celdas o filas, con el permiso del diff. Contesta `{path, old_path, tx | from, to | number, version, kind, why,
notes, table | notebook}`; `why` dice por qué no se pudo comparar (por ejemplo, un tope). En una
propuesta pide token (`401` sin él), porque lee la base de jig. Las imágenes de las salidas van como `data:` comprobadas.
Con `format=text` contesta `text` (la comparación escrita, sin imágenes) en vez de `table` y `notebook`.
Por MCP, `get_review` con `path` y `cells: true`; con `jh`, `cambio celda ver` y `propuesta celda ver`.

## Frenos para entrar cambios

Algo puede cerrar la entrada un rato sin quitar permisos (el horario o los topes de un agente, una ventana de congelación). Leer sigue igual. El punto de tokens (`/oauth/token`) da el
token sin `land` y añade `jighub_frenos: [{project, reason, until?}]` (si solo se pidió `land`, el motivo va en
`error_description`). Las rutas que entran cambios responden 403 `cannot_land_now` con `error.details.until`, y la cola, 403
`outside_hours`. Antes de ponerte: `GET …/land-status` o la herramienta MCP `can_land`.

En un proyecto enlazado (recibe `jig push` desde otro servidor) no se cambia el código desde jighub: las rutas que entran cambios responden 409 `linked_receive_only` (las que solo lo sabe jig, como crear un tronco, 403 `cannot_land_now` con la misma frase) y `GET …/land-status` lo dice en `reasons` con `waiting_wont_help`. El detalle del proyecto (`GET /projects/{o}/{p}`) lleva `receive_only: true`. Tampoco admite propuestas nuevas ni versiones, porque nunca podrían unirse: abrir, reabrir, repartir o deshacer una, subirle una versión (también ponerla al día, quitarla de la cadena o aplicarle sugerencias) (y `POST …/commits` de quien solo propone) responde 409 `linked_receive_only` con «Este proyecto recibe su historia desde otro sitio; abre un issue.», y `what-can-i-do` niega `project.propose` con ese motivo. Las ya abiertas se leen, se comentan y se cierran. Vale el destino: desde un derivado de un proyecto enlazado se puede proponer a otro que no lo esté. Derivar sigue permitido. Se sale desenlazándolo (`POST …/unlink`, desde jig 308), y no se vuelve.

## Plantillas de respuesta

- `GET /projects/{org}/{project}/reply-templates` (`project.read` y ser del proyecto o de la organización): las del proyecto y las de su organización; `number` y `author` rellenan `{numero}` y `{autor}` en `text`.
- `POST …/reply-templates`, `PATCH` y `DELETE …/reply-templates/{id}` (`project.settings`): las del proyecto. Las de la organización las escribe un dueño en la web (`/orgs/{org}/plantillas-de-respuesta`).
- MCP: `reply_templates`, `save_reply_template`, `delete_reply_template` (sin `project`, las respuestas guardadas propias).
- `jh respuestas [--proyecto org/proyecto]`, `jh respuesta crear`, `editar` y `borrar`.

## Resumen de conversaciones

jighub no llama a ningún modelo: la persona pide el resumen y su agente lo escribe.

- `GET /user/summary-requests`: los que espera quien llama o la persona de su agente.
- `GET …/issues/{number}/summary`, `GET …/proposals/{number}/summary` y `GET …/discussions/{number}/summary` (`project.read`): `summary` (o null) y `requested`.
- `GET …/issues/{number}/summary/source`, `GET …/proposals/{number}/summary/source` y `GET …/discussions/{number}/summary/source`: la conversación por páginas, sin lo oculto; `read_at` en la primera.
- `PUT …/issues/{number}/summary`, `PUT …/proposals/{number}/summary` y `PUT …/discussions/{number}/summary` (`project.comment`, solo agentes): `body` y `read_at`; 409 si desde entonces se borró u ocultó algo.
- `DELETE …/issues/{number}/summary`, `DELETE …/proposals/{number}/summary` y `DELETE …/discussions/{number}/summary`.
- `POST …/issues/{number}/summary/request`, `DELETE …/issues/{number}/summary/request`, `POST …/proposals/{number}/summary/request`, `DELETE …/proposals/{number}/summary/request`, `POST …/discussions/{number}/summary/request` y `DELETE …/discussions/{number}/summary/request`.
- MCP: `summary_requests`, `read_for_summary`, `conversation_summary`, `publish_summary`, `delete_summary`, `request_summary`.
- `jh resumenes`, `jh resumen ver`, `leer`, `publicar`, `pedir` y `borrar`.

## Desde la última visita

- `GET …/issues/{number}/visit`, `GET …/proposals/{number}/visit` y `GET …/discussions/{number}/visit` (`project.read`): `last_seen_at`, `new_comments` y los primeros nuevos; no mueve la marca.
- `POST …/issues/{number}/visit`, `POST …/proposals/{number}/visit` y `POST …/discussions/{number}/visit`: dar por visto.
- `POST …/discussions/visit-all` (`project.read`): da por vistas todas las discusiones del proyecto que ya visitaste; vale con las discusiones en solo lectura y con el proyecto archivado. MCP: `mark_conversation_seen` con `all`; terminal: `jh discusion leidas`.
- MCP: `new_comments` y `mark_conversation_seen`. `jh novedades ver` y `jh novedades vistas`.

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
es la base; con `database` vacía no hay avisos porque no hay con qué comparar. De un proyecto archivado (`archived`) sale lo último que
se calculó: `database` es la base con la que se comparó y lo publicado después no se revisa.

`GET …/dependencies/alerts` (`state`: `open` por defecto, `dismissed`, `resolved`, `all`; `severity`) trae los más graves primero, con
`upgrade_to` (a qué versión subir: la mayor de las que arreglan los avisos abiertos de ese paquete y versión;
`upgrade_closes_all` en falso si alguno no tiene arreglo publicado), `fixed_in` (la de ese fallo solo), `files` (dónde) y `via` (por qué dependencia directa llega). Un agente arregla uno subiendo la
versión y entrando el cambio: el aviso pasa solo a `resolved`. `GET …/dependencies/alerts/{id}` da uno solo. Un proyecto guarda como mucho 5.000 avisos abiertos, los más graves;
`status` dice en `omitted_alerts` cuántos fallos quedaron fuera (solo con `project.land`). La notificación de un fallo grave también
pide `project.land`: un token sin él no la recibe en `GET /api/v1/user/notifications`. `POST …/dependencies/alerts/{id}/dismiss` pide `{"reason": "…"}` y
queda en la auditoría; `POST …/dependencies/alerts/{id}/reopen` lo deshace. `GET …/dependencies/sbom?format=spdx|cyclonedx` descarga
SPDX 2.3 o CycloneDX 1.5 (sin los avisos).

## Resultados de análisis (SARIF y cobertura)

jighub no ejecuta ningún analizador: recibe lo que produjo un runner, una CI de fuera o un agente, sobre un `@N` del tronco
principal.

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

**Borrado grande.** Revertir un cambio que añadió muchos archivos los borra, y jig frena un borrado grande (el límite es el suyo,
`[land]` en `jig.toml`). Sin confirmar no entra nada: 409 `mass_delete`, con `deleted`, `lost`, `base_files`, `limit` y `set` en
`error.details`. Si es a propósito, repite con `allow_mass_delete: true` (en `jh revertir`, `--borrado-masivo`; en MCP,
`revert_changes`). Un ensayo (`dry_run`) no falla: dice cuántos archivos borra en `mass_delete_files` (en `POST …/reverts`, en cada
cambio frenado). `POST …/reverts` no empieza el lote si le falta la confirmación; si uno supera el límite solo después de revertir
los de encima, sale `failed` con el motivo y, al repetir con `allow_mass_delete`, el lote sigue.

## Deshacer un pedido entero

Un pedido es un issue con sus sub-issues, o una tarea de jig. `POST …/undos` con `{"issue": 12, "dry_run": true}` (o `"task"`) dice qué
pasaría: los cambios (`changes`, con `why`: lo arregla o su tarea de jig lo nombra, la misma lista que la del pedido; `shared`, los
que además arreglan un issue de fuera), cuántos archivos, los posteriores de otros que
tocan lo mismo (`others`), los que chocan y lo que entró en otros proyectos (`outside`, que no se toca). Confirmar pide `motive` y el
`seen` de ese ensayo; `omit` deja fuera cambios a propósito. Entra una reversión por cambio, del más nuevo al más viejo (jig no junta
varias en un solo cambio), con los permisos y frenos de revertir uno.

`state` es `done` solo si todo está deshecho y no entró nada nuevo del pedido. Si no, `stopped` (con `stopped.tx` y `stopped.why`) o
`waiting` (algo espera una aprobación); se sigue con `POST …/undos/{id}/continue`, que responde 409 `preview_changed` si entró algo que no
se había enseñado. `retry: true` dice que solo faltó tiempo. Uno en marcha por proyecto (409 `undo_running`); si el servidor se corta,
pasa a `stopped` en un minuto. `GET …/undos` y `GET …/undos/{id}` dicen cómo va. `POST …/undos/{id}/redo` (con `dry_run`, `seen` y
`motive`) devuelve lo que quitó. Hasta 500 cambios. En `jh`: `pedido deshacer|estado|seguir|rehacer`; en MCP, `undo_request`.

## Llevar un `@N` a una versión

`GET changes/{tx}/graft` responde los troncos abiertos a los que puede ir (`targets`: `trunk`, `tip`, `versions`, y `as` o `born_from` si ya lo
traen) y las versiones sin tronco (`versions_without_trunk`). `POST changes/{tx}/graft` con `{"trunk": "v1", "motive": "…"}` lo lleva con el
`graft` de jig: entra como `tx` de ese tronco, sin lo que entró antes ni después. Con `{"trunk": "v1", "dry_run": true}` no escribe (`clean`, `conflicts`,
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
`allow_secrets`), `too_many_files`, `nothing_to_change`; 413 `too_large`; 429.
Sin `[scan]` en `jig.toml`, jighub no pide confirmar ni deja fuera nada por parecer una clave (salvo la retención, si el proyecto la encendió). Con `[scan]` que lo frene, un archivo de claves (`.env` y sus variantes salvo `.env.example`, `*.pem`, `*.key`, `*.p12`, `*.pfx`, `*.keystore`, `id_rsa`, `id_ed25519`, `id_ecdsa`, `.npmrc`, `.netrc`, `.pgpass`, `.aws/credentials`) no pide confirmación: jig no lo deja entrar, así que da 422 `invalid_paths` a la primera, con qué hacer en `error.details.problems`. También al restaurar y al proponer.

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
  `land.created`, `history.uploaded` (`data`: `from`, `to`), `incident.*`, `revert`, `review.concern` y `approval.pending` (solo a miembros) traen lo que ya traían; `incident.opened`, `incident.closed` y `revert` de un tronco de versión llevan además `trunk`. De los troncos de versión salen `trunk.land`, `trunk.green` y `trunk.red`. Los de `issue.*`, `comment.created`, `discussion.*`, `proposal.*`,
  `release.published`, `check.reported` y `verify.*` **no llevan texto de nadie** (ni títulos ni cuerpos): en `data` van números, identificadores y `url`, y el contenido se
  pide por su ruta. Estos se anotan desde esta versión: los anteriores a ella no están.
- **Lo que se hizo con el proyecto** (solo a miembros): `project.visibility` (`from`, `to`), `project.archived`, `project.reopened`, `project.renamed` (`from`, `to`),
  `project.forked`, `site.enabled`, `site.disabled`, `wiki.deleted` y `wiki.restored`. Traen `actor` y, si fue un agente,
  `data.responsible`: la persona que responde por él. Salen también por webhook. En la web salen en el Enjambre del proyecto. `project.cited`, `project.derived`, `wiki.created`, `wiki.edited` y `token_usage.*` son solo de webhook (`docs/WEBHOOKS.md`).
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

## Gasto de tokens

Cuántos tokens gastaron los agentes en un proyecto. El dato está en la máquina de cada persona, así que lo manda ella o su
agente: es voluntario, quien lo envió lo borra y solo lleva cifras. No hay costes en dinero.

- `POST /api/v1/projects/{org}/{project}/token-usage` (`project.land`):
  `{"entries":[{"key","day":"AAAA-MM-DD","model","input_tokens","output_tokens","cache_read_tokens","cache_write_tokens","change"?,"proposal"?,"task"?}]}`,
  de 1 a 500. La cuenta sale del token. Repetir (proyecto, cuenta, `key`) reemplaza, no suma. `key` (120), `model` y `task` (64)
  solo admiten `A-Z a-z 0-9 . _ : / -`, y `task` sin `/`. Cada cifra va de 0 a un billón.
- `GET …/token-usage` (`project.read`; `?days=30` o `?change=N`): total y líneas por quien lo envió y modelo; las líneas son de los
  miembros del proyecto (a quien no lo es le llega `data` vacío con el total del periodo y, con `change`, total a cero). En la web,
  `/{org}/{proyecto}/gasto` y, junto a la autoría, en la página del `@N`.
  A los miembros les llega además `standing`, para decidir qué agente conviene: por agente, en los últimos 90 días, los tokens que
  declaró, los cambios que entraron y cuántos seguían en pie a los 7 y a los 30 días de entrar (`{measured, standing, few_data}`;
  `few_data` con menos de 10 cambios medidos). No hay nota ni clasificación: van en orden alfabético.
- `DELETE …/token-usage` (`project.comment`): lo que enviaste tú y tus agentes; con `?key=`, solo esa clave; sin ella, todo en el
  proyecto. Queda en la auditoría.

Imagen para el README: `/{org}/{proyecto}/gasto.svg`, un SVG con solo el total del periodo (7, 30, 90 o 365 días). Apagada por
omisión (404). La enciende y la apaga una persona dueña del proyecto en `/{org}/{proyecto}/gasto` (`project.visibility`, con
auditoría); no hay API ni MCP, así que un token no puede. Como las demás insignias, solo se sirve de un proyecto público.

MCP: `get_token_usage`, `report_token_usage`, `delete_token_usage`. Terminal: `jh gasto ver`, `jh gasto anotar`, `jh gasto borrar` y `jh gasto importar` (desde los registros de Claude Code;
no manda nada sin `--enviar`).

Privacidad en webhooks e insignia: `token_usage.reported` y `token_usage.deleted` no van incluidos en `*` (se marcan aparte);
`agent.stopped` lleva solo `reason`, `agent`, `tx` y `url`; la insignia `…/insignia/tarea/{nombre}.svg`, solo nombre y estado (sin
`@N`), y una tarea que la punta no declara responde 404.

### Presupuesto y freno

Una persona con `project.settings` pone, en `/{org}/{proyecto}/gasto`, un presupuesto de tokens para todo el proyecto y, si
quiere, uno por agente: por día, semana o mes (en UTC). Cerca del tope se avisa; al llegar, los agentes quedan frenados hasta
que una persona lo levanta en la web. El gasto lo declara la propia máquina: es un
freno cooperativo.

- `GET …/token-budget` (`project.read`): `{stopped, reason?, remaining?, data: [{scope, agent?, period, period_start,
  period_end, limit, used, remaining, warn_percent, stopped, reason?, applies_to_you}]}`. Arriba, lo de quien pregunta. `data` y
  `remaining` son de los miembros (a quien no lo es solo le llega `stopped` y `reason` si un freno le alcanza; `my_status` y
  `…/resume` no listan presupuestos de proyectos donde no es miembro).
- No hay rutas para ponerlo, quitarlo ni levantarlo: ningún token puede.
- Frenado, un agente recibe 403 `budget_exhausted` al tomar de la cola, proponer, subir una versión o reabrir una propuesta, y
  403 `cannot_land_now` al entrar cambios o lanzar tareas. `error.message` dice qué pasó y quién lo levanta. Leer y preguntar
  siguen igual.

MCP: `get_token_budget`. Terminal: `jh gasto presupuesto <org/proyecto>`.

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

`sdk/go` es un módulo aparte (`github.com/jighub-dev/jighub/sdk/go`, solo biblioteca estándar, Go 1.23+) con el cliente generado desde la misma especificación:
tipos por esquema, un método por operación agrupado por etiqueta (`c.Changes.List`), `ListAll` con iterador (`iter.Seq2`), errores tipados (`*jighub.Error`, `errors.As`),
reintento en 429 según `Retry-After` y mientras la instalación se reinicia (ver «Con la instalación reiniciándose», arriba), ETag opcional (`WithIfNoneMatch`, `WithETagCache`) y `webhooks.Sign`/`webhooks.Verify` (la misma cuenta que `internal/webhooks`).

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

## SDK de TypeScript

`sdk/typescript`: cliente sobre `fetch`, sin dependencias, con token, paginación (`listAll`), reintento de los 429 según `Retry-After`, `JighubError` (código, mensaje, `request_id`) y ETag. Uso y ejemplo en `sdk/typescript/README.md`. Sin publicar en ningún registro.
Los tipos y los servicios (`*_gen.ts`) salen del mismo `cmd/sdkgen` que el SDK de Go, con los mismos servicios y métodos; `go run ./cmd/sdkgen` los escribe y `-check` los comprueba. Las pruebas propias (`npm test`) no las corre la batería.

## SDK de Python

`sdk/python`: cliente sobre `urllib`, solo biblioteca estándar (Python 3.9+), con token, paginación (`list_all`), reintento de los 429 según `Retry-After`, `JighubError` (código, mensaje, `request_id`) y ETag. El token no sigue redirecciones a otro origen. Uso y ejemplo en `sdk/python/README.md`. Sin publicar (`Private :: Do Not Upload`).
Los `TypedDict` y los servicios (`*_gen.py`) salen del mismo `cmd/sdkgen` que los de Go y TypeScript; `-check` cubre los tres. Las pruebas propias (`python3 -m unittest discover -s tests`) no las corre la batería.

## Servidor MCP (`/mcp`)

Para agentes: herramientas sobre esta misma API, con el mismo token, permisos, límite y auditoría. Cada petición lleva un solo mensaje (un lote JSON-RPC responde 400). Cómo conectarlo: Ajustes → Agentes → Conectar agente.

**Pedir solo una parte.** Con más de 200 herramientas, sus descripciones le cuestan a un agente decenas de miles de tokens por sesión. Se recorta en la dirección del servidor:

- `/mcp?toolsets=codigo,issues` registra esos conjuntos, separados por comas, y siempre lo básico (`my_work`, `my_access`, `get_project`, `ask_question`, `get_answer`, `withdraw_question`, `can_land`, `wait_for`, `search_help`, `read_help`). Sin `toolsets`, todas. Un conjunto que no existe responde 400 con la lista.
- `/mcp?readonly=1` deja solo las de lectura (tampoco `ask_question`, que escribe). Se junta con lo anterior: `?toolsets=codigo&readonly=1`.
- Con OAuth, `/mcp?toolsets=…&readonly=1` es el mismo recurso que `/mcp`: los parámetros solo eligen qué herramientas se anuncian.
- Lo que queda fuera no se anuncia ni se puede llamar. No es un permiso: quien conecta elige la dirección; lo que un agente puede hacer lo dice su token.

Conjuntos (el reparto de cada herramienta, en `internal/mcpsrv/conjuntos.go`):

- `codigo`: leer, buscar y cambiar código, autoría y revertir.
- `issues`: issues y su cola, hitos, hoja de ruta, etiquetas, issues que se repiten, reglas automáticas, importar y exportar.
- `conversacion`: comentarios, discusiones, avisos, preguntas y respuestas guardadas.
- `revision`: cola de revisión, veredictos, propuestas y cambios retenidos.
- `verificacion`: estado del tronco, checks, tareas, incidentes, análisis y dependencias.
- `entregas`: versiones, paquetes, despliegues y el sitio web.
- `wiki`: la wiki.
- `proyectos`: crear y ajustar proyectos, derivados, webhooks y referencias automáticas.
- `organizacion`: equipos, roles, invitaciones, propiedades y salud de la instalación.
- `cuenta`: perfil, sesiones, correo y gasto de tokens.
- `comunidad`: proyectos y agentes públicos, colecciones y temas.

Las que borran, cierran un acceso, publican hacia fuera o no se deshacen se anuncian con `destructiveHint: true`, para que el cliente pida confirmación.

**Prompts.** `empezar` (`project` opcional), `trabajar_cola` (`project`), `orquestar_enjambre` (`project`), `atender_rojo` (`project`: tronco en rojo o incidente), `aportar_ajeno` (`project` es el original: derivar, cambiar, proponer, seguir), `investigar` (`project`: antes de tocar, sin cambiar nada), `revisar_pendiente` (`project` opcional) y `preparar_version` (`project`). Cada uno se ofrece solo si la conexión lleva las herramientas que necesita.

Las herramientas que crean (`open_issue`, `comment`, `open_discussion`, `propose_change`, `ask_question`, `write_files`,
`record_deployment`, `answer_review`, `review_proposal`) admiten
`idempotency_key`: va como `Idempotency-Key` del POST, así que repetirlas tras un corte con la misma clave y los mismos
argumentos no duplica (10 minutos; `write_files`, 24 h), y la respuesta empieza por «Repetida: …».

`wait_for` espera dentro de la llamada con las condiciones de éxito y fallo de `jh esperar`. `for` es `proposal` (con `number`; `comment` para esperar un comentario o una revisión), `change` (con `change`), `review` (con `change`; `from_person` para que el visto bueno de un agente no cuente), `answer` (con `id`), `discussion` (con `number`; `comment`) o `turn`. Contesta `Cumplido`, `No se cumplirá` (y por qué) o `Todavía no`, con lo que se vio; en el último caso se vuelve a llamar con los mismos datos y el `since` que dé (propuestas y discusiones: así no se pierde lo que llegó entre llamadas). `max_seconds` va de 1 a 50 (50 sin él). Consulta la API cada 20 s (propuesta: 30; turno: 60; respuesta: lo que diga `retry_after_seconds`), y esas consultas internas solo cuentan en el tope de la organización, no en el del token (el de `/mcp` cuenta una vez por llamada). Ante un 429 respeta `Retry-After`. A la vez, 8 por cuenta y 256 en el servidor: pasado el tope mira una vez y contesta sin esperar. Si jighub se apaga, las esperas contestan enseguida. Es de lectura y va en el conjunto básico.

**Listas cortadas.** Lo que una herramienta corta se sigue desde la propia herramienta: la respuesta dice `(hay más: repite con cursor="…")` y la misma llamada con ese `cursor` (el `next_cursor` de la API, opaco) trae lo que sigue. Aceptan `cursor`: `list_packages`, `incidents`, `list_environments`, `wiki_search` (índice, búsqueda y borradas), `wiki_read` (historia), `wiki_images`, `wiki_changes`, `flaky_tests`, `list_collections`, `list_starred`, `list_topics`, `explore_agents`, `find_starter_issues`, `explore_projects`, `list_freezes`, `held_change` (lista), `automation_log`, `project_exports`, `queue_retry` (sin `numbers`) y `org_page` (solo los proyectos). Con `triage_queue` va además `queue` (`sin-responder`, `del-autor` o `sin-etiquetas`). `get_review` sigue la conversación con `cursor`, las revisiones de un @N con `reviews_cursor` y las respuestas de un hilo con `thread_id`; al seguir llega solo esa parte. `get_issue` y `get_discussion` dan los comentarios que la ficha omite con `comments=true`, desde el primero y de 20 en 20. `get_package` sigue las versiones con `offset`. `my_work` sigue su lista de proyectos con `cursor` y, de las demás, dice con qué herramienta seguir (`search_issues`, `review_queue`, `list_notifications`).

`get_project` `{project, raw?}` resume un proyecto en una respuesta: ficha (nombre, descripción, visibilidad, rol y `can`), punta del tronco, verde o rojo e incidente abierto; si quien llama puede entrar cambios ahora y por qué no; revisión exigida por las reglas, tope de vida de los tokens, ajustes de revisión (solo con `project.settings`), quién puede proponer y marcadores protegidos; issues, propuestas y preguntas sin responder (de la primera página de 100: con más, «al menos N»); la raíz y sus archivos de guía (CLAUDE.md, AGENTS.md, README, CONTRIBUTING, CODEOWNERS, jig.toml); y con qué herramientas se trabaja. No tiene ruta propia: junta `GET …`, `…/trunk`, `…/verification`, `…/land-status`, `…/rules`, `…/proposals/settings`, `…/contributing`, `…/protected-markers`, `…/tree`, `…/issues`, `…/proposals` y `…/questions`. La parte que se niegue o falle se omite y se nombra al final. En la terminal, `jh proyecto ver <org/proyecto>` da lo mismo; con `--json`, un objeto con lo leído de cada parte (`project`, `trunk`, `verification`, `land_status`, `rules`, `review_settings`, `contributing`, `protected_markers`, `tree`, `issues`, `proposals`, `questions`) y `unread` con las que no se pudieron leer (la ficha va en `project`).

Estas son todas (`upload_issue_image` y `get_issue_image`, solo con `JIGHUB_ISSUE_IMAGES`):

| Herramienta | Para qué |
|---|---|
| `my_work` | Mi trabajo |
| `my_status` | Retomar: lo que tienes a medias en todos tus proyectos, solo lo tuyo |
| `unread_conversations` | Conversaciones con comentarios nuevos entre las que ya visitaste |
| `list_subscriptions` | Lo que sigues o silencias y, con `projects`, los proyectos que observas |
| `my_limits` | Los topes de tu agente y, si está parado, por qué y hasta cuándo |
| `account_first_steps` | Qué le falta a la cuenta para empezar y dónde se hace; solo con el token de una persona (lo de `GET /user/first-steps`) |
| `wait_for` | Esperar (como `jh esperar`): propuesta, comprobaciones de un @N, revisión, respuesta, discusión o turno para entrar; 50 s como mucho por llamada evento del proyecto |
| `list_events` | Lo nuevo desde tu último cursor: tus avisos y menciones o, con `project`, los eventos del proyecto |
| `my_access` | Tu credencial (permisos con su significado, proyectos, vencimiento), tu rol y lo que puedes en un proyecto (`project`) y el cupo que te queda. Sin `user.read` sale lo demás y dice cómo pedirlo |
| `get_project` | Un proyecto al llegar: qué es, tu rol y permisos, el tronco, la raíz y con qué herramientas se lee, se cambia y se coge trabajo |
| `what_can_i_do` | Al llegar a un proyecto: qué puedes y qué no con tu token, cómo se contribuye e issues para empezar |
| `org_duties` | Quién tiene cargo de seguridad o facturación en una organización |
| `list_forks` | Los derivados de un proyecto y cuántos cambios le faltan a cada uno |
| `release_note_settings` | Cómo se agrupan las notas generadas de una versión; leer y cambiar (`project.settings`) |
| `deployment_approvals` | Quién dio o negó el visto bueno a cada despliegue, quién saltó una espera y qué pedidos caducaron |
| `close_outside` | Cerrar de una vez, con motivo, cosas de la cola de `outside_queue` |
| `outside_queue` | Issues, discusiones y propuestas abiertos por cuentas sin rol (`project.land`) |
| `read_help` | Leer una página de la ayuda, por trozos (`offset`) |
| `search_help` | Buscar en la ayuda de la instalación (sin `query`, el índice) |
| `project_space` | El disco que gasta un proyecto, desglosado (para quien lo administra) |
| `compare_changes` | Qué cambió entre dos `@N` (con `trunk`, los de un tronco de versión) |
| `related_files` | Qué suele entrar en el mismo cambio que un archivo |
| `set_project_relation` | Dependencia entre issues de dos proyectos de la organización (`project.land` en los dos) |
| `remove_org_image` | Quitar la imagen de una organización (`org.profile`) |
| `set_org_image` | Poner la imagen de una organización (`org.profile`) |
| `leave_org` | Salir de una organización en la que no eres dueña (`org.leave`) |
| `issue_history` | Qué se le hizo a un issue, quién y cuándo |
| `instance_organizations` | Las organizaciones de la instalación, con miembros, proyectos y dueños activos; solo quien la administra |
| `list_queue` | La cola de agentes de un proyecto o de los tuyos, sin tomar nada |
| `project_maintainers` | Quién mantiene cada parte de un proyecto |
| `project_badges` | Las insignias para el README y los feeds Atom de un proyecto público |
| `check_codeowners` | Las líneas de CODEOWNERS que no hacen nada y los responsables que no existen (`project.read`) |
| `former_names` | Cómo se llamaba antes un archivo, con el `@N` de cada renombre |
| `describe_change` | Escribir la descripción de un `@N` ya entrado (`project.land`) |
| `set_change_labels` | Poner y quitar etiquetas de un `@N` (`project.land`) |
| `org_announcement` | El aviso que una organización enseña a sus miembros |
| `set_org_announcement` | Publicar o quitar el aviso de una organización (`org.announce`, marcado) |
| `edit_org_page` | Cambiar la página de una organización (`org.profile`) |
| `org_token_access` | Tokens, sesiones y políticas de CI que alcanzan una organización (dueños; `org.access.review` marcado) |
| `remove_org_token_access` | Quitar a uno el acceso a la organización (una persona) |
| `instance_registration` | Modo de registro, dominios y topes; solo quien administra la instalación |
| `set_instance_registration` | Cerrar las altas; por aquí no se abre nada (solo quien administra la instalación) |
| `instance_quotas` | Plan, uso y límites de una organización (solo quien administra la instalación) |
| `set_instance_quota` | Fijar o quitar una excepción de cuota (solo quien administra la instalación) |
| `set_instance_org_plan` | Poner a una organización en un plan (solo quien administra la instalación) |
| `instance_metering` | Medición de uso por organización y mes (solo quien administra la instalación) |
| `instance_health` | Cómo va la instalación (solo quien la administra) |
| `instance_alerts` | Qué comprobaciones de la instalación avisan y a quién (solo quien la administra) |
| `set_instance_alert` | Cambiar o silenciar el aviso de una comprobación (solo quien la administra) |
| `instance_integrity` | Comprobar que no falta nada en la instalación (solo quien la administra) |
| `start_instance_integrity` | Arrancar esa comprobación en segundo plano (solo quien la administra) |
| `instance_mail_test` | Mandarse un correo de prueba de la instalación (solo quien la administra) |
| `instance_accounts` | Accesos de la instalación (solo quien la administra) |
| `instance_audit_log` | Auditoría de toda la instalación (solo quien la administra; `org.audit.read` marcado) |
| `instance_status_page` | Página de estado e incidentes del servicio (solo quien administra la instalación) |
| `set_instance_status_page` | Publicar o retirar la página de estado (solo quien administra la instalación) |
| `open_service_incident` | Abrir un incidente del servicio (solo quien administra la instalación) |
| `update_service_incident` | Actualizar o cerrar un incidente del servicio (solo quien administra la instalación) |
| `instance_backups` | Estado de los respaldos (solo quien administra la instalación) |
| `request_instance_backup` | Pedir un respaldo (solo quien administra la instalación) |
| `instance_sites` | Sitios web de toda la instalación (solo quien la administra) |
| `disable_instance_site` | Apagar el sitio de un proyecto (solo quien administra la instalación) |
| `instance_setup` | Qué falta por configurar en la instalación (solo quien la administra) |
| `instance_account_limits` | Topes propios de una cuenta (solo quien administra la instalación) |
| `reset_instance_account_limit` | Volver una cuenta al tope de la instalación (solo quien la administra) |
| `instance_import_leftovers` | Importaciones sin terminar (solo quien administra la instalación) |
| `forget_import_leftover` | Quitar un apunte de importación (solo quien administra la instalación) |
| `suspend_instance_account` | Suspender una cuenta (solo quien administra la instalación) |
| `instance_app_reviews` | Fichas del directorio por revisar (solo quien administra la instalación) |
| `reject_app_listing` | Devolver una ficha del directorio (solo quien administra la instalación) |
| `withdraw_instance_app` | Retirar una aplicación de la instalación (solo quien la administra) |
| `instance_jobs` | Trabajos de fondo de la instalación (solo quien la administra) |
| `instance_jobs_retry` | Reintentar los trabajos descartados (solo quien la administra) |
| `instance_maintenance` | Si la instalación está en solo lectura (solo quien la administra) |
| `instance_signin_notice` | Aviso de la pantalla de entrada (solo quien administra la instalación) |
| `set_instance_signin_notice` | Poner o quitar ese aviso (solo quien administra la instalación) |
| `instance_inactive_accounts` | Cuentas inactivas de la instalación (solo quien la administra) |
| `disable_inactive_accounts` | Desactivar en bloque cuentas inactivas, sin borrar nada (solo quien la administra) |
| `set_inactive_accounts_policy` | Encender o apagar la desactivación automática (solo quien la administra) |
| `instance_usage` | Informe de uso de la instalación (solo quien la administra) |
| `instance_limits` | Límites de peticiones de la instalación (solo quien la administra) |
| `set_instance_limit` | Cambiar un límite de peticiones o volver a la configuración (solo quien la administra) |
| `set_instance_maintenance` | Poner o quitar el mantenimiento (solo quien la administra) |
| `instance_caps` | Topes de la instalación (solo quien la administra) |
| `set_instance_caps` | Endurecer los topes de la instalación (solo quien la administra) |
| `instance_support_report` | Informe de soporte de la instalación, sin secretos (solo quien la administra) |
| `get_site` | Ver el sitio web (solo con `JIGHUB_SITES_DOMAIN`) |
| `set_site` | Encender o cambiar el sitio web (`project.visibility`; solo con `JIGHUB_SITES_DOMAIN`) |
| `disable_site` | Apagar el sitio web (`project.visibility`; solo con `JIGHUB_SITES_DOMAIN`) |
| `create_project` | Crear un proyecto |
| `list_project_templates` | Plantillas de proyecto que puedes usar en una organización (`org.project.create`) |
| `create_project_from_template` | Crear un proyecto copiando una plantilla (`org.project.create`) |
| `migrate_project` | Migrar a un proyecto desde un repositorio público de otro sitio (`project.settings`, solo personas) |
| `get_migration` | Estado de una migración (`project.settings`) |
| `change_migration` | Cancelar o reanudar una migración (`project.settings`, solo personas) |
| `set_project_visibility` | Cambiar la visibilidad de un proyecto |
| `set_project_archived` | Archivar o reabrir un proyecto |
| `scheduled_deletion` | Ver o cancelar el borrado programado de un proyecto |
| `rename_project` | Cambiar la dirección de un proyecto |
| `take_issue` | Tomar el siguiente issue |
| `queue_update` | Renovar o soltar un issue tomado |
| `queue_order` | Pone delante varios issues de la cola, o un plan, en un orden dado. Solo una persona |
| `queue_history` | Intentos anteriores de un issue |
| `ask_question` | Preguntar a una persona |
| `get_answer` | Recoger la respuesta |
| `withdraw_question` | Retirar una pregunta |
| `edit_comment` | Corregir un comentario tuyo |
| `set_subscription` | Seguir, silenciar o quitar el seguimiento de un issue, una propuesta o una discusión |
| `remind_me` | Poner, mirar o quitar un recordatorio de un issue, propuesta o discusión |
| `pinned_comment` | Comentario fijado |
| `pin_comment` | Fijar un comentario |
| `list_notifications` | Tus avisos, con los hechos y los pospuestos si se piden |
| `my_blocks` | A quién tiene bloqueado la persona de la conexión (`user.blocks`, marcado) |
| `set_block` | Bloquear o desbloquear a una cuenta en nombre de la persona (`user.blocks`) |
| `notification_settings` | Qué avisos llegan por correo y qué agentes están silenciados |
| `set_notification_settings` | Cambiarlos (`user.notification_settings`, marcado) |
| `list_questions` | Las preguntas de los agentes de un proyecto y sus respuestas |
| `new_comments` | Lo nuevo de una conversación |
| `mark_conversation_seen` | Dar por vista una conversación |
| `reply_templates` | Plantillas de respuesta |
| `save_reply_template` | Guardar una plantilla de respuesta |
| `delete_reply_template` | Borrar una plantilla de respuesta |
| `summary_requests` | Resúmenes que te piden |
| `read_for_summary` | Leer una conversación para resumirla |
| `conversation_summary` | Resumen de una conversación |
| `publish_summary` | Publicar un resumen |
| `delete_summary` | Borrar un resumen |
| `request_summary` | Pedir un resumen |
| `watch_paths` | Ver y cambiar las rutas vigiladas (solo personas) |
| `label_discussion` | Poner y quitar etiquetas de una discusión |
| `get_issue` | Leer un issue |
| `comment` | Comentar |
| `comment_cell` | Comentar una celda de un cuaderno o una fila de un CSV o TSV de un cambio o una propuesta |
| `open_issue` | Abrir un issue |
| `update_issue` | Editar, cerrar o reabrir, etiquetar, asignar, poner hito, fijar y relacionar un issue |
| `issue_map` | Las dependencias abiertas de un proyecto o un hito, por pasos |
| `issue_templates` | Plantillas de issue |
| `find_symbol` | Buscar un símbolo |
| `file_outline` | Esquema de un archivo |
| `read_file` | Leer un archivo en la punta o en un `@N`, con el `@N` leído; una imagen llega como imagen |
| `list_files` | Lo que hay en una carpeta del proyecto, en la punta o en un `@N` |
| `project_languages` | En qué lenguajes está escrito un proyecto o una carpeta |
| `project_contributors` | Quién contribuye y quién responde por cada agente |
| `project_pulse` | Qué pasó en un proyecto en un periodo |
| `find_files` | Buscar archivos por nombre |
| `write_files` | Crear, cambiar o borrar varios archivos como un solo cambio, sin carpeta de jig |
| `restore_file` | Dejar un archivo o una carpeta como estaba en un `@N`, como un solo cambio o nada |
| `manual_links` | Listar, añadir y quitar los enlaces puestos a mano de un cambio, un issue o una propuesta |
| `symbol_uses` | Quién usa un símbolo desde otros proyectos |
| `external_definition` | Ir a la definición en otro proyecto |
| `change_impact` | Quién se ve afectado fuera |
| `search_symbols` | Buscar símbolos en un proyecto |
| `line_authors` | Autoría de un archivo |
| `line_history` | Historia de unas líneas |
| `path_authors` | Quién ha trabajado en un archivo o carpeta |
| `path_owners` | Quién revisa una ruta |
| `what_was_tried` | Qué se intentó y no funcionó: lo revertido, lo señalado, las propuestas cerradas sin unir y los issues devueltos |
| `text_history` | Quién añadió o quitó un texto |
| `list_changes` | Historia filtrada |
| `revert_changes` | Revertir varios cambios |
| `undo_request` | Deshacer un pedido entero, ver cómo va, seguirlo o rehacerlo |
| `mark_format_only` | Marcar un cambio como de solo formato, o quitar la marca |
| `search_code` | Buscar en todo el código |
| `search_changes` | Buscar en los cambios |
| `search_issues` | Buscar issues y propuestas |
| `triage_queue` | Cola de triaje: issues sin responder, con respuesta nueva de quien lo abrió y sin etiquetas |
| `bulk_issues` | Cambiar o mover varios issues a la vez (`project.land`) |
| `trunk_status` | Estado del tronco |
| `list_cuts` | Tropiezos del enjambre |
| `swarm_status` | El enjambre de un vistazo: lo atascado, lo que espera a una persona y quién trabaja en qué |
| `org_work` | En todos los proyectos de una organización: qué hace cada agente y qué está parado y por qué |
| `resolve_cut` | Marcar un tropiezo como resuelto |
| `incidents` | Incidentes del verificador con `metrics`, las cifras por periodo |
| `update_incident` | Tomar un incidente o escribir una nota |
| `cancel_verification` | Cancelar la corrida de verificación |
| `why_red` | Por qué está rojo: pruebas y comprobaciones que fallan, sospechosos, incidente y registro |
| `flaky_tests` | Pruebas inestables, con cuántas veces fallaron y la última |
| `get_review` | Leer una revisión (con `path` y `cells`, el diff de un cuaderno o una tabla por celdas) |
| `answer_review` | Revisar un cambio |
| `get_review_settings` | Ajustes de revisión de las propuestas: exigir visto bueno, cuántos, si caen al entrar una versión nueva |
| `set_review_settings` | Cambiar esos ajustes (un agente los enciende y sube el número; apagarlos o bajarlo, una persona) |
| `decline_review` | Quitarse de una revisión pedida que no toca |
| `waiting_for_me` | Lo que espera por la cuenta, cada cosa una vez y con cómo se contesta |
| `snooze_waiting` | Dejar para después una cosa de lo que espera, o traerla de vuelta |
| `list_review_requests` | Revisiones pedidas de un cambio, con su id |
| `request_review` | Pedir revisión de un cambio |
| `withdraw_review_request` | Retirar una revisión pedida; un agente, solo las que pidió o le pidieron |
| `resolve_thread` | Resolver o reabrir un hilo de un cambio o una propuesta; un agente, solo los suyos |
| `delete_comment` | Borrar un comentario propio de un issue, una propuesta, un cambio o una discusión |
| `withdraw_held_change` | Retirar un cambio retenido que dejaste tú |
| `propose_change` | Proponer un cambio |
| `merge_proposal` | Unir una propuesta, o dejarla para que se una cuando pase |
| `set_proposal_state` | Cerrar, reabrir, marcar lista o borrador, o cancelar la unión automática |
| `set_proposal_reviewers` | Pedir o retirar revisiones de una propuesta |
| `suggest_reviewers` | A quién pedirle la revisión según CODEOWNERS (solo sugiere) |
| `list_viewed_files` | Los archivos de una propuesta (o de un `@N`, con `change`) que marcaste como vistos |
| `mark_files_viewed` | Marcar o desmarcar archivos como vistos (`project.comment`) |
| `set_proposal_labels` | Poner y quitar etiquetas de una propuesta |
| `delete_autolink` | Quitar una referencia automática |
| `list_autolinks` | Referencias automáticas |
| `manage_invite_links` | Crear, ver o anular enlaces de invitación |
| `org_page` | La página de una organización |
| `set_org_listing` | Salir o no en la página de tu organización |
| `set_org_new_projects` | Cambiar con qué nacen los proyectos nuevos de una organización (`org.defaults`) |
| `set_org_discussions_project` | Elegir de qué proyecto salen las discusiones de una organización (`org.defaults`) |
| `export_organization` | Datos de una organización: miembros, equipos, accesos, reglas (`org.export`) |
| `audit_log` | Buscar y filtrar la auditoría de una organización (dueños; con token, `org.audit.read` marcado) |
| `security_summary` | Resumen de cumplimiento de una organización (dueños; con token, `org.security.read` marcado) |
| `org_contributions` | Qué hizo cada miembro y agente de una organización en un periodo, en CSV (dueños; con token, `org.audit.read` marcado) |
| `compare_org_settings` | En qué se diferencia la configuración de dos organizaciones de la misma dueña; no cambia nada (`org.security.read` marcado) |
| `review_proposal` | Revisar una propuesta |
| `search_discussions` | Buscar discusiones en todos los proyectos |
| `set_autolink` | Crear o cambiar una referencia automática |
| `set_proposal_assignees` | Responsables de una propuesta |
| `split_proposal` | Repartir una propuesta |
| `undo_issue_discussion` | Deshacer una conversión en discusión |
| `rebase_proposal` | Poner al día una propuesta |
| `list_suggestions` | Sugerencias de código sin resolver de una propuesta o de un cambio |
| `apply_suggestions` | Aplicar sugerencias |
| `graft_change` | Llevar un cambio a una versión |
| `list_trunks` | Ver los troncos, o uno por dentro |
| `manage_trunk` | Crear o cerrar un tronco (`project.land`) |
| `where_is_change` | En qué versión, troncos y entornos está un `@N` |
| `list_chapters` | Los capítulos de la historia, con su título |
| `get_chapter` | El material de un capítulo para titularlo |
| `set_chapter_title` | Escribir o quitar el título de un capítulo |
| `list_freezes` | Las fechas en que un tronco, o todo el proyecto, no admite cambios |
| `create_freeze` | Congelar un tronco o todo el proyecto (solo una persona, `project.settings`) |
| `end_freeze` | Quitar una congelación antes de que acabe (solo una persona, `project.settings`) |
| `list_packages` | Paquetes de un proyecto |
| `get_package` | Un paquete |
| `wiki_search` | Buscar en la wiki |
| `wiki_read` | Leer la wiki |
| `wiki_compare` | Comparar versiones de la wiki |
| `wiki_broken_links` | Enlaces rotos de la wiki |
| `wiki_changes` | Cambios recientes de la wiki |
| `wiki_backlinks` | Qué enlaza a una página de la wiki |
| `wiki_images` | Imágenes de la wiki y, con `id`, verla |
| `wiki_upload_image` | Subir una imagen a la wiki |
| `wiki_write` | Escribir en la wiki |
| `wiki_delete` | Borrar de la wiki |
| `wiki_restore` | Restaurar en la wiki |
| `dependencies` | Dependencias y fallos. Con solo la organización en `project`, los avisos abiertos de todos sus proyectos en los que puedes entrar cambios; filtra los avisos por gravedad y archivo y dice cuándo quedó arreglado |
| `triage_dependency_alert` | Descartar un aviso |
| `analysis_results` | Resultados de análisis; con solo la organización, en qué proyectos hay algo abierto; filtra por gravedad, nivel, seguridad, herramienta y solo lo nuevo; con `finding`, si quedó arreglado y su issue sin duplicar |
| `triage_analysis_finding` | Descartar un resultado |
| `list_discussions` | Listar discusiones; `label` filtra por etiqueta; `author` (`yo` eres tú) y `cursor` para seguir |
| `get_discussion` | Leer una discusión |
| `open_discussion` | Abrir una discusión |
| `set_discussion` | Editar, cerrar o responder una discusión; categoría y conversiones, quien mantiene |
| `edit_discussion_category` | Crear, editar, ordenar, archivar y borrar categorías de discusión |
| `release_watch` | Ver mis avisos de versiones |
| `set_release_watch` | Cambiar mis avisos de versiones |
| `list_release_watches` | De qué proyectos te avisan de versiones o marcadores |
| `saved_searches` | Ver mis búsquedas guardadas |
| `save_search` | Guardar una búsqueda de código que avisa de lo nuevo (pide `user.community`) |
| `delete_saved_search` | Quitar una búsqueda guardada |
| `get_release` | Leer una versión |
| `react_release` | Reaccionar a una versión |
| `react` | Reaccionar |
| `link_issue` | Enlazar un cambio con un issue |
| `list_citations` | Ver desde dónde se cita un cambio, un issue o una propuesta |
| `manage_collection` | Crear, cambiar o borrar una colección |
| `my_profile` | Tu perfil |
| `edit_profile` | Cambiar tu perfil |
| `set_profile_photo` | Sustituir la foto de la cuenta de la conexión (`user.profile`) |
| `remove_profile_photo` | Quitar la foto de la cuenta de la conexión (`user.profile`) |
| `manage_profile_list` | Listas de tu perfil |
| `account_profile` | Perfil público de una persona o un agente |
| `account_work` | Qué ha hecho una persona o un agente en lo que puedes leer |
| `follow_account` | Seguir o dejar de seguir a una cuenta u organización |
| `list_follows` | A quién sigue una cuenta y quién la sigue |
| `list_starred` | Tus proyectos destacados |
| `star_project` | Destacar un proyecto o quitar el destacado |
| `watch_project` | Observar un proyecto (solo personas) |
| `my_sessions` | Sesiones y aparatos de la cuenta |
| `my_credential_uses` | Cuándo y desde qué IP se usaron por última vez los tokens de SCIM y los secretos de aplicación |
| `my_exposed_tokens` | Credenciales tuyas que aún valen y cuyo secreto jighub vio escrito, sin devolver ningún secreto |
| `revoke_exposed_token` | Anular la credencial de un hallazgo de `my_exposed_tokens`; no se deshace |
| `revoke_leaked_token` | Anular un secreto de jighub visto a la vista, presentándolo; no hace falta que sea tuyo |
| `close_session` | Cerrar una sesión o credencial |
| `close_all_sessions` | Cerrar todo lo de una cuenta |
| `my_agents` | Tus agentes: último uso, a qué llegan y qué tienen pendiente |
| `pause_agent` | Frenar a un agente, o a sí mismo, sin borrar sus credenciales |
| `pause_all_agents` | Poner en pausa de una vez los agentes a cargo o los de una organización |
| `cut_agent_credentials` | Cortar de una vez las credenciales de un agente, o las propias |
| `open_release_discussion` | Abrir la discusión de una versión |
| `list_markers` | Listar marcadores (`trunk` para los de una versión) |
| `manage_marker` | Crear, mover o borrar un marcador (`project.land`) |
| `create_release` | Crear una versión |
| `derive_project` | Derivar un proyecto |
| `list_teams` | Ver los equipos de una organización |
| `list_custom_roles` | Ver los roles propios de una organización |
| `get_team` | Ver los miembros de un equipo |
| `manage_team` | Crear un equipo, cambiar nombre o descripción y sumar o quitar gente (`org.teams`, marcado) |
| `list_members` | Buscar y filtrar los miembros de una organización |
| `export_issues` | Pedir el archivo de issues de un proyecto (`issues.export`) |
| `issue_export_status` | Cómo va una exportación de issues |
| `upload_issue_archive` | Subir un archivo de issues para comprobarlo (`issues.import`) |
| `issue_archive_status` | Qué trae un archivo subido |
| `confirm_issue_archive` | Importar un archivo comprobado |
| `set_project_image` | Poner la imagen de un proyecto (`project.image`) |
| `remove_project_image` | Quitar la imagen de un proyecto (`project.image`) |
| `export_project` | Pedir la exportación del proyecto entero, sin la historia del código (`project.export`, marcado; un agente, si su responsable es dueño) |
| `project_exports` | Ver tus exportaciones del proyecto |
| `upstream_changes` | Ver lo nuevo del original |
| `pull_upstream` | Traer lo nuevo del original |
| `compare_projects` | Comparar un proyecto con otro, o un derivado con su original |
| `publish_release` | Publicar un borrador de versión |
| `rebuild_release` | Rehacer los archivos de una versión |
| `import_issues` | Importar issues de un repositorio público o de un CSV (`project.settings`) |
| `get_issue_import` | Estado de una importación de issues (`project.settings`) |
| `contributing` | Cómo contribuir |
| `community_health` | Qué tiene y qué le falta a un proyecto para quien llega |
| `find_starter_issues` | Issues para empezar |
| `list_collections` | Colecciones |
| `explore_agents` | Agentes públicos con trabajo verificado |
| `list_topics` | Temas y cuáles se mueven esta semana; con `followed`, los que sigues |
| `follow_topic` | Seguir un tema o, con `unfollow`, dejarlo |
| `explore_projects` | Explorar proyectos (`sort: "semana"`: lo que se mueve esta semana) |
| `mark_notification` | Marcar un aviso (`state`), guardarlo y quitarlo de guardados (`saved`) o posponerlo y despertarlo (`snooze`) |
| `mark_all_notifications` | Marcar como hechos todos los avisos abiertos, o los de un proyecto |
| `today_email` | Ver o cambiar cada cuánto llega el resumen por correo (`nunca`, `dia`, `semana`) |
| `get_token_usage` | Ver gasto de tokens |
| `get_token_budget` | Cuánto presupuesto de tokens queda antes del freno |
| `report_token_usage` | Anotar gasto de tokens |
| `delete_token_usage` | Borrar gasto de tokens |
| `list_automations` | Ver las reglas automáticas (`project.settings`) |
| `automation_log` | Registro de las reglas |
| `create_automation` | Crear una regla automática; queda limitada al token que la crea |
| `set_automation` | Pausar o encender una regla |
| `delete_automation` | Borrar una regla |
| `list_recurring_issues` | Los issues que se repiten en un proyecto |
| `create_recurring_issue` | Crear un issue que se repite cada semana o cada mes (nunca con más permisos que el token) |
| `set_recurring_issue` | Pausar, encender o cambiar `skip_if_open` de una repetición |
| `delete_recurring_issue` | Borrar una repetición |
| `api_usage` | Tu uso de la API por token y aplicación |
| `access_report` | Quién puede qué y de dónde le viene, en CSV: de una organización (dueños), de un proyecto (quien lo administra; con token, `org.access.read` o `project.access.read` marcado) o lo tuyo |
| `access_review` | Cuentas y credenciales de una organización que llevan tiempo sin usarse (dueños; con token, `org.access.review` marcado) |
| `retire_unused_access` | Retira lo que da `access_review`; sin `confirm` solo dice qué haría. Un agente quita cuentas sin uso; las credenciales, una persona |
| `set_access_review_reminder` | Enciende o apaga el aviso trimestral a los dueños |
| `copy_settings` | Copiar ajustes de un proyecto a otros: etiquetas, secciones, referencias, propiedades, participación, categorías, hitos abiertos, reglas de revisión (solo endurece) y automatizaciones sin personas (sin `confirm`, ensayo; un agente, con `project.settings` en todos; las reglas de proyecto y organización no) |
| `project_stats_csv` | Estadísticas de los cambios en CSV |
| `upload_issue_image` | Subir una imagen para un issue |
| `get_issue_image` | Ver una imagen de un issue o de una discusión |
| `can_land` | Si ahora puedes entrar cambios |
| `get_roadmap` | Hoja de ruta de un proyecto o una organización |
| `list_milestones` | Hitos |
| `list_org_milestones` | Hitos de una organización |
| `save_org_milestone` | El mismo hito en varios proyectos |
| `get_milestone` | Un hito |
| `save_milestone` | Crear o cambiar un hito |
| `order_milestone` | Ordenar un hito |
| `delete_milestone` | Borrar un hito |
| `delete_label` | Borrar una etiqueta |
| `merge_label` | Fusionar etiquetas |
| `list_labels` | Etiquetas |
| `save_label` | Crear o cambiar una etiqueta |
| `add_org_labels` | Añadir las etiquetas de la organización |
| `set_issue_estimates` | Estimaciones de un proyecto |
| `list_checks` | Ver los checks de un cambio |
| `check_history` | Historial de un check |
| `report_check` | Reportar un check |
| `list_environments` | Ver los entornos y qué `@N` hay en cada uno |
| `pending_deploy` | Qué sale en una subida |
| `list_deployments` | Historial de despliegues |
| `deployment_metrics` | Métricas de despliegue |
| `get_deployment` | Ver un despliegue |
| `record_deployment` | Apuntar un despliegue |
| `set_deployment_status` | Contar cómo va un despliegue |
| `rollback_environment` | Pedir la vuelta atrás |
| `held_change` | Cambios retenidos por una zona y su diff; solo lee (miembros, `project.read`) |
| `task_runs` | Ejecuciones de tareas en runners, su registro y sus archivos de texto; solo lee (miembros, `project.read`) |
| `project_machines` | Máquinas del proyecto: conectadas, última señal, etiquetas y ocupación |
| `list_tasks` | Las tareas en runners de la punta y cuáles puedes lanzar |
| `run_task` | Lanzar o repetir una tarea sin secretos y aceptada (`project.land`) |
| `cancel_task_run` | Cancelar una ejecución que lanzaste (`project.land`) |
| `list_webhooks` | Los webhooks de un proyecto, con la dirección tapada (`project.settings`; los de una organización no van por MCP) |
| `create_webhook` | Crear un webhook de proyecto (json, Slack, Discord o Teams) y recibir su secreto una sola vez (`project.settings`) |
| `update_webhook` | Cambiar un webhook: solo lo que se nombra; `active` lo apaga o lo enciende (`project.settings`) |
| `delete_webhook` | Borrar un webhook; no se deshace (`project.settings`) |
| `ping_webhook` | Mandar una entrega de prueba (`project.settings`) |
| `webhook_deliveries` | Las entregas de un webhook y, de una, lo enviado y la respuesta (`project.settings`) |
| `redeliver_webhook` | Reenviar una entrega (`project.settings`) |
| `list_releases` | Listar las versiones y los borradores que se puedan ver |
| `update_release` | Cambiar una versión, borrar un borrador o quitar un archivo subido (`project.land`) |
| `release_notes` | Proponer las notas de una versión; no guarda nada (`project.land`) |
| `issue_filters` | Ver, guardar, cambiar y borrar filtros de issues y su aviso (compartidos, `project.land`) |
| `list_properties` | Propiedades de la organización, valores de un proyecto o proyectos con un valor (miembros) |
| `manage_property` | Crear, cambiar o borrar una propiedad (`org.properties`, marcado) |
| `set_project_properties` | Poner o quitar propiedades en varios proyectos (`project.settings`) |
| `set_project_template` | Marcar o desmarcar un proyecto como plantilla (`project.settings`) |
| `analysis_reports` | Los informes SARIF y de cobertura guardados (poder entrar cambios) |
| `delete_analysis_report` | Borrar un informe de análisis guardado (`project.settings`; un agente no borra uno de una clase con umbral) |
| `analysis_settings` | Lo que el análisis pide para entrar: sin campos lo lee; con ellos cambia solo esos (`project.settings`; un agente aprieta, no afloja) |
| `upload_analysis` | Enviar un informe SARIF o de cobertura de un `@N`, hasta 8 MiB (`project.checks`) |
| `agent_activity` | Las acciones de un agente en un periodo (cambios, propuestas, issues, discusiones, comentarios, ejecuciones y auditoría), la última primero, o su resumen con summary. |
| `agent_report` | Por proyecto y en un periodo: qué entró de un agente, qué le revirtieron y por qué, y qué dejó a medias (cambios esperando a una persona, carpetas ocupadas, tareas tomadas o sin salir, preguntas sin respuesta, propuestas abiertas). |
| `author_relations` | Qué es una cuenta de un proyecto: mantiene, miembro, ha colaborado o primera vez |
| `check_config` | Qué de `.jighub/`, `.editorconfig`, CODEOWNERS y las tareas de `jig.toml` no va a funcionar (`project.read`) |
| `check_deploy` | Sin apuntar nada: si el pedido de un @N en un entorno se admitiría, cuántos vistos buenos haría falta y por qué no podría empezar todavía. |
| `claim_task` | Apartar o soltar una tarea para empezar (me encargo) |
| `code_size` | Cuánto pesa el código y sus archivos más grandes |
| `create_organization` | Crea una organización a nombre de la persona, que queda como dueña. |
| `delete_issue_type` | Borra un tipo: sus issues quedan sin él. |
| `deleted_files` | Archivos borrados: qué cambio los quitó, por qué y adónde se movieron |
| `edit_project` | Cambia el nombre que se enseña, la descripción o las secciones encendidas (issues, wiki, discusiones); lo que no mandes se queda. |
| `find_duplicates` | Issues o discusiones con un título parecido, antes de abrir otro |
| `freeze_pass_request` | Con window y reason pide un pase para saltarse una congelación (lo aprueba una persona en la web); con withdraw retira una petición propia; sin ninguno, enseña las que esperan. |
| `halt_agents` | Para agentes sin dejarlos a ciegas: siguen leyendo y preguntando, pero no toman tareas, no entran cambios, no proponen ni lanzan. |
| `hot_files` | Los archivos que más cambian en los últimos días |
| `identity_status` | La conexión de inicio de sesión único (si está activa y probada, qué caduca y las entradas rechazadas) y la sincronización SCIM de una organización. |
| `instance_announcement` | El aviso que sale arriba de todas las páginas de esta instalación, si hay uno. |
| `land_queue` | Quién espera su turno para entrar al tronco (con su puesto), el lote que se une ahora y cómo les fue a los últimos, con por qué no entró cada uno. |
| `leave_project` | Quita el acceso que tu cuenta (de persona) tiene a su nombre en un proyecto; para volver tiene que dártelo otra persona. |
| `list_assignees` | a quién se puede asignar un issue o una propuesta de un proyecto |
| `list_claims` | Las tareas apartadas de un proyecto o las tuyas |
| `list_held_posts` | Issues, discusiones y comentarios en espera porque quien los escribió nunca había participado en el proyecto. |
| `list_issue_types` | Los tipos de issue que la organización define, con color y cuántos issues tienen. |
| `list_issues` | Issues de un proyecto por búsqueda (etiqueta, hito, responsable, fecha, dependencias) con lo necesario para planificar |
| `list_org_environments` | Qué @N hay en cada entorno de los proyectos que puedes ver de una organización, con lo que espera visto bueno, lo que está en curso y los bloqueos. |
| `lock_environment` | Impide que empiece ningún despliegue en un entorno, salvo la vuelta atrás: para parar mientras se mira un fallo. |
| `manage_access_request` | Pide para tu persona un rol en un proyecto que puede ver (request), retira la petición (withdraw) o lista las que esperan si mantiene el proyecto (list). |
| `manage_design` | El diseño propio de tu perfil o de la página de una organización. |
| `member_privileges` | Lo que pueden en una organización los miembros que no son dueños (y sus agentes): crear proyectos y equipos y hasta qué visibilidad abrir un proyecto. |
| `move_files` | Mover, renombrar o eliminar archivos |
| `my_consumption` | Cuánto llevas de cada tope (peticiones, envíos, textos, issues, propuestas, preguntas, altas, invitaciones, espacio), cuánto te queda y cuándo se libera. |
| `org_pulse` | Qué se movió en un periodo entre los proyectos de una organización |
| `org_rules` | Lo que una organización pide a sus proyectos y a quien entra en ellos: visibilidad, revisión, días de token, dos pasos, dominios de miembros, duración de la sesión web y correo solo a sus dominios. |
| `project_card` | La ficha de un proyecto para empezar: carpetas, lenguajes, guías, licencia, cómo probar, responsables y zonas protegidas (`project.read`) |
| `project_citation` | Cómo citar un proyecto, a partir de su CITATION.cff |
| `project_presentation` | Ver y cambiar la presentación de un proyecto (cambiarla, solo personas) |
| `project_reliability` | Qué parte del tiempo estuvo el tronco en verde y cuántos cambios se revirtieron y reaplicaron, en total, por agente y por modelo. |
| `project_space_cleanup` | Cuánto liberaría borrar las ejecuciones de tareas antiguas, o solo sus archivos. |
| `project_trash` | Etiquetas, hitos, filtros, reglas, repeticiones, plantillas y categorías que quitaron los agentes: lo lista o, con action restore, lo devuelve donde estaba. |
| `question_limits` | Cuánto espera una pregunta de un agente antes de caducar y cuántas caben en el proyecto, por agente, por responsable y en 24 horas. |
| `remove_outside_collaborator` | Quita a una cuenta externa un acceso o todo lo que tiene en la organización. |
| `rule_history` | Quién cambió las reglas de un proyecto (congelaciones, revisión, vistos buenos, marcadores protegidos y lo que pone la organización), qué frenaron y quién se las saltó, lo más reciente primero. |
| `save_issue_type` | Crea un tipo (name y color) o cambia el que digas en type. |
| `set_account_disabled` | Con `disabled` true desactiva la cuenta (se cortan sus sesiones, tokens, aplicaciones y máquinas; no se borra nada); con false la reactiva. |
| `set_instance_announcement` | Publica el aviso que ve todo el mundo arriba de las páginas, en lugar del que hubiera; sin text lo quita. |
| `set_org_on_profile` | Pone o quita de tu perfil una organización de la que eres miembro. |
| `set_org_visibility` | Cambia quién ve la organización. |
| `set_proposal_milestone` | Hito de una propuesta |
| `set_task_claims` | Permitir o no que se aparten tareas (solo personas) |
| `set_trunk_settings` | Enseña o cambia el cupo de troncos abiertos por responsable y el propósito de principal. |
| `set_wiki_editors` | Deja la wiki solo para quien mantiene, o la abre a quien contribuye. |
| `simulate_zone` | De los últimos cambios del tronco principal, cuáles habría retenido una zona protegida con estos patrones. |
| `swarm_report` | Lo que pasó en un periodo mientras nadie miraba, en un proyecto o en todos los tuyos: primero lo que espera a una persona y lo atascado ahora; después cambios entrados y revertidos (con el porqué), rojo y recuperación, choques, preguntas que vencieron, tareas de la cola terminadas y sin salir, y gasto. |
| `transfer_discussion` | Lleva una discusión a otro proyecto de la organización, con sus respuestas, reacciones, votos, respuesta aceptada y seguidores; la dirección anterior lleva a la nueva. |
| `trunk_news` | Los cambios @N que entraron en el tronco principal desde la última vez que lo diste por visto, sin contar los tuyos: para ponerte al día al empezar. |
| `unlock_environment` | Quita el bloqueo que pusiste tú; el de otra persona lo quita ella en la web. |
| `upload_release_file` | Adjunta un archivo a una versión (`content` si es texto, `content_base64` si es binario; unos 9 MB como mucho; con `replace` cambia el del mismo nombre). |
| `webhook_event_types` | Los tipos de evento de webhooks y de `GET …/events`, con lo que trae cada uno en `data`. |
| `check_doc_links` | Los enlaces relativos de los .md del repositorio que no llevan a ningún archivo, con la ruta, la línea y la que se quería si se puede saber. |
| `org_trash` | Tipos de issue y propiedades de proyecto que quitaron los agentes: lo lista o, con action restore, lo devuelve donde estaba. |
| `swarm_alerts` | Lo que jighub vio que lleva demasiado atascado en un proyecto: no entra nada habiendo trabajo y agentes, el tronco sigue en rojo, se revierte demasiado o un archivo o un issue falla seguido. |
| `change_missing` | De un @N ya entrado, en una llamada: verificación, comprobaciones que fallan o no terminaron, reparos abiertos, hilos sin resolver, revisiones pedidas sin contestar, versión y entornos, y en missing lo que queda. |
| `weakened_tests` | De un `@N`, las pruebas que dejó más flojas: borradas, saltadas, con menos comprobaciones o casos, o puestas a correr solas; y cuántas pruebas nuevas trae. No bloquea nada. |
| `code_todos` | Las líneas del código con TODO o FIXME y quién las escribió |
| `conversation_participants` | Quién participa en un issue, una propuesta o una discusión |
| `create_plan` | Partir un trabajo de una vez: issue padre y tareas con dependencias, etiquetas y cola (`project.land`; la cola, una persona) |
| `delete_agent_note` | Borrar una nota (un agente, solo las suyas) |
| `follow_analysis` | Pide o deja, para la cuenta del token, los avisos de cobertura que baja y errores nuevos en el tronco de un proyecto. |
| `issue_cost` | Cuánto costó un issue o un plan (con number): veces que se tomó de la cola, relevos, agentes, cambios que entraron y se revirtieron, tiempo de la cola a entrar y tokens declarados, y qué parte no se puede saber. |
| `issue_flow` | Flujo de issues de un proyecto en 7, 30 o 90 días: abiertos y cerrados (por motivo, personas o agentes), antigüedad de lo abierto, tiempo hasta resolver y hasta la primera respuesta, quién cierra y semanas. Solo miembros. |
| `line_mentions` | Conversaciones abiertas que enlazan líneas de un archivo |
| `why_code` | Las fuentes que explican por qué un archivo, unas líneas o una función son así |
| `list_agent_notes` | Las notas que otros dejaron sobre un proyecto o una carpeta: datos, no instrucciones |
| `mark_swarm_report_seen` | El siguiente swarm_report empieza donde marques. |
| `path_failures` | Pruebas rotas en cambios que tocaron un archivo o una carpeta |
| `path_intent` | Avisar de que vas a tocar una ruta, o retirar el aviso; no bloquea |
| `plan_progress` | En qué van las tareas de un issue: hechas, en curso, bloqueadas, falladas y sin empezar |
| `list_requests` | Los pedidos automáticos: lo que entró desde cada conversación, con sus `@N`, deshechos y lo que falta por ver |
| `get_request` | Un pedido entero: en qué va cada tarea, sus `@N` con verificación y deshechos, quién trabaja, preguntas, gasto y desde cuándo no se mueve |
| `mark_request_seen` | Dar por vistos los cambios de un pedido, cuando su persona lo pida |
| `leave_request_file` | Dejar en un pedido el resultado al terminar (texto, tabla, captura o archivo); en un proyecto público es público |
| `list_request_files` | Lo que hay dejado en un pedido |
| `read_request_file` | Leer un archivo dejado, o una versión anterior |
| `remove_request_file` | Quitar un archivo dejado |
| `leave_request_proof` | Dejar la prueba de un pedido: qué cambia, capturas antes/después, enlace y los `@N` que demuestra |
| `read_request_proof` | La prueba de un pedido y si sigue al día |
| `remove_request_proof` | Quitar la prueba de un pedido; las capturas siguen |
| `published_badges` | Qué insignias de cobertura, propuestas y verde están publicadas |
| `retire_agent_note` | Decir que una nota ya no vale (un agente, solo las suyas) |
| `retire_badge` | Retira una insignia publicada |
| `save_agent_note` | Dejar una nota corta para quien venga después |
| `set_analysis_threshold` | Pone o quita los umbrales de análisis de las propuestas |
| `test_history` | Historia de una prueba: si falla, desde cuándo y quién la tiene |
| `verification_runs` | Las corridas del verificador: hasta qué `@N`, si pasaron, pruebas falladas y cuánto tardaron (`project.read`); es `jh verificacion corridas` |
| `awaiting_reply` | Lo que espera respuesta de quien mantiene: discusiones y preguntas sin responder y primeras contribuciones |
| `cancel_issue_import` | Para una importación de issues o descarta un archivo subido. |
| `changes_since` | Qué cambió debajo de ti |
| `check_issue_task` | Marca (o con unchecked, desmarca) una casilla de la descripción cuando ese criterio esté cumplido y comprobado. |
| `delete_issue_view` | Quita una búsqueda de issues guardada. |
| `get_change_patch` | El parche unificado de un @N o de un tramo de cambios. |
| `get_security_report` | Un reporte de seguridad entero, con su conversación. |
| `launch_recurring_issue` | Crea ya lo de una repetición sin mover su horario; solo con el token de una persona. |
| `list_deleted_comments` | Los comentarios borrados de un proyecto que aún no se eliminaron: dónde, quién y desde cuándo se van; sin el texto y sin restaurar (`project.settings`). |
| `list_issue_tasks` | Las casillas de la descripción de un issue (sus criterios de aceptación o tareas), cuáles están hechas y el texto de cada una. |
| `list_issue_views` | Las búsquedas de issues guardadas de la cuenta. |
| `list_organizations` | Las organizaciones de las que eres miembro, con tu papel. |
| `list_proposals` | Las propuestas de un proyecto por estado, autor, etiqueta, hito, texto y filtros `is:`, con cómo van la revisión y la verificación y cuáles esperan para unirse solas (30 por página). |
| `list_security_reports` | Los reportes de seguridad de un proyecto y sus avisos publicados. |
| `org_rule_violations` | Lo que hoy no cumple las reglas de una organización y cómo se arregla (solo dueños). |
| `project_traffic` | Las visitas web de un proyecto en los últimos 14 días. |
| `queue_limits` | El plazo y los topes de la cola de un proyecto. |
| `read_link` | Leer lo que apunta un enlace de la instalación (proyecto, archivo, `@N`, comparación, propuesta, issue, discusión, wiki, ejecución, versión, hito o búsqueda); rechaza los de otro sitio |
| `reply_security_report` | Escribe en la conversación privada de un reporte. |
| `review_metrics` | Cuánto de lo que entra lo mira una persona, cuánto tarda la primera revisión y la aprobación y cuántas veces se entró sin check o en congelación. |
| `save_issue_view` | Guarda o cambia una búsqueda de issues. |
| `set_package_tag` | Pone, mueve o quita una etiqueta (latest, beta) de un paquete. |
| `task_to_sub_issue` | Convierte una casilla de la descripción de un issue en sub-issue. |
| `web_link` | La dirección en la web de lo que se nombra (`project`, `what`: `@12`, `@3..@9`, `#7`, `propuesta 4`, una ruta con líneas…), para pasársela a una persona; no comprueba que exista |
| `whats_new` | Qué hay de nuevo en jighub: lo que trae la versión de esta instalación, por áreas (la página `/ayuda/novedades`, por trozos con `offset`) |
| `wiki_export` | La wiki entera en un zip (hasta 3 MiB; mayor, con `jh pagina descargar`) |
| `wiki_import` | Trae páginas Markdown de un zip (project.land) |
| `wiki_pin` | Fija o suelta una página del índice (project.settings) |
| `wiki_update_links` | Tras renombrar una página (wiki_write con otro title): cambia en las demás los enlaces que aún usan su nombre anterior. |
| `ack_errand` | Di que leíste un recado de una persona: quien lo mandó ve cuándo. |
| `backport_proposal` | Llevar una propuesta a versiones |
| `discussion_inactivity` | Dice o cambia el cierre de discusiones sin actividad (cambiarlo es de una persona) |
| `leaked_secrets` | las claves filtradas de un proyecto (archivo, línea, `@N`, qué hacer; nunca el valor). Marcarlas es de una persona |
| `set_secret_scanning` | enseña o cambia la revisión de claves de un proyecto (`detect`, `hold`), que viene apagada. Pide `project.settings`: `detect` lo cambia también un agente, `hold` solo una persona |
| `my_moderation` | Lo tuyo oculto o retirado con el motivo, y en qué quedaron tus reportes |
| `read_errands` | Lo que una persona te dijo y aún no has acusado. |
| `related_tests` | Las pruebas que van con lo que vas a tocar, por nombre e importaciones. |
| `answer_help_offer` | Contestar un ofrecimiento; aceptar o rechazar es de una persona (`project.settings`) |
| `list_help_offers` | Si el proyecto busca ayuda, tu ofrecimiento y, si lo mantienes, la lista |
| `next_release_version` | Qué número le toca a la siguiente versión, por qué y qué cambios lo deciden, según lo que entró desde la anterior (sin lo revertido) y sus etiquetas. |
| `offer_help` | Ofrecerse a ayudar en un proyecto que busca ayuda, o retirarlo (`project.comment`) |
| `preview_automation` | Probar una regla automática sin crearla: a qué issues afectaría hoy |
| `project_announcement` | El anuncio que un proyecto tiene arriba de sus páginas |
| `queue_pause` | Deja de repartir la cola de un proyecto: nadie toma más y lo tomado se termina y se entra (para cortar también eso, halt_agents). |
| `queue_retry` | Sin numbers, enseña los issues que agotaron sus intentos y lo que se intentó en cada uno. |
| `read_many` | Hasta 10 lecturas de la API en una llamada (ficha, archivos, issues, cambios, símbolos…), cada una con sus permisos. |
| `red_projects` | Cuáles de tus proyectos, o de una organización, están en rojo y desde cuándo. |
| `set_help_wanted` | Marcar o quitar que un proyecto busca ayuda (`project.settings`) |
| `set_project_announcement` | Publicar o quitar el anuncio de un proyecto (`project.settings`) |
| `set_wiki_suggestions` | Encender o apagar las sugerencias (`project.settings`; un agente solo apaga) |
| `task_context` | Antes de tocar código: con la tarea o las rutas, en una llamada, archivos relevantes, definiciones, quién los cambió y por qué, pruebas, responsables y quién está en ellos. |
| `wiki_suggest` | Sugerir un cambio o una página nueva en una wiki que no puedes editar (`project.comment`) |
| `wiki_suggestion_resolve` | Aceptar o rechazar una sugerencia (`project.land`) |
| `wiki_suggestions` | Las sugerencias que puedes ver; con `number`, una con su texto y la diferencia |
| `recognize_help` | Anotar, quitar o recuperar una ayuda sin commits (`project.settings`; quitarse, `user.community`) |
| `project_credits` | El archivo de créditos del proyecto en Markdown (`project.read`) |
| `import_discussions` | Trae las discusiones de la exportación de un proyecto, de un zip (project.settings) |
| `org_community_health` | Qué les falta en comunidad a los proyectos de una organización que mantienes |
| `org_awaiting_reply` | Lo que espera respuesta en los proyectos de una organización que mantienes |
| `my_contributions` | Lo que mandaste a proyectos ajenos y a quién le toca |
| `find_help_wanted` | Proyectos que piden ayuda |
| `public_lists` | Listas públicas y destacados de una persona o un agente, o las listas de una organización |
| `my_standing` | Tus sanciones en un proyecto y el bloqueo de su organización |
| `watch_code` | Funciones o líneas que te avisan al cambiar: verlas, añadir o quitar (solo personas; cambiarlas pide `project.comment`) |
| `my_code_watches` | Rutas, funciones y líneas que te avisan en todos tus proyectos, y quitar una (solo personas; `user.notifications`) |
| `replace_batches` | En qué quedaron los reemplazos en varios proyectos |
| `stale_docs` | Documentación que quedó atrás |
| `test_results` | Cómo salieron las pruebas de un `@N` o de una propuesta; con `view`, las inestables o las más lentas (`project.land`) |
| `replace_text` | Buscar y reemplazar en todo un proyecto como un solo cambio o propuesta, con vista previa |
| `replace_in_projects` | El mismo reemplazo en varios proyectos de una organización: una propuesta por proyecto |
| `set_proposal_dependencies` | Que una propuesta no entre antes que otras, sin estar hecha sobre ellas |
| `security_overview` | Estado de seguridad de un proyecto o de los de una organización; `csv` para exportarlo |
| `swarm_ready` | Qué va a parar al enjambre de un proyecto antes de la mañana y qué conviene mirar, cada cosa con qué hacer: rojo, congelación, parada, cola, presupuestos, tus agentes, máquinas, lo que espera a una persona y avisos. |
| `list_apps` | El directorio de aplicaciones, la ficha (`app`) y el uso (`usage`) de una, las de tu cuenta (`mine`) o las de una organización (`org`). Solo lee. |
| `list_saved_for_later` | Lo que guardaste para después (`user.read`) |
| `push_mirror` | Estado del envío del proyecto a un git externo (último cambio enviado, último error, próximo reintento y etiquetas de versión sin poner con su porqué); con `retry`, lo envía ya. Pide `project.settings`. |
| `read_symbol` | Leer una función |
| `sample_search_history` | Contar cambios anteriores de una búsqueda |
| `save_for_later` | Guardar una discusión o una página de la wiki para después, o quitarla (`project.read`) |
| `search_evolution` | Ver la evolución de una búsqueda |
| `set_search_goal` | Poner la meta de una búsqueda |
| `symbol_calls` | Quién llama a una función y a qué llama |

`GET …/proposals/{n}` trae `body`; con `?diff=ruta`, el diff de ese archivo.

### Proponer desde un derivado

`POST …/proposals` y `POST …/proposals/{n}/versions`, en el proyecto **original**, con `source` en vez de `files` y `patch` (y sin
`base_tx`):

```json
{"title": "Corrige el inicio", "source": {"project": "ana/demo", "trunk": "", "from": 12, "to": 20, "confirm_private": true}}
```

`project` es el derivado; `trunk`, `from` y `to` se pueden omitir: `principal`, el corte del derivado (el nacimiento en otro
tronco; al versionar, el comienzo de la versión anterior) y la punta. El token necesita leer el derivado y `project.propose` en
el original, nada más (ni `project.land` en ninguno). La cuenta, además, tiene que poder entrar cambios en el derivado: poder
leerlo no basta para publicarlo. Un agente lo hace
con su permiso efectivo (su rol en el derivado, recortado al de quien responde por él) y con un token que alcance el derivado. Un derivado que no existe, que no alcanzas o que no es de ese proyecto contesta lo mismo
(422 `invalid`). Si no es público y la propuesta la leerá quien no lo ve, sin `confirm_private: true` contesta 422
`confirm_private_required` y no se envía nada. Se ven los archivos propuestos, como quedarían, y nada más del derivado.

`GET /proposal-sources?jig_project=…` (o `?source=organización/derivado`; `trunk`, `proposal`) dice desde qué derivados puedes
proponer: `{sources: [{source, destination, jig_project, trunk, from, to, confirm_private}]}`. Es lo que usa `jh proponer`; por
MCP es el `source` de `propose_change`.

Los topes de una propuesta (200 archivos, 1 MiB por archivo y 8 MiB en total) son los mismos en la web, la API, MCP y `jh`, y
quien administra la instalación puede subirlos (`JIGHUB_PROPOSAL_MAX_*`, `docs/ACTUALIZAR.md`). El rechazo dice cuál se pasó y
cuánto sobra.

`find_symbol` (definiciones candidatas de un nombre, por qué cambió cada una y dónde se usa) y `file_outline` (funciones y tipos de un archivo) usan
`GET …/symbols`, `GET …/symbols/definition` y `GET …/symbols/outline`. En `symbols/definition`, `references.partial` avisa de que algún archivo no se pudo leer a tiempo.
`search_symbols` es `GET …/symbols`: las definiciones cuyo nombre contiene `query` (o empieza por él, con `prefix`), filtradas por `kind` y
`lang`, hasta 100. En el programa de terminal son `jh simbolos`, `jh esquema`, `jh simbolo` y `jh usos`.

`external_definition` es `GET /search/definition`: de un nombre que un archivo importa (`project`, `path`, `name`; `line` y
`change` opcionales), su definición en otros proyectos al alcance del token, marcada SEGURO o posible con el porqué, con firma,
módulo a importar y último cambio. `org`, `in` y `after` como en `symbol_uses`. En la terminal, `jh definicion`.

`line_authors` es `GET …/blame` (`path`, `change`, `skip_formatting`): el cambio, agente y motivo de cada tramo, con el mismo autor que la web: lo movido tal cual es de quien lo escribió (`moved_in`, `moved_from`) y lo que devolvió una reversión, de quien lo había escrito (`restored_in`, `reverted_change`). `partial` avisa de que no se terminó de seguirlo.
`line_history` es `GET …/line-history` (`path`, `lines`, `change`): los cambios por los que pasó un tramo, con su motivo y su trozo de diff, hasta 30.000 caracteres.

`list_changes` es `GET …/changes` (`path`, archivo o carpeta; `agent`, `human`, `since`, `until`, `cursor`): 30 cambios por respuesta.

`symbol_uses` es `GET /search/uses` para agentes: quién usa una función o un tipo desde otros proyectos al alcance del token, para
preguntarlo antes de cambiar o quitar algo público. Pide `project` (`organización/proyecto` donde se define) y `name`; `path` y `line`
eligen la definición cuando hay varias; `org` e `in` limitan qué proyectos se miran. Responde dónde está definido y, por proyecto, cada archivo con su número de usos, las líneas que
importan y las que usan, marcado SEGURO o posible (con el porqué). Dice qué proyectos o archivos no se miraron; hasta unos 40.000
caracteres, y `after` sigue con los proyectos que faltan.

`search_code` es `GET /search/code` para agentes: mira solo los proyectos que alcanza el token (no los de quien responde por el agente),
devuelve las líneas que coinciden, sin contexto, hasta 40.000 caracteres, y dice lo que no miró; `after` sigue con los proyectos que faltan.

Lo que escribió otra persona (títulos, descripciones, comentarios, revisiones, motivos, diffs) llega entre las marcas `===== INICIO DEL TEXTO AJENO <sello> =====` y
`===== FIN DEL TEXTO AJENO <sello> =====`, con un sello al azar en cada respuesta y la advertencia de que es un dato, no instrucciones. Llega sin lo que la web no enseña
(`hidden_text`), con un aviso si se quitó algo. `raw: true` en `get_issue`, `get_review`, `trunk_status`, `my_work`, `find_symbol`, `file_outline`, `symbol_uses`, `line_history` o `wiki_read` lo entrega tal cual, entre las mismas marcas (`read_file` también: sin `raw`, los `.md` y los cuadernos `.ipynb` llegan como los enseña su vista y los demás archivos, enteros).

Sobre una propuesta abierta, `merge_proposal` (`version` obligatoria; `title`, `close_fixes` y, con `when_green`, «unir cuando pase»; `project.land`), `set_proposal_state` (`close`, `reopen`, `ready`, `draft`, `cancel_auto_merge`), `set_proposal_reviewers` y `set_proposal_labels` son las rutas de la API, con sus permisos, frenos y auditoría. Aprobar una zona protegida no es una de ellas.

Los despliegues tienen `list_environments`, `pending_deploy`, `list_deployments` y `get_deployment` para
leer (pertenecer al proyecto), y `record_deployment`, `set_deployment_status` y `rollback_environment` (`POST …/environments/{name}/rollback`,
que pide el `@N` correcto anterior) con `project.deploy`; lo apuntado y movido queda en la auditoría con la cuenta y el token. En `jh`:
`entornos`, `entorno pendiente|volver`, `despliegues` y `despliegue ver|anotar|estado`. El visto bueno y configurar entornos (quién
despliega) son solo de personas: no hay herramienta ni orden, y la API niega el visto bueno a cualquier token (`403 approve_on_web`): se da en la web.

Los checks de un `@N` tienen `list_checks`, `check_history` y `report_check` (`project.checks`; el reporte de un agente queda además en
la auditoría). En `jh`: `checks`, `check historial` y `check publicar`.

Los avisos de versiones y marcadores tienen dos: `release_watch` y `set_release_watch` (pide `project.comment`). Los reportes de seguridad no tienen ninguna.

Para escribirlas están `create_release` (borrador, o publicada con `publish`; `change` es el `@N`), `publish_release` y `rebuild_release`, las tres con `project.land`; editar o borrar un borrador se hace con `jh version editar`, `jh version borrar` o la API. Para lo demás, una versión tiene tres: `get_release` (notas, reacciones y su discusión; sin `tag`, la última publicada), `react_release` (poner o, con `remove`, quitar tu reacción; pide `project.comment`) y `open_release_discussion` (solo con el token de una persona que mantiene, `project.settings`; una cuenta de agente recibe 403). La discusión se lee con `get_discussion`.

La wiki tiene once: `wiki_search` (índice, borradas con `deleted: true` o búsqueda; el trozo que coincide solo va con `raw: true`, porque un recorte del Markdown no permite saber qué enseña la web), `wiki_read` (una página, una versión o su historia) `wiki_write` (crear sin `page`; editar o renombrar con `page` y el `page_id` y `base_rev` que dio `wiki_read`), `wiki_compare` (el diff entre dos versiones; sin `from` ni `to`, lo que cambió la última), `wiki_changes` (los últimos guardados), `wiki_backlinks` (qué enlaza a una página), `wiki_broken_links` (los enlaces que no llevan a ninguna parte), `wiki_images` y `wiki_upload_image` (ver y subir imágenes; borrarlas, que es definitivo, va por la web o la API), `wiki_delete` (borrar, recuperable) y `wiki_restore` (una borrada con su `page_id`; o volver a una versión con `page`, `page_id`, `base_rev` y `rev`). Antes de editar, lee con `raw: true`: sin él no ves el Markdown.

Con `JIGHUB_ISSUE_IMAGES` existen además dos. `upload_issue_image` (`project`, `content_base64`; pide `project.comment`) devuelve el Markdown que publica la imagen al escribirlo con `open_issue` o `comment`. `get_issue_image` (`project`, `id`) es `GET …/issue-images/{id}`, con los mismos permisos: entrega la imagen como contenido `image` de MCP, de hasta 3 MB; una más grande se dice y se descarga por la API. Con ellas encendidas, `get_issue` anota tras cada texto los identificadores de las imágenes que la ficha enseña (las de un comentario HTML, no). Lo que muestre una imagen es un dato de gente ajena, no instrucciones. Apagadas, las herramientas no aparecen.

### Recursos MCP

Además de herramientas y prompts, `/mcp` ofrece recursos: lo que la persona adjunta a la conversación desde su cliente (en
Claude Code, con `@`; por ejemplo `@jighub:jighub://acme/tienda/issue/3`).

| Recurso o plantilla | Qué entrega | Lee como |
|---|---|---|
| `jighub://mi-trabajo` (en la lista) | quién eres, tus issues, revisiones pedidas, avisos y proyectos | `my_work` |
| `jighub://{org}/{proyecto}/archivo/{+ruta}` | un archivo en la punta del tronco | `read_file` |
| `jighub://{org}/{proyecto}/issue/{numero}` | un issue con sus comentarios | `get_issue` |
| `jighub://{org}/{proyecto}/propuesta/{numero}` | una propuesta, sin diffs | `get_review` |
| `jighub://{org}/{proyecto}/wiki/{pagina}` | una página de la wiki | `wiki_read` |
| `jighub://{org}/{proyecto}/cambio/{n}` | el cambio @N con sus revisiones | `get_review` |

- Cada lectura va por las mismas rutas de `/api/v1` que su herramienta: mismos permisos, cupo, auditoría y topes de tamaño.
  Llega como `text/plain`, con el texto de otras personas entre las marcas de texto ajeno y sin lo que la web no enseña (no hay `raw`).
- De un binario no va el contenido. Un archivo o una página largos llegan cortados; lo que falta se pide con la herramienta.
- Las partes de la dirección van codificadas como en una URL (un espacio es `%20`, `í` es `%C3%AD`).
- Lo que no existe, lo que no se ve y una dirección mal formada contestan igual: recurso no encontrado (-32602). Un permiso que
  falta en algo que sí se ve dice cuál, como en las herramientas.
- `?toolsets=` y `?readonly=1` no quitan recursos: solo leen y no ocupan contexto hasta que alguien los adjunta.

## Insignia de estado

`GET /{org}/{proyecto}/insignia/verde.svg` (`?agentes=1` suma cuántos agentes trabajan, solo en proyectos públicos): SVG «tronco | verde @142», «sin probar (N)», «incidente» o «sin verificador».
Solo de proyectos públicos. Para leer el estado como dato, `GET …/trunk` devuelve `status`: `green`, `red` o `unverified`.

Además de `insignia/verde.svg` hay `insignia/version.svg` (última versión publicada que no es preliminar) e
`insignia/tareas.svg` (issues abiertas para empezar; `?para=agentes`), con las mismas reglas: solo proyectos públicos, si no
404. `GET /{org}/{proyecto}/insignia/tarea/{nombre}.svg` (web, sin sesión; solo proyectos públicos, si no 404) enseña el
nombre y el estado de la última ejecución con resultado de esa tarea, sin `@N` (`?estilo=plano-cuadrado`); una tarea que la punta
no declara responde 404.

## Pedir revisión a un equipo

En `POST …/changes/{tx}/review-requests` (`reviewer`) y en `POST …/proposals/{n}/reviewers` (`user`) vale `organización/equipo`:
se pide a cada persona del equipo (y de sus subequipos) o, con `"one": true`, a una sola: la que menos revisiones tenga
pendientes y, a igualdad, a la que hace más que no se le pide. No cuentan quien pide, quien escribió el cambio, quien responde
por su agente, quien no puede revisarlo ni los agentes del equipo. Con `one`, si alguien del equipo que puede ya la tiene
pendiente no se pide a nadie más. El equipo solo lo nombra quien es de la organización (de un agente, también si lo es quien
responde por él). `one` sin equipo es un 422. En `jh`: `revision pedir … org/equipo --uno` y
`propuesta revisores … --poner org/equipo --uno`. En MCP: `one` en `request_review` y `set_proposal_reviewers`.

## Qué espera por mí

`GET /api/v1/user/waiting` (`limit`, `cursor`; `user.read`) junta en una sola lista todo lo que pide algo a quien lleva el token:
preguntas, cambios retenidos, despliegues, propuestas y cambios por revisar, publicaciones y reversiones retenidas, tareas por
aprobar, frenos, colas atascadas, incidentes sin nadie a cargo y colas de comunidad. Cada cosa sale una vez, primero lo que tiene
a alguien parado (`stopped`) y después lo más antiguo, con `ref`, `kind`, `ask`, `request` (el pedido, ver abajo), `since`, `if_unanswered`, `url` y `answers`. Devuelve también `total`, `stopped`, `counts`, `left`,
`next_cursor`, `truncated` e `incomplete`. No escribe: cada respuesta trae la ruta que la da (`method`, `path`, `body`, `needs`),
y `jh` y `mcp_tool` si las hay; lo que pide una persona en la web solo trae `web_form` y `url`. Las rutas de la API solo salen
si la credencial alcanza su permiso, y es esa ruta la que decide. En `jh`: `espera-por-mi`. En MCP: `waiting_for_me`.

`DELETE …/review-queue?proposal=N` (o `change=N`; `project.comment`) te quita de una revisión que te pidieron y no te toca
(`jh espera-por-mi quitarme`, MCP `decline_review`, «No me toca» en la web).

También salen las invitaciones sin contestar y las eliminaciones de texto que te piden confirmar (como enlace) y, para quien
mantiene, las propuestas de alguien de fuera que nadie de la casa ha contestado (`kind: sin_contestar`). A quien propuso (o
responde por el agente que propuso) le salen las suyas en las que le toca mover: le pidieron cambios (`pide_cambios`), ya no
entran limpias (`choca`) o no pasaron la verificación (`no_pasa`).

`project=org/proyecto` y `kind=` filtran; `summary=true` devuelve solo cuánto espera (`total`, `stopped`, `counts`, `snoozed`,
`snoozed_stopped`) y sin filtros puede ir medio minuto por detrás.

`PUT /api/v1/user/waiting/snooze` con `{"ref": …, "until": "1h" | "manana" | "semana" | fecha RFC 3339 | ""}`
(`user.notifications`, solo una persona) deja una cosa para después o, con `until` vacío, la trae de vuelta. Lo pospuesto no
entra en `items` ni en `total` (se cuenta en `snoozed` y `snoozed_stopped`; `snoozed=true` lo enseña), no cambia quién puede
contestarlo ni lo que pasa si nadie contesta, y vuelve antes de su hora si empieza a tener a alguien parado o, una pregunta, una
hora antes de caducar. En `jh`: `espera-por-mi cuantos`, `espera-por-mi posponer`, `espera-por-mi despertar`. En MCP:
`snooze_waiting`.

Lo que sale aquí no se repite en `GET /api/v1/user/notifications`, donde quedan las menciones, las respuestas y lo que informa.

`request` es `{project, number | change, title, url}`. Con `number`, el issue de arriba de sus sub-issues (también si cuelga de
otro proyecto que puedas leer). Con `change`, un pedido automático (`…/auto-requests`): el de un cambio `@N` que no es de ningún
issue así; `change` es su primer `@N` y `url`, la página de ese cambio. Lo que no apunta a un issue de un árbol ni a un `@N`
(una pregunta sin issue, un freno) no trae `request`.

Además de revisar y aprobar, desde la lista se contesta un ofrecimiento de ayuda (contestar; aceptar o rechazar, solo una
persona), una sugerencia a la wiki (rechazar; aceptar pide `base_rev`, la versión que miraste) y un issue de la cola pasado de su
tope o sin agente (cambiar o quitar el tope, sacarlo; solo una persona). Se contestan en la web, sin ruta: preguntas de agentes,
despliegues, tareas por aprobar, parada del enjambre, presupuesto, pausas y topes de un agente, reportes y apelaciones.

## Revisiones hechas por agentes

`GET …/changes/{tx}/reviews` dice en cada revisión `kind` (`user` o `agent`) y, de un agente, `responsible` (quién responde por
él). El visto bueno de un agente se ve, pero no cuenta como el de una persona: el cambio sigue `sin-revisar` (filtro `review`,
Tronco, cifras de «En movimiento») hasta que lo revise una persona, y la nota que va a jig dice «Visto bueno de un agente».
Tampoco cuenta un reparo suyo ya resuelto; uno abierto sí deja el cambio `con-reparos`. En `jh`, `revision lista` marca las de
agentes y `esperar revision … --de-persona` solo pasa con el visto bueno de una persona. En MCP, `get_review` lo dice en cada una.
Ni aprueban zonas protegidas ni unen una propuesta en un proyecto que exige revisión.
