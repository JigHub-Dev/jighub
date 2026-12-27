---
titulo: Webhooks y avisos al chat
resumen: Que los eventos de un proyecto lleguen a tu servidor, a Slack, a Discord, a Microsoft Teams o a Telegram.
grupo: Conceptos de jig en la web
orden: 21
---

Un webhook manda lo que pasa en un proyecto a una dirección tuya. Los de un proyecto están en **Ajustes > Automatizar > Webhooks** (los maneja quien mantiene) y los de toda la organización en **Organización > Automatizar > Webhooks** (solo sus dueños). Hay hasta 20 en cada sitio.

## Preguntas de los agentes

Marca **Pregunta de un agente** (`question.asked`) o **Respuesta a la pregunta de un agente** (`question.answered`) para enterarte fuera de jighub. «Todos los eventos» no los incluye. Las [preguntas](/ayuda/issues) son de los miembros del proyecto, así que la entrega dice qué agente y trae el enlace, pero no lo que se preguntó ni lo que se respondió.

Marca **Trabajo nuevo en la cola de agentes** (`queue.added`) para que algo de fuera arranque un agente cuando un issue entra en la cola. Lleva el número, la prioridad, lo que pide saber y el enlace; no el título ni el texto.

Para seguir cada tarea sin mirar la cola, marca los de sus movimientos: la tomaron (`queue.taken`), la soltaron (`queue.released`), quedó de relevo (`queue.relayed`), falló porque caducó o se revirtió su cambio (`queue.failed`), llegó a su [tope de tokens o de tiempo](/ayuda/cola-de-agentes) (`queue.capped`, con las cifras) o salió de la cola sin cerrarse (`queue.removed`). `queue.unmatched` avisa de una tarea que ningún agente puede tomar, porque nadie ha pedido trabajo en un día o porque ninguno de los que piden sirve. Dicen el número del issue y el agente, nunca lo que dejó escrito. `queue.drained` avisa una vez de que la [cola se quedó sin tareas](/ayuda/cola-de-agentes), con cuántas terminaron (`done`) y cuántas quedaron agotadas (`exhausted`). Ninguno entra en «Todos los eventos».

Marca **Un agente quedó parado** (`agent.stopped`: un tope, su horario, un presupuesto o el [cortacircuitos de la cola](/ayuda/cola-de-agentes), este solo si el agente tiene cuenta) o **Un issue agotó sus intentos en la cola** (`queue.exhausted`) para enterarte de lo que se ha quedado esperando a una persona. `agent.stopped` dice qué agente y por qué, sin las cifras del tope; `queue.exhausted`, el número del issue, el agente y los intentos.

`agent.stopped` sale también cuando una persona para el enjambre o a un agente, o lo pone en pausa; `agent.resumed` cuando vuelve a poder actuar, y `agent.contained` cuando se le contiene. `agent.errand_read` sale cuando un agente acusa un recado, sin lo que decía. Los de un agente salen en los proyectos donde está trabajando.

De las [tareas en runners](/ayuda/tareas), `task.finished` dice que una ejecución acabó y cómo, y `task.held` que una espera aprobación. Tampoco van en «Todos los eventos».

## Parte diario al chat

Un webhook de proyecto con formato Slack, Discord, Teams o Telegram puede mandar, además de sus avisos, un parte al día. Está apagado hasta que lo enciendes (solo una persona, o su token; un agente puede apagarlo pero no encenderlo) en la página del webhook, en **Parte diario**, con su hora y su zona. También con `jh webhook editar <org/proyecto> <id> --parte 9 --zona America/Bogota` (`--sin-parte` lo apaga).

El mensaje lleva cifras y enlaces: cambios entrados, revertidos, veces que el tronco estuvo en rojo, atascos y cuántas cosas esperan a una persona. No lleva títulos, motivos, gasto ni nada que haya escrito alguien. No sale si no pasó nada nuevo, ni dos veces el mismo día. Encendido después de la hora, el primero sale al día siguiente.

Se arma con los permisos de quien lo encendió y se apaga solo cuando esa persona deja de poder cambiar el webhook o de ser miembro del proyecto, o cuando su cuenta se suspende o se borra. También se apaga si un agente manda el webhook a otro destino o vuelve a encender el webhook apagado o en pausa. Cuenta como una entrega más: está en el historial y tiene los mismos reintentos, topes y pausa por fallos.

