# Webhooks e integraciones

Código: `internal/webhooks` (servicio, entrega, formatos, puente de eventos), `internal/jobs/webhooks.go` (River), pantallas en `internal/web/webhooks_pages.go` y
`webhooks.templ`, API en `internal/api/webhooks.go`. Guía para quien recibe: `/api/#webhooks`.

¿El receptor solo escucha en tu máquina? No hace falta abrirle un puerto: recoge los mismos tipos de evento con un cursor (`docs/API.md`, «Recoger eventos desde tu máquina»).

## Alcance y permisos

- **Proyecto**: Ajustes → Webhooks, o `…/projects/{o}/{p}/webhooks` en la API. Pide `project.settings` (mantenedor; un token que lo lleve).
- **Organización**: Organización → Webhooks en la web (`org.settings`, dueño), o `…/orgs/{org}/webhooks` en la API con un token personal que lleve `org.webhooks` (dueño; sin recorte a proyectos). Recibe los eventos de todos los proyectos de la organización.
- Máximo 20 por proyecto y 20 por organización. Crear, cambiar, rotar el secreto y borrar quedan en la auditoría (`webhook.*`).

## Filtro por etiqueta

Un webhook puede llevar `labels` (hasta 10 nombres de etiquetas del proyecto, de 1 a 50 caracteres, sin comillas ni comas; en la web, el campo «Etiquetas (opcional, separadas por comas)»). Vacío (lo normal) no filtra.
Con nombres, el webhook solo recibe los eventos cuyo **sujeto lleva al menos una de esas etiquetas** (sin distinguir mayúsculas; las heredadas de la organización cuentan).

- Aplica a los eventos con sujeto etiquetable: `land.created` y `check.reported` (etiquetas del cambio `@N`), `issue.*`, `comment.created` (etiquetas del objeto comentado) y `proposal.*`. El resto (`verify.*`, `incident.*`, `revert`, `review.concern`, `approval.pending`, `release.published`, `deployment`, `ping`) no tiene sujeto etiquetable: llega siempre.
- Las etiquetas del sujeto se miran **al emitir**: lo que se etiquetó después no cambia lo ya entregado. `issue.opened` sale tras abrir el issue, con sus etiquetas ya puestas si las trae.
- Si la consulta de etiquetas falla, el evento se entrega igual (un fallo no debe esconder un evento).
- Código: `Event.Labels` y `Event.LabelsUnknown` los rellena `Bridge.withLabels` con `labels.Service.ForSubjects`; `Service.emit` decide con `labelsMatch(filtro, etiquetas)`. Columna `webhooks.labels text[]`.
- Un webhook **por equipo** no existe a propósito: un equipo es de personas y los eventos son de proyectos, que ya cubren el alcance de proyecto y el de organización.

## Eventos

