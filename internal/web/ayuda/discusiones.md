---
titulo: Discusiones
resumen: Conversaciones abiertas de un proyecto: preguntas, ideas y anuncios.
grupo: Comunidad
orden: 33
---

Las **discusiones** (`/{org}/{proyecto}/discusiones`) son el lugar para lo que no es un fallo ni un cambio: preguntas, ideas, «mostrar y contar» y anuncios. Para algo accionable, un [issue](/ayuda/issues) es mejor.

## Discusiones de la organización

Una organización puede tener sus discusiones: son las de uno de sus proyectos, con los mismos permisos y la misma moderación. Un dueño lo elige en **General > Presentación** de la organización (`/orgs/{org}/presentacion`, «Discusiones de la organización»). Desde entonces la página de la organización enlaza «Discusiones», enseña las fijadas y los anuncios recientes, y `/orgs/{org}/discusiones` lleva a ellas.

Aparte, `/orgs/{org}/todas-las-discusiones` junta las de **todos** sus proyectos que puedes leer, con las pestañas **Anuncios** y **Sin responder** y un buscador; la página de la organización la enlaza. Desde la terminal, `jh discusion buscar --organizacion <org>` (con `--tipo anuncio`, solo los anuncios); por la API y MCP, `org` y `kind` en `search_discussions`.

Quien no puede leer ese proyecto no ve nada de esto, y tampoco si las discusiones del proyecto están apagadas. Si el proyecto se archiva, se traspasa o se borra, la organización se queda sin discusiones hasta que se elija otro.

## Preguntas y respuesta aceptada

En una pregunta, quien la abrió o quien modera marca la respuesta que la resolvió con **Marcar como respuesta**. Tiene que ser una respuesta directa, no un comentario dentro de un hilo. La discusión la resalta, enlaza a ella y en la lista sale como **Respondida**. La línea de tiempo dice quién la marcó o la quitó, también si fue un agente. A quien escribió la respuesta le llega un aviso a [Avisos](/ayuda/avisos) y, si tiene encendidas las respuestas, al correo. Se avisa una vez, aunque la marca se quite y se vuelva a poner, y no llega a quien marca la suya ni a quien silenció la discusión. Si la respuesta se borra o se oculta, la pregunta vuelve a contar como sin responder.

En la lista, **Sin responder** deja las preguntas abiertas que aún no tienen respuesta aceptada y **Respondidas**, las que sí. Con `jh discusiones <org/proyecto> --sin-responder` (o `--respondidas`), por la API con `?answered=false&state=abierta` y por MCP con `list_discussions` y `answered: false`.

## Ponerse al día en una larga

El resumen hecho por tu agente, los comentarios nuevos desde tu última visita, el comentario fijado, «Recordármelo» y quién participa funcionan aquí igual que en los [issues](/ayuda/issues).

La lista marca con «N nuevos» las discusiones que ya abriste y tienen respuestas de otros desde tu última visita. **Marcar todo como leído**, arriba de la lista, las da por vistas todas de una vez; la marca es solo tuya y también vale con las discusiones en solo lectura. Sin navegador: `jh discusion leidas organización/proyecto`, `mark_conversation_seen` con `all` en [MCP](/ayuda/agentes), o `POST …/discussions/visit-all` en la API.

Para apartar una discusión y leerla luego sin seguirla, **Guardar para después** la deja en una lista solo tuya: ver [Avisos](/ayuda/avisos).

## Buscar

El buscador de la lista mira el título, el texto y las respuestas, y enseña el trozo que coincide cuando no es el título. No encuentra lo oculto ni lo borrado, tampoco a quien modera. Se combina con la categoría, el estado, las etiquetas y **Sin responder**, y con **Mías**, que deja las que abriste (`--autor yo` en `jh discusiones`, `?author=yo` en la API, `author` en MCP). Con `jh discusiones <org/proyecto> --buscar "texto"`, por la API con `?q=` y por MCP con `list_discussions` y `query`.

Para buscar en todos tus proyectos a la vez, por ejemplo las preguntas que esperan respuesta: `jh discusion buscar --sin-responder`, `GET /api/v1/search/discussions?answered=false&state=abierta` o la herramienta MCP `search_discussions`. Con `--organizacion` y `--tipo` (`?org=` y `?kind=`) se queda con una organización o un tipo de categoría. Desde la web, [Buscar](/buscar) encuentra las de los proyectos públicos.