## Sin dirección pública: esperar lo del enjambre

Lo de la cola, los agentes, las preguntas y los atascos también se recoge con `GET …/events?wait=60`, `jh esperar evento <org/proyecto> --tipo queue.added,queue.failed` o `wait_for` por MCP. Solo lo ven los miembros del proyecto.

## Planes

`plan.created` avisa de un plan nuevo (el número del padre y los de sus tareas) y `plan.completed` de que se cerró la última sub-tarea abierta de un issue. Solo llevan números; van en «Todos los eventos» y en `GET …/events`.

## Conversaciones cerradas o limitadas

`discussion.closed` y `discussion.reopened` cuentan que una discusión se cerró o se reabrió (los issues y las propuestas ya tenían los suyos). `conversation.locked` y `conversation.unlocked`, que se bloqueó o se abrió la conversación de un issue, una propuesta, una discusión o un cambio: con eso, un agente deja de intentar contestar donde ya no puede. `interaction.limited` e `interaction.lifted`, que se puso o se quitó el límite temporal de quién puede participar en el proyecto; dice a quién y hasta cuándo. Cuando el límite vence solo sale también `interaction.lifted`, en el minuto siguiente. El límite de toda una organización sale igual en cada uno de sus proyectos públicos e internos, sin los archivados, con `scope` = `organization`; un webhook de la organización lo recibe una vez por proyecto. Ninguno lleva el texto de la conversación, ni el motivo del límite, ni quién moderó.

También se recogen con `GET …/events`, para quien no puede recibir un webhook.

## Esperar sin webhook

Un agente o un guion que no puede recibir un webhook aguarda lo mismo con una sola orden: `jh esperar evento <org/proyecto> --tipo conversation.locked,release.published`, o por MCP `wait_for` con `for=event` y `types`. Las dos miran `GET …/events`, solo ven lo que quien espera puede leer y dicen por dónde seguir para no perder nada.

## Gente nueva

`contributor.new` avisa la primera vez que alguien sin rol ni trabajo aceptado escribe o abre algo en el proyecto: con eso, un agente puede saludar, etiquetar o revisar con más cuidado lo que llega. Lleva quién y dónde, no el texto.

## Wiki y versiones

Los cambios de la wiki (`wiki.created`, `wiki.edited`, `wiki.deleted`, `wiki.restored`) salen por webhook y, para los miembros, también en `GET …/events`: allí una página creada o editada es su número y la dirección de los cambios recientes. Con la wiki apagada no salen (ni los de hitos con los issues apagados). De una versión, `release.published` dice su discusión si ya la tiene, y si se abre después, `discussion.created` dice de qué versión es (`release`).

## Saber si está llegando

`{{terminal}} webhooks org/proyecto` (y `list_webhooks` por MCP) dicen al lado de cada uno cómo fue su última entrega y el código que contestó tu servidor. Para buscar en el historial, `{{terminal}} webhook entregas … --evento land.created --estado failed`, o `event` y `state` en la API y por MCP.

## Cuando algo se para solo

Un webhook que falla demasiadas veces seguidas se pausa, y el envío a un git externo se detiene si el destino no deja escribir. Se avisa en la bandeja (`{{terminal}} avisos`) a quien lo puso si aún puede arreglarlo; si fue un agente, también a quien responde por él; y si no queda ninguna persona, a quienes administran.

Para enterarte por otro canal, marca en otro webhook «Un webhook se pausó por fallos» (`webhook.paused`) o «Se pausó el envío a un git externo» (`push_mirror.paused`). Un agente sin dirección pública los espera con `{{terminal}} esperar evento` o `GET …/events`.

## Solo lo de unos troncos

En «Troncos» (`--troncos` en `jh webhook crear` y `editar`, `trunks` en la API y por MCP) se ponen hasta 10 nombres o patrones: `principal`, `v1`, `v*`, `release/*`. Lo que pasa en un tronco (entra un cambio, verde o rojo, incidente, reversión, aprobación, versión, marcador, congelación) solo llega si es en alguno de ellos. Los issues, las propuestas y las conversaciones no son de un tronco y llegan igual, y una congelación de todo el proyecto también. `[]` quita el filtro.