| Tipo | Origen | Cuándo |
|---|---|---|
| `land.created` | Hub (Watcher ← `folders`/`log` de jig) | Entra un `@N` de land (no la historia subida desde git, abajo) |
| `history.uploaded` | Hub (`internal/live/historia.go`) | Alguien subió historia con `jig git upload`: **uno por subida**. `data`: `from`, `to` (los `@N`), `url` |
| `verify.green`, `verify.red` | Watcher (`verify_status.last_run`) | Corrida nueva del verificador (solo si es de hace menos de 15 min: tras un reinicio no se repite la última) |
| `incident.opened`, `incident.closed` | Hub | Abre y cierra el incidente |
| `revert` | Hub | El servidor revirtió un cambio |
| `review.concern` | Hub | Nota de revisión con reparos |
| `approval.pending` | Hub | Un land espera aprobación de zona (si es de otro tronco, `data.trunk` lo dice y `data.id` es de ese tronco) |
| `issue.opened` | `issues.Service.OnOpen` | Issue nuevo (con etiquetas y asignados ya puestos) |
| `issue.closed`, `issue.reopened` | `conv.SetHook` (entrada de línea de tiempo) | |
| `comment.created` | `conv.SetHook` | Comentario nuevo en cualquier objeto con conversación (land, issue, propuesta, discusión) |
| `proposal.opened/updated/merged/closed/reopened` | `conv.SetHook` | Eventos de la línea de tiempo de la propuesta. Una que nació borrador da `proposal.opened` al marcarla lista por primera vez |
| `release.published` | `releases.Service.OnPublish` (`Bridge.ReleasePublished`) | Se publica una versión: al crearla ya publicada o al publicar un borrador (un borrador no emite). `data`: `name`, `title`, `tx`, `prerelease`, `url` |
| `check.reported` | `checks.Service.OnReport` (`Bridge.CheckReported`) | Una CI reportó o cambió un check sobre un `@N` (`POST …/changes/{tx}/checks`). `data`: `tx`, `name`, `state` (`pending`, `success`, `failure`, `error`), `summary`, `url` (el enlace de detalle de la CI; si no lo trajo, la página del cambio). En el chat va en rojo si `failure` o `error`. Un reporte idéntico al anterior no se emite. El check `jighub/analisis`, que solo ve quien tiene `project.land`, no lo emite |
| `deployment` | `deployments.Service.OnEvent` (`Bridge.DeploymentChanged`) | Se apunta un despliegue o cambia de estado. `data`: `id`, `environment`, `action` (`requested` espera visto bueno, `authorized` listo para aplicar, `status`, `rejected`), `state`, `tx`, `rollback`, `url`. No lleva la nota ni el enlace al registro. En «recoger eventos» solo lo ven los miembros. No cuenta para «Solo excepciones» ni para el filtro de etiquetas |
| `analysis.security` | `analysis.Service.OnAlert` (`Bridge.AnalysisAlert`) | Un informe SARIF trae resultados de seguridad críticos o altos de los que no se había avisado. `data`: `tx`, `count`, `critical`, `high`, `tool` (sin formato ni enlaces), `url`. **No lo incluye «Todos los eventos» (`*`)**: se marca aparte, y ponerlo, cambiar ese webhook o leer sus entregas por la API pide `project.land` además de `project.settings`. No pasa por «recoger eventos» ni por la actividad |
| `ping` | Botón «Enviar prueba» | No se elige: lo recibe cualquier webhook |

### Historia subida desde git

`jig git upload` a un proyecto de jighub entra un `@N` por confirmación. Se reconocen por la tarea `subida desde git` con SHA de origen (`jigd.Record.Uploaded`; un
token de red no puede declarar ese SHA) y el índice del tronco los guarda como `import`, con sus filas en `source_commits`, como la importación desde git.

- **Webhooks, avisos y «recoger eventos»**: un solo `history.uploaded` (aviso «historia»: a quien administra el proyecto y a quien pidió verlo todo) cuando la
  subida lleva un minuto sin crecer. Si tu CI construye con `land.created`, suscríbela también a `history.uploaded` y construye `to`.
- **No pasa**: `land.created`, resúmenes de tarea, `fixes`/`closes`, referencias `#N`, menciones, topes por agente, avisos de rutas seguidas, actividad,
  estadísticas, reputación, «en movimiento» ni las notas de versión generadas. Los autores se muestran como texto y no se enlazan a ninguna cuenta.
- **Sí pasa**: la revisión de claves recorre la historia (una clave vieja sigue filtrada; en esos cambios avisa solo a quien mantiene), el índice de código,
  las dependencias y el espejo saliente la incluyen, y las tareas `on: land` y `on: green` corren sobre la punta, no sobre cada `@N`.
- Una subida posterior de más confirmaciones se trata igual y deja su propio `history.uploaded`.

Si el comentario se borra, se oculta o se edita después de emitirse `comment.created`, los reintentos, los reenvíos y el historial de entregas van sin `body`. Lo que ya salió no se puede retirar.

Los nombres son estables (parte de la API pública). `webhooks.Types` los lista con su etiqueta y los campos de `data`.