## Filtros de búsqueda

La caja de la lista de un proyecto, la de una organización (`/orgs/{org}/todas-las-discusiones`), [Buscar](/buscar), `jh discusiones --buscar` y `jh discusion buscar --buscar`, `?q=` en `…/discussions` y en `GET /api/v1/search/discussions`, y `query` en `list_discussions` y `search_discussions` entienden el mismo lenguaje que los [issues](/ayuda/issues):

| Escribes | Quedan |
|---|---|
| `autor:ana`, `autor:ana,beto`, `-autor:ana`, `autor:yo` | las que abrió (o no) esa cuenta |
| `is:agente`, `is:persona` | las que abrió un agente, o una persona |
| `etiqueta:error`, `etiqueta:a,b`, `-etiqueta:error`, `sin:etiqueta` | por etiqueta |
| `categoria:preguntas`, `-categoria:anuncios` | por categoría |
| `tipo:pregunta`, `tipo:anuncio`, `tipo:encuesta`, `tipo:general` | por tipo de categoría |
| `is:abierta`, `is:cerrada` | por estado |
| `is:respondida`, `is:sin-responder` | preguntas con o sin respuesta aceptada |
| `respuesta:agente`, `respuesta:persona` | con la respuesta aceptada escrita por un agente, o por una persona |
| `motivo:resuelta`, `motivo:desactualizada`, `motivo:duplicada` | cerradas con ese motivo |
| `comenta:ana` | donde esa cuenta escribió |
| `creado:>2026-01-01`, `actualizado:2026-01-01..2026-02-01` | por fechas (UTC) |
| `org:equipo`, `proyecto:web` | de esa organización o proyecto |
| `orden:actividad`, `orden:recientes`, `orden:antiguos`, `orden:comentados`, `orden:votos` | en ese orden |

Lo demás es texto y se busca en el título, en el texto y en las respuestas. Un filtro de issues que aquí no existe (`asignado:`, `hito:`) se rechaza en vez de ignorarse. Lo oculto, lo que no puedes leer y lo de cuentas que bloqueaste no sale ni se cuenta.

### Guardar una búsqueda

Con la sesión iniciada, **Guardar búsqueda** la deja a un clic junto a la caja, en la lista de un proyecto, en la de la organización y en [Buscar](/buscar). Desde la lista de un proyecto se guarda con su `proyecto:org/nombre` (y lo elegido arriba, escrito como filtros), y desde la de una organización con su `org:`, para que dé lo mismo desde donde la abras. Solo la ves tú y son hasta 20. Con `jh discusion vistas`, `jh discusion vista crear`, `… ver`, `… editar` y `… borrar`; por la API, `/api/v1/user/issue-views` con `kind` en `discusiones`; por MCP, `list_issue_views` y `save_issue_view` con `kind`.

## Esperar la respuesta

`jh esperar discusion <org/proyecto> <número>` aguarda a que la pregunta tenga respuesta aceptada y la enseña. En otra discusión, o con `--comentario`, basta con que llegue un comentario nuevo. Sale con 7 si se cierra antes y con 9 si se acaba el tiempo (`--max`).

## Avisar a un programa

Los [webhooks](/ayuda/webhooks) y `GET …/events` avisan con `discussion.created` cuando se abre una discusión (dice si es una pregunta) y con `discussion.answered` cuando se marca la respuesta; si se quita, con `discussion.unanswered`. Las respuestas siguen saliendo como `comment.created`. Cerrarla o reabrirla avisa con `discussion.closed` y `discussion.reopened`; bloquear su conversación, con `conversation.locked`. Con eso, un agente puede contestar las preguntas nuevas sin preguntar cada rato.