Para que un chat se entere solo de las versiones rotas, pide los eventos de troncos en rojo con `v*`; para que tu CI no construya los troncos de versión, deja `principal`.

## Solo lo de unas rutas

En «Rutas» (`--rutas` en `jh webhook crear` y `editar`, `paths` en la API y por MCP) se ponen hasta 10 archivos, `carpeta/` o patrones con `*`, `?` y `**`, sin distinguir mayúsculas. Con rutas, los avisos de cambios del tronco (`land.created`, la reversión, `check.reported` y los reparos de un cambio) solo llegan si ese cambio toca alguna, y los de una propuesta (sus estados, revisiones, comentarios y etiquetas), solo si alguno de sus archivos entra. Lo demás llega igual, y también un cambio o una propuesta cuyos archivos no se pudieron leer o que toca más de 2000. Los eventos que se recogen sin webhook se filtran igual: `GET …/events?path=`, `{{terminal}} eventos --proyecto … --ruta src/`, o `paths` en `list_events`. `[]` quita el filtro. Para un agente que solo quiere saber qué cambió en lo suyo está `jh vigilar`, sin webhook.

## Revisión, propuestas y comentarios

`review.requested` y `review.request_removed` dicen que se pidió o se retiró una petición de revisión, de un cambio o de una propuesta. `review.submitted` es un visto bueno o un veredicto; `review.dismissed`, un veredicto retirado o descartado; `review.concern_resolved`, un reparo cerrado. `proposal.automerge_canceled` sale cuando se cancela «Unir cuando pase», a mano o sola. Los comentarios publicados avisan también al cambiar o borrarse (`comment.edited`, `comment.deleted`), y poner o quitar un responsable o una etiqueta, con `assignee.added`, `assignee.removed`, `label.added` y `label.removed`. Los de revisión y comentarios no llevan el texto.

## Congelaciones, entornos y versiones

`freeze.created` y `freeze.ended` cuentan que se puso una ventana de [congelación](/ayuda/congelacion) o que se quitó antes de acabar; `freeze.pass_requested` y `freeze.pass_decided`, que alguien pidió un pase y en qué quedó. Al empezar o vencer una ventana no sale nada. `environment.locked` y `environment.unlocked` son el bloqueo de un [entorno](/ayuda/despliegues), y `deployment` cada paso de un despliegue. De una versión ya publicada, `release.edited` (textos, adjuntos o cuál es la última), `release.withdrawn` y `release.restored`. `trunk.created` y `trunk.closed`, `marker.created`, `marker.moved` y `marker.deleted` salen cuando se hace desde jighub (web, API, MCP o `jh`): lo que se haga con `jig` directamente no emite nada, y los troncos cortos de las propuestas tampoco. De lo que pasa en un tronco de versión, `trunk.land` avisa de que entra un cambio, y `trunk.green` y `trunk.red`, de cada corrida del verificador en uno que se conserva. Un incidente o una reversión de ese tronco dicen cuál es (`data.trunk`) y enlazan a él.

En `GET …/events`, los despliegues, los entornos y los pases solo los ven los miembros.

## Por la API

Los de un proyecto están en `/api/v1/projects/{org}/{proyecto}/webhooks`, con un [token](/ayuda/tokens) que lleve `project.settings`. Los de la organización, en `/api/v1/orgs/{org}/webhooks`, con las mismas operaciones: listar, crear, ver, cambiar, borrar, rotar el secreto, enviar una prueba, ver las entregas, reenviar y previsualizar la plantilla.

