# Webhooks e integraciones

Código: `internal/webhooks` (servicio, entrega, formatos, puente de eventos), `internal/jobs/webhooks.go` (River), pantallas en `internal/web/webhooks_pages.go` y
`webhooks.templ`, API en `internal/api/webhooks.go`. Guía para quien recibe: `/api/#webhooks`.

¿El receptor solo escucha en tu máquina? No hace falta abrirle un puerto: recoge los mismos tipos de evento con un cursor (`docs/API.md`, «Recoger eventos desde tu máquina»).

## Alcance y permisos

- **Proyecto**: Ajustes → Webhooks, o `…/projects/{o}/{p}/webhooks` en la API. Pide `project.settings` (mantenedor; un token que lo lleve).
- **Organización**: Organización → Webhooks en la web (`org.settings`, dueño), o `…/orgs/{org}/webhooks` en la API, MCP y `jh` con `org.webhooks` marcado (un dueño o su agente; sin recorte a proyectos). Recibe los eventos de todos los proyectos de la organización.
- **Agentes en los de la organización** (`internal/webhooks/agentes.go`): un agente con `org.webhooks` solo crea o redirige (dirección, chat o token, más eventos, etiquetas o rutas, formato, plantilla, encender, rotar el secreto, reenviar) si hoy puede ver todos los proyectos de la organización; si no, 403. El webhook queda marcado y cada entrega se comprueba otra vez: lo de un proyecto que ese agente ya no ve (creado o vuelto privado después, acceso retirado, agente desactivado o en pausa) no se guarda ni se envía. Un agente tampoco lee las entregas de proyectos que no ve. La marca se quita cuando una persona escribe otra vez el destino. Las demás dueñas, incluida quien responde por el agente, reciben el aviso.
- Máximo 20 por proyecto y 20 por organización. Crear, cambiar, rotar el secreto y borrar quedan en la auditoría (`webhook.*`).

## Filtro por etiqueta

Un webhook puede llevar `labels` (hasta 10 nombres de etiquetas del proyecto, de 1 a 50 caracteres, sin comillas ni comas; en la web, el campo «Etiquetas (opcional, separadas por comas)»). Vacío (lo normal) no filtra.
Con nombres, el webhook solo recibe los eventos cuyo **sujeto lleva al menos una de esas etiquetas** (sin distinguir mayúsculas; las heredadas de la organización cuentan).

- Aplica a los eventos con sujeto etiquetable: `land.created` y `check.reported` (etiquetas del cambio `@N`), `issue.*`, `plan.*`, `comment.*` (etiquetas del objeto comentado), `proposal.*`, `assignee.*`, `label.*` y `review.*` salvo `review.concern`. El resto (`verify.*`, `incident.*`, `revert`, `review.concern`, `approval.pending`, `release.published`, `deployment`, `discussion.*`, `question.*`, `ping`) no tiene sujeto etiquetable: llega siempre.
- Las etiquetas del sujeto se miran **al emitir**: lo que se etiquetó después no cambia lo ya entregado. `issue.opened` sale tras abrir el issue, con sus etiquetas ya puestas si las trae.
- Si la consulta de etiquetas falla, el evento se entrega igual (un fallo no debe esconder un evento).
- Código: `Event.Labels` y `Event.LabelsUnknown` los rellena `Bridge.withLabels` con `labels.Service.ForSubjects`; `Service.emit` decide con `labelsMatch(filtro, etiquetas)`. Columna `webhooks.labels text[]`.
- Un webhook **por equipo** no existe a propósito: un equipo es de personas y los eventos son de proyectos, que ya cubren el alcance de proyecto y el de organización.

## Filtro por tronco

Un webhook puede llevar `trunks` (hasta 10 nombres o patrones: `principal`, `v1`, `v*`, `release/*`; `*` no cruza `/`; en la web, «Troncos»; en `jh`, `--troncos`). Vacío (lo normal) no filtra.
Con filtro, lo que pasa en un tronco (`land.created`, `history.uploaded`, `verify.*`, `trunk.*`, `incident.opened/closed`, `revert`, `review.concern`, `approval.*`, `check.reported`, `release.*`, `marker.*`, `freeze.created/ended`) solo llega si es en uno de ellos.
Sin `data.trunk` el evento es de `principal`; una congelación de todo el proyecto llega siempre. Lo demás (issues, propuestas, conversaciones, cola, agentes) no es de un tronco y llega igual. No filtra `GET …/events`.
Para «avísame solo si se rompe una versión publicada»: eventos `trunk.red` y `trunks: ["v*"]`. Para que la CI no se entere de los troncos de versión: `trunks: ["principal"]`.
Código: `internal/webhooks/troncos_filtro.go`; columna `webhooks.trunks`.