**Cómo emitir un evento nuevo**: construye `webhooks.Event{Org, Project, Type, Actor, Data}` y llama `svc.Emit(ctx, ev)`. Nunca devuelve error ni bloquea: un webhook roto no tumba un land ni
un comentario. Añade el tipo a `webhooks.Types` (y a `Summarize` para el chat). Las versiones ya están conectadas: `internal/releases` llama a `OnPublish` y la web lo engancha al puente (`hookReleases` en `internal/web/webhooks.go`).

## Entrega

- `POST` con `Content-Type: application/json`, `User-Agent: jighub-webhooks/1` y las cabeceras `Jighub-Event`, `Jighub-Delivery`, `Jighub-Event-Id` (igual en un reenvío) y `Jighub-Signature`.
- **Firma**: `t=<segundos>,v1=<hex>`, `v1 = HMAC-SHA256(secreto, "<t>." + cuerpo)`. `webhooks.Sign` y `webhooks.Verify` son la referencia (tolerancia recomendada: 5 minutos).
- **Cifrada en la base** (`url_sealed`, misma clave maestra): no se guarda en claro. Sin esa clave no se recupera, ni desde un respaldo: `docs/diseno/WEBHOOKS-DIRECCION-CIFRADA.md`.
- **Secreto** `whsec_…`: se muestra una sola vez al crear o rotar; en la base va cifrado con AES-GCM y la clave maestra (`JIGHUB_SECRET_KEY`).
- **Cola**: cada entrega es una fila de `webhook_deliveries` y un trabajo de River (`deliver_webhook`). 6 intentos con espera `30 s × 4ⁿ` (30 s, 2 min, 8 min, 32 min, 2 h 8 min). Cada intento tiene tope de 10 s.
- **Turnos** (`internal/jobs/turnos.go`): las entregas van en su propia cola (`webhooks`, 16 a la vez), aparte del correo y los avisos. A la vez corren como mucho 6 entre todas las organizaciones que creó una persona, 3 por organización y 2 por webhook; las demás se aplazan sin gastar intentos (`river.JobSnooze`), escalonadas al ritmo al que se liberan turnos (5 min como mucho por aplazamiento), así que el orden de salida no está garantizado. Los topes son por proceso. Las de webhooks pausados se cierran sin turno y las de webhooks borrados desaparecen con ellos. El supervisor solo da esta cola por atascada si no se intentó nada de ella en 3 minutos. Las encoladas antes en la cola por defecto se procesan allí, 2 a la vez como mucho.
- **Éxito** es un `2xx`. Los `3xx` no se siguen (cuentan como fallo).
- **Pausa automática**: tras 5 entregas seguidas que agotan sus reintentos, o de inmediato con un `410`, el webhook queda `paused_at` con su motivo y no recibe nada. Reanudar (web o `PATCH {"active": true}`) reinicia la cuenta. Un éxito también la reinicia.
- **Historial** (30 días, se depura cada hora): estado, HTTP, tiempos, extracto de la respuesta (1 KiB), cuerpo enviado y cada intento. **Reenviar** crea una entrega nueva con el mismo evento, también si está pausado.
- **Cola llena**: con 500 entregas pendientes de un webhook o 1000 de una organización (de las últimas 24 h), lo que se emita queda en el historial como fallido («cola llena»), sin encolarse ni contar para la pausa, y se anota en el registro del servidor. Una prueba o un reenvío se rechazan (429) sin gastar cupo. Cuanto más pendiente tiene una organización, menor es la prioridad de lo nuevo (River), para que su atraso no vaya delante de los demás.
- **Errores**: el historial, la API y la prueba dicen un texto fijo por tipo de fallo (dirección, plazo, TLS, conexión, corte); el detalle queda en el registro del servidor. Un nombre que no existe y uno que apunta a una red interna se dicen igual.
- **Cupo manual**: cada webhook admite 10 pruebas y reenvíos, juntos, por minuto, y cada organización 30, desde la web o la API (429 `rate_limited` con `Retry-After`).
- **Seguridad del destino**: solo `https`, sin usuario ni contraseña, y la conexión se rechaza si resuelve a una IP privada, de bucle, local, multicast o CGNAT (se comprueba al conectar, no solo al guardar). Sin proxy. Para instalaciones internas: `JIGHUB_WEBHOOKS_ALLOW_PRIVATE=true` (en modo dev ya vale).