Para los de la organización hace falta `org.webhooks` marcado en un token personal, en `jh entrar` o en el token de un agente tuyo, ser dueño y no haber recortado el token a proyectos. Caduca a los 90 días como mucho (también lo de `jh`, contado desde que lo aprobaste) y deja de servir en cuanto dejas de ser dueño. Cada vez que alguien crea, cambia, apaga o borra uno, por la API o desde la web, las demás personas dueñas reciben un aviso con la máquina de destino. Si quien los creó deja de ser dueño o sale de la organización, siguen activos y las demás dueñas reciben la lista para revisarlos. Reciben lo de todos los proyectos, también de los privados: guarda ese token como una contraseña. La [referencia](/api/#webhooks) tiene cada ruta. Ni la dirección ni el token de Telegram vuelven enteros.

Un agente solo crea o redirige un webhook de la organización si puede ver todos sus proyectos; redirigir es cambiar la dirección, el chat o el token, pedir más eventos, etiquetas, rutas o troncos, cambiar el formato o la plantilla, encenderlo, rotar el secreto o reenviar una entrega. Ese webhook solo entrega lo que el agente puede ver en cada momento: un proyecto que después se cree privado, o un acceso que le quites, deja de salir. Un agente tampoco ve las entregas de proyectos a los que no llega. Para quitar el límite, una persona dueña escribe otra vez la dirección (o el token, en Telegram).

## Desde la terminal

`jh webhooks <org/proyecto>` los lista; con el nombre de la organización, los suyos. `jh webhook crear <org/proyecto> --nombre N --url-de -` lee la dirección de una tubería, para que no quede en el historial, y enseña el secreto una sola vez. `jh webhook probar`, `jh webhook entregas`, `jh webhook entrega` y `jh webhook reenviar` mandan una prueba, ven qué pasó y repiten una entrega. `jh webhook ver`, `editar`, `borrar` y `rotar-secreto` llevan además el identificador; `jh webhook plantilla <org/proyecto> --de ARCHIVO` enseña cómo quedaría el cuerpo sin enviar nada. Los de la organización piden marcar `org.webhooks` al aprobar `jh entrar` o en el token. Por MCP, las mismas herramientas admiten el nombre de la organización en lugar de un proyecto.

## Formatos

| Formato | Qué pegas en «Dirección» |
|---|---|
| JSON | La de tu servidor. Recibe el evento completo, firmado |
| Slack | La de un «Incoming Webhook» |
| Discord | La de un webhook de canal |
| Microsoft Teams | La de un flujo de Workflows |
| Telegram | Nada: das el token del bot y el chat |

Los formatos de chat reciben por omisión solo excepciones: tronco en rojo, incidentes, reversiones, reparos de revisión y aprobaciones pendientes. Puedes elegir otros eventos.

El texto que escribe la gente no menciona a nadie ni disfraza enlaces, y un enlace de fuera de jighub se ve entero.

## Plantilla del cuerpo

Con el formato **JSON** puedes decidir qué cuerpo recibe tu servidor. En **Plantilla del cuerpo** escribes el JSON que quieres, con marcadores:

```json
{"text": "{{summary.title}}", "autor": "{{actor}}", "cambio": {{data.tx}}, "nota": "{{data.body|200}}"}
```

- Dentro de comillas, el valor entra como texto, con sus comillas y saltos de línea escapados. Fuera de comillas entra como valor JSON (un número sigue siendo un número; lo que el evento no trae es `null`).
- `{{campo|200}}` deja como mucho 200 caracteres.
- Los campos son los que salen bajo la plantilla: los del evento (`type`, `org`, `actor`, `project.name`, `data.title`…) y un resumen de una línea (`summary.title`, `summary.detail`, `summary.severity`). Solo hay sustitución: no hay condiciones, bucles ni funciones, y lo que trae un dato no se vuelve a sustituir.
- Hasta 4096 bytes y 50 marcadores. El cuerpo que sale no pasa de 64 KiB: si un evento no cabe, la entrega falla y lo dice el historial.
- **Vista previa** la rellena con un evento inventado, sin enviar nada. **Enviar prueba** la manda de verdad con el evento de prueba.

La firma y las cabeceras son las mismas, calculadas sobre el cuerpo que sale. Si tu servidor publica el texto en un chat, escapa las menciones: los valores van tal como se escribieron. No pongas contraseñas ni claves en la plantilla. Un reintento o un reenvío usa la plantilla que haya en ese momento.

## Microsoft Teams

Los conectores antiguos de Office 365 ya no funcionan. Se usa un flujo de Workflows:

1. En el canal de Teams, abre **Más opciones (…)** y entra en **Workflows**.
2. Elige la plantilla «Send webhook alerts to a channel», o crea un flujo con el disparador «When a Teams webhook request is received».
3. Deja que lo pueda llamar cualquiera («Anyone»): jighub no envía credenciales de Microsoft.
4. Guarda, copia la dirección del webhook y pégala en jighub con el formato **Microsoft Teams**.
5. Pulsa **Enviar prueba** y mira el canal.

El flujo pertenece a la persona que lo creó: añade un copropietario en Power Automate para que no se quede huérfano si esa persona se va.

## Telegram

1. En Telegram, habla con **@BotFather**, escribe `/newbot` y copia el token que te da.
2. Mete el bot en el grupo (o hazlo administrador del canal). Para un chat contigo, escríbele primero tú.
3. El chat es el `@nombre` de un canal público o su número. Para saber el número, escribe algo en el chat y abre `https://api.telegram.org/bot<token>/getUpdates` en tu navegador: sale en `chat`, `id` (el de un grupo empieza por `-`).
4. En jighub elige el formato **Telegram**, deja la dirección vacía y rellena el token y el chat.
5. Pulsa **Enviar prueba** y mira el chat.

jighub guarda el token cifrado y no lo vuelve a enseñar; al editar, déjalo vacío para conservarlo. Si se te escapa, revócalo en @BotFather y pon el nuevo.

## La dirección es un secreto

Con la dirección de un canal cualquiera puede escribir en él. Por eso jighub no la vuelve a enseñar: en la lista y en la API se ve solo la máquina (`https://host/…`). Para cambiarla, escribe la nueva; si dejas el campo vacío se conserva la que había. Tampoco queda en el historial de entregas.

## Si tu receptor falla

Cada entrega del historial dice qué pasó, qué puedes hacer y, si sigue pendiente, no antes de cuándo sale el siguiente intento y cuántos quedan. Lo mismo dicen `{{terminal}} webhook entrega`, `webhook_deliveries` por MCP y la API (`error`, `hint`, `next_attempt_at`, `attempts_left`).

| Lo que pasa | Qué hace jighub |
|---|---|
| Contestas `2xx` en menos de 10 segundos | La da por entregada |
| Otro código (también `3xx`: no sigue redirecciones), tardas más, el nombre no resuelve, falla el certificado o no puede conectar | Hasta 6 intentos: a los 30 s, 2 min, 8 min, 32 min y 2 h del anterior |
| Contestas `429` o `503` con `Retry-After` (segundos o fecha HTTP) | Espera lo que pides si es más que lo que tocaba, hasta 2 h 8 min, sin alargar la vida total de la entrega (las esperas siguientes se acortan otro tanto) |
| Contestas `410` | No reintenta y pausa el webhook en el acto |
| 5 entregas seguidas agotan sus intentos | Pausa el webhook; el motivo dice la causa de la última |

Para volver a encenderlo, arregla el destino y pulsa **Reanudar** en la página del webhook, usa `{{terminal}} webhook editar <org/proyecto> <id> --encender` o manda `active: true` con `PATCH`. Lo que pasa mientras está pausado o apagado **no se guarda** como entrega y no se puede reenviar; los eventos de un proyecto se pueden recoger con `GET …/events`. Las que fallaron sí se reenvían, con **Reenviar las fallidas**, `{{terminal}} webhook reenviar-fallidas` o `redeliver-failed`. La entrega es «al menos una vez»: descarta las repetidas por `Jighub-Event-Id`.

**Si la firma no cuadra** (formato JSON):

- Usa el secreto entero, con `whsec_`, y comprueba que termine como dice la página del webhook.
- Calcula el HMAC de `<t>.<cuerpo>` con los bytes tal como llegan, sin leerlos como JSON y volver a escribirlos. Su tamaño es el `Content-Length` de las cabeceras enviadas. El cuerpo que enseña el historial lleva los mismos datos, pero no byte a byte.
- Acepta cualquiera de los `v1`: durante 24 horas tras rotar el secreto van dos.
- Si rechazas por antigüedad, revisa el reloj de tu servidor. Cada intento se firma con su hora.

## Historial

Cada webhook guarda 30 días de entregas (quien administra la instalación puede cambiar el plazo), con la respuesta del destino y las cabeceras del último intento (las enviadas, con la firma; las de tu respuesta, con lo que parezca una credencial tapado), y permite reenviar, una a una o, por la API (`redeliver-failed`), la terminal (`jh webhook reenviar-fallidas`) y MCP (`redeliver_webhook` con `failed`), las que no llegaron desde una fecha: 10 por vez, con las mismas comprobaciones que una suelta y con el webhook encendido. Tras 5 entregas seguidas que agotan sus reintentos se pausa solo y te avisa. La firma de las entregas JSON está en la [referencia de la API](/api/#webhooks).