## Eventos

| Tipo | Origen | Cuándo |
|---|---|---|
| `land.created` | Hub (Watcher ← `folders`/`log` de jig) | Entra un `@N` de land (no la historia subida desde git, abajo) |
| `history.uploaded` | Hub (`internal/live/historia.go`) | Alguien subió historia con `jig git upload`: **uno por subida**. `data`: `from`, `to` (los `@N`), `url` |
| `verify.green`, `verify.red` | Watcher (`verify_status.last_run`) | Corrida nueva del verificador (solo si es de hace menos de 15 min: tras un reinicio no se repite la última) |
| `trunk.land` | Watcher (`Bridge.VersionLand`) | Entra un cambio en un tronco de versión abierto (lo normal, un arreglo llevado con `graft`). `data`: `trunk`, `tx` (el `@K` de ese tronco), `agent`, `motive`, `task`, `url`. `land.created` sigue siendo solo de `principal`. Los troncos de propuestas no emiten; lo que entra con jighub parado no se repite al volver |
| `trunk.green`, `trunk.red` | Watcher (`Bridge.VersionRun`) | Corrida nueva del verificador en un tronco de versión **que se conserva**. `data`: `trunk`, `tip` (su `@K`), `scope`, `duration_ms`, `url` |
| `incident.opened`, `incident.closed` | Hub | Abre y cierra el incidente (si es de otro tronco, `data.trunk` lo dice, `data.id` es de ese tronco y `data.url` lleva a él) |
| `incident.note_added`, `incident.note_deleted` | `hechos.NotaDeIncidente` (web y API) | Se escribe o se borra una nota de postmortem de un incidente. `data`: `id` (del incidente), `note_id`, `url` y, si fue un agente, `agent` y `responsible`. **Nunca el texto**: se lee en el incidente, que pide ser miembro. En `GET …/events`, solo para miembros |
| `revert` | Hub | El servidor revirtió un cambio (si es en otro tronco, `data.trunk` lo dice, `data.tx` y `data.revert_tx` son de ese tronco y `data.url` lleva a lo que cambió) |
| `review.concern` | Hub | Nota de revisión con reparos |
| `approval.pending` | Hub | Un land espera aprobación de zona (si es de otro tronco, `data.trunk` lo dice y `data.id` es de ese tronco) |
| `approval.decided` | Hub (`internal/live/decision.go`) | Lo que esperaba aprobación ya tiene resultado, lo decida quien lo decida (web, API, `jh` o `jig`). `data`: `id`, `state` (`landed`, `rejected`, `withdrawn`, `blocked`), `agent`, `motive`, `by`, `tx` (si entró en principal), `trunk`, `url`. En `GET …/events`, solo para miembros |
| `freeze.created`, `freeze.ended` | `congelacion.Service.OnChange` (`Bridge.FreezeChanged`) | Se pone una ventana de congelación (también la de la semana siguiente de una semanal) o se quita antes de acabar; una de la organización sale en cada proyecto. `data`: `id`, `trunk` (vacío: todo el proyecto), `starts_at`, `ends_at`, `reason` (no en `GET …/events`), `url`. Al empezar o vencer sola no sale nada |
| `freeze.pass_requested`, `freeze.pass_decided` | `congelacion.Service.OnPass` (`Bridge.FreezePass`) | Alguien pide un pase para saltarse una congelación; o se abre, se niega o se retira. `data`: `id`, `freeze_id`, `who` (para quién) y, al decidirse, `state` (`opened`, `approved`, `rejected`, `withdrawn`) y `expires_at`; sin el motivo. En `GET …/events`, solo para miembros |
| `release.withdrawn`, `release.restored` | `releases.Service.OnWithdraw` | Se retira una versión publicada o se vuelve a ofrecer. `data`: `name`, `tx`, `trunk` (si no es de principal), `reason` (al retirar, no en `GET …/events`), `url` |
| `release.edited` | `releases.Service.OnEdit` | Cambia una versión ya publicada (web, API, MCP o `jh`): sus textos, sus adjuntos (subir, reemplazar o quitar) o la marca de «la última». `data`: `name`, `tx`, `trunk` (si no es de principal), `prerelease`, `changed` (lista de `title`, `notes`, `prerelease`, `assets`, `latest`), `url` y `title` (no en `GET …/events`). Las notas y los nombres de los adjuntos no van. Guardar sin cambiar nada, volver a marcar la que ya era «la última», tocar un borrador y publicar marcándola no emiten |
| `trunk.created`, `trunk.closed` | `trunks.Service.OnChange` (`Bridge.TrunkChanged`) | Se crea o se cierra un tronco desde jighub (web, API, MCP o `jh`). `data`: `name`, `origin` (al crear, si no es la punta), `grafted_to` y `reason` (al cerrar; el motivo no en `GET …/events`), `url`. Los troncos cortos de propuestas no emiten, ni lo que se haga con `jig` |
| `marker.created`, `marker.moved`, `marker.deleted` | ídem | Se crea, mueve o borra un marcador desde jighub, también el fijo de una versión al publicarla. `data`: `name`, `kind` (al crear), `tx`, `trunk` (si no es de principal), `reason` (no en `GET …/events`), `url` |
| `task.finished` | `tasks.Runs.OnEnd` (`Bridge.TaskRunFinished`) | Acabó una ejecución de una tarea en runners. `data`: `id`, `task`, `tx`, `state` (`ok`, `failed`, `expired`, `lost`, `canceled`), `url`. Sin el registro. **No lo incluye `*`** |
| `task.held` | `tasks.Runs.OnHold` (`Bridge.TaskWaiting`) | Una tarea espera que alguien la apruebe; una vez por espera. `data`: `task`, `tx` (desde qué cambio), `url`. Sin el porqué. **No lo incluye `*`** |
| `plan.created` | `issues.Service.OnPlanCreated` (`Bridge.PlanCreated`) | Se crea un plan (web, API, MCP o `jh`): además salen los `issue.opened` de sus issues. `data`: `number` (el padre), `tasks` (números de las sub-tareas), `url`. Sin texto |
| `plan.completed` | `issues.Service.OnPlanDone` (`Bridge.PlanCompleted`) | Se cierra la última sub-tarea abierta de un issue abierto del mismo proyecto, venga o no de un plan. `data`: `number`, `total`, `url`. El padre no se cierra solo |
| `issue.transferred` | `conv.SetHook` (`transferred_out`) | Un issue se va a otro proyecto (allí sale `issue.opened`). `data`: `number`, `title`, `url` y, si el destino es público y solo en el webhook, `moved_to`, `moved_number` |
| `milestone.closed`, `milestone.reopened` | `issues.Service.OnMilestone` | Un hito se cierra o se reabre. `data`: `id`, `title` (no en `GET …/events`), `url` |
| `review.requested` | `conv.SetHook` (`review_requested`) y `conv.Tell` (propuestas) | Se pide la revisión de un cambio o de una propuesta. `data`: `subject {kind, key}`, `tx` o `number` y `title`, `who`, `who_kind`, `url` |
| `review.request_removed` | `conv.SetHook` (`review_request_withdrawn`) y `conv.Tell` (propuestas) | Se quita una petición de revisión sin contestar, la retire quien la pidió o se quite a quien se le pidió. Mismos `data` que `review.requested` |
| `review.submitted` | `conv.SetHook` (`reviewed`, `proposal_verdict`) | Visto bueno a un cambio (`verdict: ok`) o veredicto de una propuesta (`approve`, `request_changes`, `comment`, con `version`). Sin el texto. Los reparos a un cambio son `review.concern` |
| `review.dismissed` | `conv.SetHook` | Se retira o se descarta un veredicto de una propuesta. Sin el motivo |
| `review.concern_resolved` | `conv.SetHook` (`concern_resolved`) | Se cierra un reparo. `data`: `tx`, `url` |
| `issue.opened` | `issues.Service.OnOpen` | Issue nuevo (con etiquetas y asignados ya puestos) |
| `issue.closed`, `issue.reopened` | `conv.SetHook` (entrada de línea de tiempo) | |
| `assignee.added`, `assignee.removed` | `conv.SetHook` (`assigned`, `unassigned`) | Se asigna o se quita a alguien de un issue o una propuesta, desde donde sea (también al reclamar de la cola). `data`: `subject {kind, key}`, `number`, `title`, `who`, `who_kind` (al asignar), `url` |
| `label.added`, `label.removed` | `conv.SetHook` (`labeled`, `unlabeled`) | Se pone o se quita una etiqueta. `data`: `subject {kind, key}`, `number` y `title` o `tx`, `label`, `url`. El filtro por etiqueta cuenta también la que se quita |
| `comment.created` | `conv.SetHook` | Comentario nuevo en cualquier objeto con conversación (land, issue, propuesta, discusión) |
| `comment.edited`, `comment.deleted` | `conv.Service.EditComment`, `ToggleTask` y `DeleteComment` (`tellTouched`) | Un comentario publicado cambia (también al marcar una casilla suya) o se borra. `data`: `subject {kind, key}`, `comment_id`, `url`. **Sin el texto ni el título**: se piden por su ruta. No sale de la descripción, de un borrador ni de una discusión oculta, ni al eliminar para siempre algo ya borrado. En `GET …/events` no van con quién lo hizo |
| `discussion.created` | `conv.Announce` | Se abre una discusión, también el anuncio de una versión (no al traerlas de GitHub ni al convertir un issue). `data`: `number`, `title`, `category`, `question`, `url` y, si es el anuncio de una versión, `release` (su etiqueta) |
| `discussion.answered` | `conv.SetHook` (entrada `answer_marked`) | Se marca la respuesta aceptada de una pregunta. `data`: `number`, `title`, `comment_id`, `url`. De una discusión oculta no sale ninguno de los dos |
| `discussion.unanswered` | `conv.SetHook` (entrada `answer_unmarked`) | Se quita la respuesta aceptada de una pregunta (cambiarla por otra sale solo como `discussion.answered`). `data`: `number`, `title`, `url`. De una discusión oculta no sale |
| `discussion.closed`, `discussion.reopened` | `conv.Announce` | Se cierra o se reabre una discusión (web, API, MCP, `jh` y «lo que llega de fuera»). `data`: `number`, `title`, `reason` (de la lista de motivos, solo al cerrar), `subject {kind, key}`, `url`. De una oculta no sale |
| `conversation.locked`, `conversation.unlocked` | `conv.SetHook` (`locked`, `unlocked`) y `conv.Announce` | Se bloquea o se abre otra vez la conversación de un issue, una propuesta, una discusión o un cambio. `data`: `subject {kind, key}`, `reason` (de la lista de motivos), `url`. Sin título ni texto |
| `interaction.limited`, `interaction.lifted` | `community.Service.OnLimit` (`Bridge.InteractionLimit`) | Se pone o se quita el límite temporal de quién puede participar en el proyecto (quitarlo: a mano o porque vence; si vence y ya hay otro vigente, no sale). `data`: `limit` (`sin-lands`, `recien-llegados`, `miembros`), `until`, `url`. Sin motivo ni quién moderó. El aviso del vencimiento sale en el minuto siguiente a `until`. El de toda la organización (`Bridge.OrgInteractionLimit`) sale en cada proyecto público o interno al que alcanza, sin los archivados ni los cerrados, con `scope` = `organization`; un webhook de organización lo recibe una vez por proyecto |
| `contributor.new` | `conv.SetHook`, `issues.Service.OnOpen` (`Bridge.arrived`) | Alguien escribe o abre por primera vez algo en el proyecto, sin rol ni trabajo aceptado en él (la palabra «Primera vez»; el agente de quien ya los tiene no cuenta). Uno por cuenta y proyecto. `data`: `subject {kind, key}`, `url`; `actor` es la cuenta. Sin texto. La primera contribución retenida avisa al aprobarse |
| `proposal.opened/updated/merged/closed/reopened` | `conv.SetHook` | Eventos de la línea de tiempo de la propuesta. Una que nació borrador da `proposal.opened` al marcarla lista por primera vez |
| `proposal.automerge_canceled` | `conv.SetHook` (`proposal_automerge_off`) | «Unir cuando pase» se cancela: a mano, o sola (versión nueva, borrador, cierre, permisos). `data`: `number`, `title`, `url` y `reason` (no en `GET …/events`, donde tampoco va quién). Al unirse la propuesta no sale: es `proposal.merged` |
| `release.published` | `releases.Service.OnPublish` (`Bridge.ReleasePublished`) | Se publica una versión: al crearla ya publicada o al publicar un borrador (un borrador no emite). `data`: `name`, `title`, `tx`, `prerelease`, `url` y, si la versión ya tiene su discusión, `discussion` (su número). Si se abre después, sale `discussion.created` con `release` |
| `check.reported` | `checks.Service.OnReport` (`Bridge.CheckReported`) | Una CI reportó o cambió un check sobre un `@N` (`POST …/changes/{tx}/checks`). `data`: `tx`, `name`, `state` (`pending`, `success`, `failure`, `error`), `summary`, `url` (el enlace de detalle de la CI; si no lo trajo, la página del cambio). En el chat va en rojo si `failure` o `error`. Un reporte idéntico al anterior no se emite. El check `jighub/analisis`, que solo ve quien tiene `project.land`, no lo emite |
| `deployment` | `deployments.Service.OnEvent` (`Bridge.DeploymentChanged`) | Se apunta un despliegue o cambia de estado. `data`: `id`, `environment`, `action` (`requested` espera visto bueno, `authorized` listo para aplicar, `status`, `rejected`, `ready` acabó la espera, `approval` un visto bueno de los varios, `reminder` sigue sin decidir), `state`, `tx`, `rollback`, `url`. No lleva la nota ni el enlace al registro. En «recoger eventos» solo lo ven los miembros. No cuenta para «Solo excepciones» ni para el filtro de etiquetas |
| `environment.locked`, `environment.unlocked` | `deployments.Service.OnLock` (`Bridge.EnvironmentLockChanged`) | Se bloquea o se desbloquea un entorno. `data`: `environment`, `url` y, al bloquear, `reason` (no en `GET …/events`, donde además solo lo ven los miembros) |
| `analysis.security` | `analysis.Service.OnAlert` (`Bridge.AnalysisAlert`) | Un informe SARIF trae resultados de seguridad críticos o altos de los que no se había avisado. `data`: `tx`, `count`, `critical`, `high`, `tool` (sin formato ni enlaces), `url`. **No lo incluye «Todos los eventos» (`*`)**: se marca aparte, y ponerlo, cambiar ese webhook o leer sus entregas por la API pide `project.land` además de `project.settings`. No pasa por «recoger eventos» ni por la actividad |
| `project.visibility`, `project.archived`, `project.reopened`, `project.renamed`, `project.forked` | `hechos.Anotar` (`Bridge.Fact`) | Cambió quién ve el proyecto, se archivó o reabrió, cambió su dirección o nació como derivado (sale en el derivado, sin nombrar el original), desde la web, la API, MCP o `jh`. `data`: `url`, `from` y `to` (visibilidad y renombre) y, si fue un agente, `agent` y `responsible` |
| `project.derived` | `community` (`Bridge.derived`) | Sale en el proyecto **original** cuando un derivado suyo es público: al registrarlo o al pasar a público (desde la web, la API, MCP o `jh`), una sola vez por copia. `data`: `derived_project`, `derived_url`, `url` y, si fue un agente, `agent` y `responsible`. **Solo si cualquiera puede leer la copia en ese momento**: de una privada o interna no sale nada (ni nombre, ni quién, ni recuento). No pasa por «recoger eventos» |
| `wiki.created`, `wiki.edited`, `wiki.deleted`, `wiki.restored` | `wiki.Service` (`avisos.go`) | Se creó, editó (también volver a una versión), borró o recuperó una página, desde la web, la API, MCP o `jh`. `data`: `page` (número), `slug`, `title` (no al borrar), `url` y, si fue un agente, `agent` y `responsible`. Nunca el texto ni el motivo del cambio; de una página oculta no sale nada. Si después se borra, se oculta o cambia de dirección, los reintentos, reenvíos e historial van sin `slug` ni `title`. Importar una wiki no avisa. **Con la wiki apagada** nadie escribe en ella; los avisos ya anotados dejan de salir en `GET …/events` y en la actividad (vuelven al encenderla), y los reintentos, reenvíos e historial de entregas van sin `slug` ni `title`. Lo mismo con los hitos (`milestone.*`) y los issues apagados. En «recoger eventos» los ven los miembros; de `wiki.created` y `wiki.edited` allí van solo `page` y la dirección de los cambios recientes, y no salen en la actividad de la web |
| `site.enabled`, `site.disabled` | `hechos.Anotar` | Se encendió o apagó el sitio web. Mismos campos |
| `board.published`, `board.unpublished` | `hechos.Anotar` | Un tablero con issues del proyecto se hizo público o dejó de serlo. `data`: además `number`; `url` es la del tablero |
| `project.cited` | `conv` (`Bridge.cited`) | Un texto de otro proyecto (issue, propuesta, discusión, comentario o motivo de un cambio) cita a este. Sale en el proyecto **citado**. `data`: `kind`, `key` (lo citado), `source_project`, `source_kind`, `source_key`, `source_url`, `url` y, si fue un agente, `agent` y `responsible`. **Solo si cualquiera puede leer a quien cita**: desde un proyecto privado o interno, una discusión o un comentario ocultos o una sección apagada no sale nada, tampoco un recuento. No pasa por «recoger eventos» |
| `token_usage.reported`, `token_usage.deleted` | API de gasto de tokens (la usan también MCP y `jh`) | Se anotó o borró gasto. `data`: `entries` y `total_tokens` (al anotar) o `count` (al borrar), `url`, `agent`, `responsible`. Solo cifras. No pasa por «recoger eventos» |
| `question.asked`, `question.answered` | `issues.Service.OnQuestion` (`Bridge.QuestionChanged`) | Un agente hace una pregunta, o una persona la responde. `data`: `id`, `agent`, `blocked`, `issue` (si la hay), `state`, `answered_by` (al responder) y `url`. **Nunca lo escrito** (pregunta, opciones, ruta ni respuesta): se pide por la API o se lee en la página, que pide ser miembro. **No los incluye «Todos los eventos» (`*`)**: se marcan aparte. Retirar o caducar no avisa. En «recoger eventos» los ven los miembros; no salen en la actividad |
| `queue.added` | `issues.Service.OnQueued` (`Bridge.QueuedWork`) | Un issue queda para repartir en la cola de agentes: entra, o vuelve tras agotar sus intentos. `data`: `number`, `priority` (`alta`, `normal`, `baja`), `needs` (lo que pide saber) y `url`. **Nunca el título ni el texto del issue**: quien reciba la entrega los pide con sus permisos. **No lo incluye «Todos los eventos» (`*`)**: se marca aparte. En «recoger eventos» lo ven los miembros; no sale en la actividad |
| `queue.exhausted` | `issues.Service.OnExhausted` (`Bridge.QueueExhausted`) | Un issue de la cola de agentes agotó sus intentos y espera a una persona. `data`: `number`, `agent` (quién lo tuvo al final), `tries`, `max_tries`, `url`. Nunca lo que se intentó ni el motivo. **No lo incluye `*`**: se marca aparte |
| `queue.taken` | `issues.Service.OnQueueMove` (`Bridge.QueueMoved`) | Un agente tomó una tarea de la cola (web, API, MCP o `jh`, también la toma en varios proyectos). `data`: `number`, `agent`, `until` (hasta cuándo es suya) y `url`. Renovar el plazo no avisa |
| `queue.released` | `issues.Service.OnQueueMove` | Una tarea volvió a la cola sin terminarse. `data`: `number`, `agent` (quién la tenía), `outcome` (`released`: la soltó; `taken_back`: se la quitó una persona), `tries`, `max_tries`, `url` |
| `queue.relayed` | `issues.Service.OnQueueMove` | La dejaron a medias para que otro siga. `data`: `number`, `agent`, `tries`, `max_tries`, `url`. Qué falta y dónde iba se lee en el issue |
| `queue.failed` | `issues.Service.OnQueueMove` | Falló sin que nadie la soltara: se acabó el plazo (`outcome` = `expired`) o su cambio se revirtió (`reverted`, con `tx`; sin él si es de otro proyecto), también cuando ya había cerrado el issue y este vuelve solo a la cola (sale además `queue.added` si se puede repartir). Lo ve la primera lectura de la cola tras vencer el plazo, o la pasada de fondo (cada 30 s). Si con eso agota los intentos sale también `queue.exhausted` |
| `queue.removed` | `issues.Service.OnQueueMove` | Alguien sacó el issue de la cola sin cerrarlo. `data`: `number`, `agent` (si alguien lo tenía), `url`. Cerrarlo no avisa aquí: es `issue.closed` |
| `queue.unmatched` | `issues.Service.OnQueueMove` (pasada de fondo, cada 5 min) | Una tarea libre lleva esperando y ningún agente la puede tomar. `data`: `number`, `reason` (`nobody_asked`: nadie ha pedido tarea en 24 horas; `none_can`: ninguno de los que han pedido sirve, lleva al menos una hora), `url`. Una vez mientras siga así (`issue_queue.unmatched_told`) |
| `queue.capped` | `issues.Service.OnQueueMove` | Una tarea tomada llegó a su tope. `data`: `number`, `agent`, `declared_tokens` (lo que dijo el agente; no es una medida), `max_tokens`, `minutes`, `max_minutes` (0 = sin ese tope), `released` (se le quitó, contando un intento), `url`. Una vez por tope puesto. Lo ve la primera lectura de la cola tras pasarlo, o la pasada de fondo |
| `queue.drained` | `issues.Service.OnDrained` (pasada de fondo) | La cola quedó sin nada que repartir ni tomado y siguió así cinco minutos; una vez por vaciado, y no si vuelve a vaciarse antes de media hora. `data`: `done` (terminadas desde el vaciado anterior), `exhausted` (siguen en la cola con los intentos agotados), `url`. Solo quien lo marca |
| `agent.stopped` | `presupuesto.Service.OnStop`, `topesagente.Service.OnStop`, `issues.Service.OnOffHours` y la puerta de entrada (`Bridge.AgentStopped`) | Un agente quedó parado en el proyecto. `data`: `reason` (`per_hour`, `max_files`, `budget`, `outside_hours`, `reverts`: la cola dejó de darle tareas por reversiones), `agent` (no va si el presupuesto es el de todo el proyecto), `tx` (cambio grande) y `url`. Solo identificadores y el motivo: ni las cifras del tope ni hasta cuándo, porque quien administra el webhook puede no ser de quienes lo ven. El presupuesto avisa al ponerse el freno; los topes, al ver entrar el cambio que lo para (una vez por hora de reloj o por cambio grande); el horario, cuando el agente pide trabajo o intenta entrar fuera de él (una vez por rato fuera de horario; firmar un token no avisa). **No lo incluye `*`**: se marca aparte |
| `agent.stopped` (parada y pausa) | `accounts.Service.OnAgentState` (`Bridge.AgentStateChanged`) | Además de los topes: una persona para el enjambre de un proyecto (`reason` = `halted`, sin `agent`), para a un agente (`halted`) o lo pone en pausa (`paused`). Lo de un agente sale en cada proyecto donde pidió tarea en las últimas 24 horas o tiene una tomada. Sin el motivo escrito |
| `agent.resumed` | `OnAgentState`, el botón de reanudar un tope y el de levantar un presupuesto | Vuelve a poder actuar. `data`: `agent` (no va si es el enjambre o el presupuesto del proyecto), `reason` (`halted`, `paused`, `limit`, `budget`), `url`. **No lo incluye `*`** |
| `agent.contained` | «Contener» a un agente (web) | `data`: `agent`, `url`. Sale donde se hizo algo y donde el agente está trabajando. La parada que incluye sale además como `agent.stopped`. **No lo incluye `*`** |
| `agent.errand_read` | El agente acusa un recado (`issues.Service.OnErrandRead`) | `data`: `id`, `agent`, `by` (quien lo mandó) y `url`. **Nunca lo que decía**. No entra en «recoger eventos»: solo webhooks. **No lo incluye `*`** |
| `agent.stuck` | `issues.Service.OnStuck` (`Bridge.AgentStuck`) | Un agente dice que está atascado, una vez por atasco (repetirlo mientras dura no vuelve a avisar). `data`: `agent` y `url` (el enjambre). **Nunca su línea**. **No lo incluye `*`** |
| `swarm.stalled` | `atasco.Service` (trabajo `stall_alerts`) | El enjambre del proyecto se atascó (una vez por episodio). `data`: `alert` (`no_land`, `red`, `reverts`, `file`, `issue`), `title`, `detail` (qué mirar), `since` y `url`. Puede llevar rutas de archivos, nombres de agentes y el resumen de un incidente. **No lo incluye `*`**: se marca aparte |
| `swarm.recovered` | `atasco.Service` | Ese episodio pasó. `data`: `alert`, `title`, `since`, `url`. **No lo incluye `*`**: se marca aparte |
| `webhook.paused` | `Service.OnPaused` (`Bridge.WebhookPaused`) | Un webhook del proyecto se pausó solo: lo reciben los demás que lo marquen (los de organización pausados solo avisan en la bandeja). `data`: `id`, `reason` (`failures`, `gone`, `address`), `failures`, `url`. Sin nombre ni dirección. En `GET …/events`, solo para miembros. **No lo incluye `*`** |
| `push_mirror.paused` | `onboarding.Service.OnPushPaused` (`Bridge.PushMirrorPaused`) | El envío a un git externo se paró solo. `data`: `reason` (código), `url`. Sin el destino ni el error. En `GET …/events`, solo para miembros. **No lo incluye `*`** |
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