## Plantilla del cuerpo (formato `json`)

`body_template` (columna `webhooks.body_template`; en la web, «Plantilla del cuerpo») sustituye el cuerpo del evento por un JSON propio con marcadores `{{campo}}` o `{{campo|N}}`. Diseño y garantías: `docs/diseno/WEBHOOKS-PLANTILLA.md`; código: `internal/webhooks/template.go`. Los chats no la admiten (422).

- Campos: `webhooks.TemplateFields` (lista cerrada, todos del evento que ya recibe el webhook).
- Se valida al guardar; `POST …/webhooks/template-preview` (`body_template`, `event`) y «Vista previa» la rellenan con un evento inventado sin enviar.
- La firma va sobre el cuerpo final. El historial guarda el evento, no el cuerpo rellenado: reintentos y reenvíos usan la plantilla vigente.

## Slack y Discord

`format` = `slack` o `discord` envía un mensaje listo (mrkdwn con bloques, o un embed con color y marca de tiempo) en vez del evento. **Por defecto solo excepciones**:
`verify.red`, `incident.opened`, `incident.closed`, `revert`, `review.concern` y `approval.pending` (`webhooks.ExceptionTypes()`; en la web, «Solo excepciones»).
Se puede pasar a «Todos los eventos» o a una lista. El resumen de cada evento sale de `webhooks.Summarize`.

El texto que escribe la gente va escapado: no menciona a nadie (`<!channel>`, `@everyone`) ni convierte palabras en enlaces. El título solo enlaza a páginas de jighub; un enlace de fuera (el de una CI) se muestra entero. El formato `json` entrega el texto tal cual: quien lo publique en un chat tiene que escaparlo.

## Insignia SVG

`/{org}/{proyecto}/insignia/verde.svg` (`docs/COMUNIDAD-WEB.md`): «tronco | verde @142», «sin probar (N)», «incidente» o «sin verificador». Solo de proyectos públicos. El estado en palabras (`green`, `red`, `unverified`) también sale en la API: `GET …/trunk` y `…/swarm` (`api.StatusOf`).

## Telegram

`format` = `telegram` escribe con un bot en un chat: en lugar de `url` pide `token` y `chat_id`. El token se guarda cifrado y no se vuelve a mostrar; el mensaje es texto plano sin vista previa, y ante un 429 se espera lo que pida Telegram. Detalle: `docs/diseno/WEBHOOKS-TELEGRAM.md`.

## Probar en local

`JIGHUB_DEV=1` permite destinos `http://127.0.0.1:…`. Un receptor mínimo que verifique la firma basta con `webhooks.Verify`. Con un `jigd` de prueba (`--home`/`--work` temporales) cada `jig land` dispara `land.created`.

## Pendiente

- **Prueba de punta a punta escrita y sin correr**: `internal/web/webhooks_e2e_test.go` (`TestWebhooksDeIssuesComentariosPropuestasYVersionesDePuntaAPunta`). Crea un webhook desde Ajustes, apunta a un receptor `httptest` que verifica la firma con `webhooks.Verify` y dispara por los formularios reales de la web `issue.opened`, `comment.created` (en un land y en un issue), `issue.closed`, `issue.reopened`, `proposal.opened`, `proposal.merged`, `proposal.closed` y `release.published` (publicada al crear y borrador publicado después). Usa `WebhooksAllowPrivate` y `Webhooks().Inline = true`; para unir una propuesta se añadieron `start`, `land` y `release` al jigd de juguete de `internal/web/web_test.go`. Falta correrla (la corrida nocturna) y ajustar lo que salga.
- Entrega «at-least-once»: el receptor debe deduplicar por `Jighub-Event-Id`.
- Eventos de `jig` que hoy se deducen comparando estado (verde/rojo, incidentes) pasarían a salir directos de `events` (ver `docs/PETICIONES-A-JIG.md`, hallazgos W1 y W2).