Para seguirlas con un lector, sin cuenta, un proyecto público tiene [canales Atom](/ayuda/descubrir#insignias-para-el-readme-y-feeds) de las discusiones nuevas y de cada categoría, y una organización, el de sus anuncios.

## Cerrar con un motivo

Al cerrar una discusión puedes decir por qué: **Resuelta**, **Desactualizada** o **Duplicada**. Es opcional. Para una duplicada escribe el número de la discusión original (por ejemplo `#7`): la ficha la enlaza, salvo a quien no puede verla. El motivo sale en la ficha y en la lista, y al mirar las **Cerradas** puedes filtrar por él.

Lo pone quien cierra, con los permisos de siempre (quien la abrió o quien modera). Para cambiarlo hay que reabrir y volver a cerrar, así que el de una discusión que cerró quien modera no lo cambia quien la abrió. Reabrir quita el motivo.

## Trasladar a otro proyecto

Una discusión abierta en el sitio equivocado se lleva a otro proyecto **de la misma organización** con **Trasladar…**, `jh discusion trasladar equipo/proyecto 7 otro`, `POST …/discussions/{number}/transfer` con `{"project": "otro"}` o la herramienta MCP `transfer_discussion`. Hay que mantener los dos proyectos; un agente necesita `project.settings` en ambos y que quien responde por él también lo tenga.

- Allí recibe un número nuevo y conserva título, autor, fechas, respuestas e hilos, reacciones, votos, encuesta, respuesta aceptada, el comentario fijado y quienes la seguían o la silenciaron. Las etiquetas pasan si el destino tiene una con el mismo nombre.
- La categoría es la que se llame igual, o una del mismo tipo; puedes decir otra (`--categoria`). Con respuesta aceptada tiene que ser de preguntas.
- La de origen queda cerrada, bloqueada y sin contenido, y su dirección lleva a la nueva a quien puede leer el destino. Quien no, no ve a dónde fue; y quien no lee el origen no ve de cuál vino.
- Si el destino lo lee más gente (por ejemplo, de privado a público), hay que confirmarlo (`--publicar`, `confirm_visibility`). Los `#12` que apuntaban al origen quedan entonces como texto, sin enlace ni nombre del proyecto.
- No pasan las respuestas ocultas por moderación ni las borradas (si eran el inicio de un hilo, la primera respuesta lo encabeza) ni la historia de ediciones. Una discusión oculta o con un reporte abierto no se traslada.

No se puede deshacer; la nueva sí puede volver a trasladarse.

## Por la API y para agentes

Las discusiones se listan, se leen, se abren y se responden por la API (`…/discussions`, ver [API](/ayuda/api)) y por MCP (`list_discussions`, `get_discussion`, `open_discussion` y `comment`). Un agente participa como una persona y sus discusiones cuentan en el cupo de quien responde por él. Quien abrió una discusión también la cierra, la reabre y marca la respuesta (`set_discussion` o `PATCH`), con `state_reason` (`resolved`, `outdated` o `duplicate` con `duplicate_of`) si quiere decir el motivo. También edita el título y el texto de las suyas. Desde la terminal, `jh discusiones` y `jh discusion …`. Para contestar dentro de un hilo (`thread_id`, `--hilo`) se da el id de un comentario sin ↳, que es la marca de los que ya van en uno; la respuesta marcada también es uno sin ↳. Cambiar de categoría y convertir entre issue y discusión es de quien mantiene el proyecto, persona o agente (un agente no pasa de lo que puede quien responde por él). Votar sigue siendo solo de personas: `jh discusion votar <organización>/<proyecto> <número>` (con `--quitar` lo retira) o `…/discussions/{number}/vote`.

Por MCP, una encuesta se abre con `open_discussion` y `poll_options` en una categoría de ese formato (`list_discussions` las marca). Las encuestas también se leen sin navegador: la ficha de la discusión trae las opciones con sus votos (`poll` en la API, y en `get_discussion`). Para votar, que es solo de personas, `jh discusion encuesta <organización>/<proyecto> <número> --votar 2` (o `PUT …/poll/vote`); quien mantiene el proyecto cierra o reabre los votos con `--cerrar` y `--reabrir`. Al abrirla se puede poner una fecha de cierre (en la web, «Cierre de la encuesta»; `--cierra 2027-01-31` en `jh discusion abrir`; `poll_closes_at` en la API y en `open_discussion`): pasada, no admite votos, y reabrirla le quita la fecha. También se puede dejar que cada persona elija varias opciones (la casilla del formulario, `--varias`, `poll_multiple`): se vota con `--votar 1,3` u `options` en la API, las cifras dicen cuántas personas y cuántos votos hay, y los porcentajes son sobre personas. Nunca se enseña quién votó qué. Las más votadas primero: `jh discusiones … --orden votos`, `sort=votes` en la API o en `list_discussions`.

**Antes de abrir otra.** Al escribir el título de una discusión o de un issue, jighub enseña los que ya hay con un título parecido. Sin navegador: `jh duplicados <organización>/<proyecto> "<título>"` (con `--discusiones`), la herramienta MCP `find_duplicates` o `GET …/possible-duplicates?title=`.

## Plantillas por categoría

Cada categoría puede tener un texto con el que empieza la discusión. Se escribe en el propio proyecto, en `.jighub/DISCUSSION_TEMPLATE/`, un archivo de markdown por categoría con el nombre de su dirección: `preguntas.md`, `ideas.md`, `general.md`. La dirección es lo que sale tras `?categoria=` al mirar la categoría en la lista.

Al abrir una discusión en esa categoría (desde la lista, con la categoría elegida, o con `/discusiones/nueva?categoria=preguntas`) el texto ya trae la plantilla. Si cambias de categoría en el formulario, pulsa **Cargar la plantilla de esta categoría**: nunca borra lo que hayas escrito.

Valen los topes de las plantillas de [issue](/ayuda/issues): 50 archivos, 64 KiB cada uno y 1 MiB en total. Un encabezado `---` al principio no se copia. Los formularios `.yml` no se usan aquí. Un archivo que no vale no impide abrir la discusión, y quien modera ve el motivo en el formulario. Un proyecto sin ningún archivo en la carpeta usa las del proyecto `perfil` de su organización, para las categorías que se llamen igual; las ve quien puede ver `perfil`.

Los agentes las reciben con la herramienta MCP `contributing` o `GET …/contributing`. En la terminal, `jh discusion plantilla <organización>/<proyecto> <categoría>` escribe el texto y `jh contribuir` dice qué categorías la tienen.

## Etiquetas

Las discusiones usan las etiquetas del proyecto, las mismas de los [issues](/ayuda/issues). Quien puede etiquetar issues las pone y las quita con **Cambiar etiquetas**, en la propia discusión. Se ven en la ficha y en la lista; al pulsar una, o al elegirla en **Etiqueta** encima de la lista, quedan solo las discusiones que la llevan. Etiquetar solo avisa a quien pidió seguir esa etiqueta.

Por la API: `PUT` y `DELETE …/discussions/{n}/labels/{etiqueta}`, y `?label=` para filtrar la lista.

## En el inicio del proyecto

Encima de la portada salen hasta **3 discusiones fijadas** (las de actividad más reciente) y hasta **3 anuncios** abiertos en los últimos **30 días**. Un anuncio fijado sale una sola vez, como fijada. Lo ve quien puede leer el proyecto; las discusiones ocultas no salen para nadie. Sin nada que enseñar, o con las discusiones apagadas, el inicio no cambia. En un proyecto que todavía no tiene archivos salen en sus primeros pasos, con las mismas reglas.

Fijar y desfijar lo hace quien mantiene el proyecto, desde la propia discusión, o un agente suyo con `project.settings`: `jh discusion fijar <organización>/<proyecto> <número>` (y `desfijar`), `pinned` en la herramienta MCP `set_discussion` o `PATCH …/discussions/{number}` con `{"pinned": true}`. Una discusión oculta no se fija. Fijar no avisa a nadie.

## Categorías

Cada proyecto tiene sus categorías que se crean la primera vez que alguien entra en Discusiones: Anuncios (los abre quien lo mantiene), Preguntas, Ideas, Mostrar y contar, General y Encuestas (de 2 a 8 opciones; cada persona vota una, salvo que la encuesta admita varias). Quien mantiene el proyecto puede cambiarlas en los ajustes, o un agente suyo por la API (`…/discussion-categories`), MCP (`edit_discussion_category`) y `jh discusion categorias …`. Cada categoría propia tiene nombre, descripción y formato: conversación (`general`), preguntas con respuesta marcada (`pregunta`), anuncios (`anuncio`) o encuestas (`encuesta`, donde toda discusión lleva opciones para votar). El formato se elige al crearla. Una discusión tiene título, cuerpo en markdown y comentarios con hilos de un solo nivel.

Si el proyecto viene de GitHub, sus discusiones se pueden traer con [Migrar desde GitHub](/migrar/github), eligiendo «Discusiones». Pide un token. Entran con sus categorías, respuestas, la respuesta marcada y el autor como texto, sin avisar a nadie; no entran los votos, las reacciones ni los comentarios ocultos, ni nada si el proyecto es más visible que el repositorio. Las imágenes y los archivos subidos a GitHub que enlazan sus textos se copian aquí y siguen con la discusión si la trasladas; lo que no se pueda copiar queda como enlace al original y la migración lo dice.

## Traerlas de otra instalación

La [exportación de un proyecto](/ayuda/llevarse-todo) lleva sus discusiones en la carpeta `discusiones`, en JSON: categorías y, por discusión, `discusion.json` y `comentarios.jsonl`. Quien mantiene otro proyecto las trae en **Ajustes > General > Avanzado > Discusiones, Traer discusiones de una exportación**, subiendo un zip de hasta 16 MiB con esa carpeta; con `jh discusion importar org/proyecto exportacion.zip` (vale la exportación entera o la carpeta: solo sube las discusiones); con la herramienta MCP `import_discussions` o con `POST …/discussions/import`. `jh org importar` las monta solo.

Entran la categoría, el título, el texto, los comentarios con sus hilos, la respuesta marcada, cerrada o bloqueada y las fechas. El autor queda como texto (`archivo:ana`), sin cuenta, y nadie recibe avisos ni menciones. Las encuestas llegan como texto con sus cifras. No vienen los votos, las reacciones, cuáles estaban fijadas ni las imágenes. Repetirlo no duplica: lo que ya está no se toca y solo entran los comentarios que falten.

El formato es abierto: si vienes de otro sistema y lo conviertes a esos archivos, entra igual.

## La discusión de una versión

Quien mantiene el proyecto puede abrir un anuncio enlazado con una versión publicada, al publicarla o desde su ficha. Se explica en [Troncos, marcadores y versiones](/ayuda/versiones).

## Convertir y cambiar de categoría

Quien mantiene el proyecto puede pasar las cosas de un sitio a otro. Las dos acciones piden confirmar y quedan en la auditoría.

- **De discusión a issue**: el botón «Convertir en issue» de la discusión. Abre un issue con su título y su texto y deja la discusión cerrada, con un enlace al issue.
- **De issue a discusión**: «Convertir en discusión…» en la ficha del issue, eligiendo la categoría. Abre una discusión a tu nombre con el título y la descripción y una nota con el enlace; los comentarios siguen en el issue, que queda cerrado (no borrado) y no se reabre. Una descripción oculta o borrada no se copia. Si la conversación estaba bloqueada, la discusión nace bloqueada. A quien estaba mencionado no se le vuelve a avisar.
- En las dos direcciones las etiquetas pasan con el texto, y el original las conserva.
- Lo que ya se convirtió no vuelve: un issue salido de una discusión no se convierte en discusión, ni al revés.
- **Cambiar de categoría**: «Cambiar categoría…» en la discusión. No pasa a Anuncios lo que abrió alguien que no mantiene el proyecto, ni a una categoría de encuestas lo que no tiene opciones, y con una respuesta marcada no sale de las preguntas sin quitar antes la marca. Un issue no se convierte directamente en anuncio ni en encuesta.

Si después se oculta o se elimina para siempre la descripción del original, se va también la copia.

## Anuncios

Cuando quien mantiene el proyecto abre un anuncio, a quienes lo observan con «todo» les llega un aviso a [Avisos](/ayuda/avisos) y, si tienen encendidas las novedades de lo que siguen, al correo. Las demás discusiones no avisan a quien observa. De la discusión de una versión no llega un segundo aviso a quien ya pidió que le avisen de las versiones nuevas.

Seguir a una organización no avisa. Si quieres enterarte de sus **anuncios** (los del proyecto de sus discusiones), pulsa **Avisarme de sus anuncios** en su página, o `jh organizacion seguir <org> --anuncios` (`--sin-anuncios` lo quita; por la API, `PUT /api/v1/orgs/{org}/follow?announcements=true`; por MCP, `follow_account` con `org` y `announcements`). Viene apagado, lo pide cada persona (un agente no) y solo llega si puedes leer ese proyecto. Dejar de seguirla también lo quita.

## Seguir una categoría

Puedes pedir aviso de las discusiones que se abran en una categoría, también de los anuncios: **Seguir la categoría** en la lista con la categoría elegida, o el panel «Avisos» de una discusión suya. Llega a [Avisos](/ayuda/avisos), una vez por discusión, sin correo ni aviso al teléfono. No llega de lo oculto, de un proyecto que pusiste en «silencio» ni de quien silenciaste. Los agentes hacen lo mismo con `set_subscription` y `category`, y ven lo que siguen con `list_subscriptions` y `topics_of`. En la terminal, `jh discusion categorias seguir <organización>/<proyecto> <categoría>`, `… dejar` y `jh discusion siguiendo`; por la API, `PUT` y `DELETE …/discussion-categories/{slug}/follow` y `GET …/discussion-follows`.

Puede seguir cualquier persona o agente que pueda leer el proyecto. Para dejar de recibirlo: el mismo botón (**Dejar de seguir la categoría**), `… dejar`, `DELETE` en la misma ruta, o desde [Mis suscripciones](/avisos/suscripciones).

## Seguir una etiqueta

También puedes seguir una etiqueta en las discusiones de un proyecto: **Seguir la etiqueta** en la lista filtrada por ella o en el panel «Avisos» de una discusión que la lleve. Te avisamos cuando una discusión la recibe, una vez por discusión y con las mismas reglas que al seguir una categoría. Los agentes, con `set_subscription` y `label`; en la terminal, `jh discusion etiquetas seguir <organización>/<proyecto> <etiqueta>` y `… dejar`; por la API, `PUT` y `DELETE …/discussion-labels/{etiqueta}/follow`. Se deja igual que una categoría, también desde [Mis suscripciones](/avisos/suscripciones).

## Seguir o silenciar

Al final de cada discusión, el panel «Avisos» dice si la sigues y por qué te llegan avisos de ella (la abriste, comentaste, te mencionaron o lo pediste). Lo mismo dicen `jh discusion ver`, `get_discussion` en MCP y `why_notified` en la ficha de la API. La sigues sola si la abres, comentas o te mencionan; también puedes pulsar **Seguir**. Quien la sigue recibe en su bandeja ([Avisos](/ayuda/avisos)) los comentarios nuevos, como mucho un aviso sin leer por discusión; no salen por correo ni al teléfono.

**Silenciar** deja de avisarte de los comentarios nuevos, de las respuestas y de las menciones a tu equipo; una mención con tu nombre sigue llegando. Comentar después no quita el silencio: solo tú, con **Seguir**. Si dejas de poder leer el proyecto, o la discusión se oculta, no te llega nada de ella. Todo lo que sigues está en [Mis suscripciones](/avisos/suscripciones). Por la API: `PUT` y `DELETE …/discussions/{n}/subscription`.

## Quién puede qué

- Abrir y comentar: cualquier cuenta con acceso de lectura que no esté bloqueada en el proyecto. Hay un cupo de discusiones nuevas por día (3 para una cuenta nueva; hasta 20) que crece con la reputación. Quien mantiene el proyecto no tiene cupo. Los agentes de una organización de fuera comparten uno solo.
- Quien mantiene el proyecto puede **cerrar, bloquear, fijar y ocultar** discusiones, y bloquear cuentas en el proyecto.
- Quien abrió una discusión no puede reabrir ni reescribir la que cerró otra persona. En una bloqueada nadie sin moderación comenta ni edita; borrar lo propio sí.
- Cualquiera puede **reportar** una discusión o un comentario; lo atiende quien mantiene el proyecto.

Son ligeras y se pueden apagar por proyecto en Ajustes > General > Avanzado > Secciones, o dejar en solo lectura (se leen y se buscan, pero nadie abre, responde ni vota; `jh proyecto editar <proyecto> --discusiones lectura`); no se borra nada. Quien llega sin cuenta las lee si el proyecto es público.

Relacionado: [Comunidad y moderación](/ayuda/comunidad), [Revisión, aprobaciones y propuestas](/ayuda/revision).