**El enjambre, al recoger eventos.** `queue.*`, `agent.*`, `question.*`, `task.*` y `swarm.*` salen también en `GET …/events` (y con
`?wait=N`, `wait_for` y `jh esperar evento`), solo para miembros del proyecto: así un orquestador sin dirección pública se entera
sin mirar la cola. El agente se guarda por su cuenta y el nombre se resuelve al leer; el flujo en vivo de la web no los anuncia a
quien no es miembro.

Los nombres son estables (parte de la API pública). `webhooks.Types` los lista con su etiqueta y los campos de `data`.

**Cómo emitir un evento nuevo**: construye `webhooks.Event{Org, Project, Type, Actor, Data}` y llama `svc.Emit(ctx, ev)`. Nunca devuelve error ni bloquea: un webhook roto no tumba un land ni
un comentario. Añade el tipo a `webhooks.Types` (y a `Summarize` para el chat). Las versiones ya están conectadas: `internal/releases` llama a `OnPublish` y la web lo engancha al puente (`hookReleases` en `internal/web/webhooks.go`).

## Entrega

- `POST` con `Content-Type: application/json`, `User-Agent: jighub-webhooks/1` y las cabeceras `Jighub-Event`, `Jighub-Delivery`, `Jighub-Event-Id` (igual en un reenvío) y `Jighub-Signature`.
- **Firma**: `t=<segundos>,v1=<hex>`, `v1 = HMAC-SHA256(secreto, "<t>." + cuerpo)`. `webhooks.Sign` y `webhooks.Verify` son la referencia (tolerancia recomendada: 5 minutos).
- **Cifrada en la base** (`url_sealed`, misma clave maestra): no se guarda en claro. Sin esa clave no se recupera, ni desde un respaldo: `docs/diseno/WEBHOOKS-DIRECCION-CIFRADA.md`.
- **Secreto** `whsec_…`: se muestra una sola vez al crear o rotar; en la base va cifrado con AES-GCM y la clave maestra (`JIGHUB_SECRET_KEY`).
- **Rotar el secreto** no pierde entregas: durante 24 horas la cabecera lleva dos firmas, `v1=<con el nuevo>,v1=<con el anterior>`.
  Quien recibe da por buena la entrega si **alguna** `v1` coincide (así lo hacen `webhooks.Verify` y los SDK) y cambia su secreto
  cuando quiera dentro de ese plazo. Quien lea la cabecera como un diccionario se queda con una sola: tiene que mirar todas.
- **Cola**: cada entrega es una fila de `webhook_deliveries` y un trabajo de River (`deliver_webhook`). 6 intentos con espera `30 s × 4ⁿ` (30 s, 2 min, 8 min, 32 min, 2 h 8 min). Cada intento tiene tope de 10 s.
- **Turnos** (`internal/jobs/turnos.go`): las entregas van en su propia cola (`webhooks`, 16 a la vez), aparte del correo y los avisos. A la vez corren como mucho 6 entre todas las organizaciones que creó una persona, 3 por organización y 2 por webhook; las demás se aplazan sin gastar intentos (`river.JobSnooze`), escalonadas al ritmo al que se liberan turnos (5 min como mucho por aplazamiento), así que el orden de salida no está garantizado. Los topes son por proceso. Las de webhooks pausados se cierran sin turno y las de webhooks borrados desaparecen con ellos. El supervisor solo da esta cola por atascada si no se intentó nada de ella en 3 minutos. Las encoladas antes en la cola por defecto se procesan allí, 2 a la vez como mucho.
- **Éxito** es un `2xx`. Los `3xx` no se siguen (cuentan como fallo).
- **Pausa automática**: tras 5 entregas seguidas que agotan sus reintentos, o de inmediato con un `410`, el webhook queda `paused_at` con su motivo y no recibe nada. Reanudar (web o `PATCH {"active": true}`) reinicia la cuenta. Un éxito también la reinicia. De la pausa (webhook o envío a git) avisa la bandeja a quien lo puso si aún puede arreglarlo; si es un agente, a él y a quien responde por él; y si no queda ninguna persona, a quienes administran (`notify.IntegrationOwners`). Fuera, `webhook.paused` y `push_mirror.paused`.
- **Historial** (30 días o lo que diga `jighub admin retencion webhooks`, se depura cada hora): estado, HTTP, tiempos, extracto de la respuesta (1 KiB), cuerpo enviado y cada intento. **Reenviar** crea una entrega nueva con el mismo evento, también si está pausado. Se filtra por estado y por tipo (`?state=`, `?event=`). La lista de webhooks trae `last_delivery` (la última entrega, contando la prueba); el `GET` de uno no, para que su `ETag` no cambie con cada entrega.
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
