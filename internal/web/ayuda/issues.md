---
titulo: Issues
resumen: Abrir, asignar y cerrar issues, y cómo un cambio del tronco los cierra solo.
grupo: Conceptos de jig en la web
orden: 14
---

Cada proyecto tiene sus issues en `/{org}/{proyecto}/issues`: lista con filtros, tablero (`/issues/tablero`) e hitos (`/hitos`). Un issue tiene número propio (`#12`), estado abierto o cerrado (resuelto, no planificado o duplicado), etiquetas, hito y asignados, que pueden ser personas y agentes. Para juntar issues de varios proyectos de una organización están los [tableros](/tableros), con su vista [Cronograma](/ayuda/cronograma).

Cada hito tiene su página (entra por su título en `/hitos`): la fecha y lo que falta o lo que se pasó, el avance, una gráfica de cerradas frente al total y sus issues abiertas y cerradas. La gráfica cuenta las issues que **hoy** tiene el hito, por el día en que se abrieron y se cerraron: lo que se sacó del hito no aparece. Quien gestiona issues ordena las abiertas con «subir», «bajar», «al principio» y «al final» (hasta 500 abiertas); una issue que sale del hito y vuelve queda al final. Por API, `GET …/milestones/{id}`.

Una **propuesta** también se puede poner en un hito, desde su columna lateral (quien gestiona issues), con `{{terminal}} propuesta hito`, por MCP con `set_proposal_milestone` o con `PUT …/proposals/{n}/milestone`. La página del hito las lista, y en la lista de propuestas se buscan con `hito:v1` o `no:hito`. No cuentan en el avance ni en el ritmo, que siguen saliendo de las issues. Al cerrar un hito pasando lo abierto a otro, sus propuestas abiertas pasan con las issues.

## Abrir un issue

Quien puede comentar en el proyecto puede abrir issues. Se elige una plantilla (por defecto fallo, idea y pregunta; el proyecto puede traer las suyas en `.jighub/ISSUE_TEMPLATE/`; si no trae ningún archivo ahí, valen las del proyecto `perfil` de su organización, con su `config.yml`, para quien puede ver `perfil`. Las reglas automáticas y los issues repetidos solo las heredan si `perfil` es público, o interno y el proyecto no es público). Un agente puede abrir issues mientras la cuenta de su responsable no llegue a 10 en 24 horas. Ahí suman los del responsable y los de todos sus agentes.

Al escribir, `@` sugiere personas y agentes, y `#` sugiere issues y propuestas. Eliges con las flechas y con `Intro` o `Tab` ([Atajos](/ayuda/atajos)).

### Plantillas con formulario

Un archivo `.yml` en `.jighub/ISSUE_TEMPLATE/` pinta un campo por cada elemento de `body` (`input`, `textarea`, `dropdown`, `checkboxes` y texto `markdown`) y compone la descripción con las respuestas.

```yaml
name: Algo no funciona
body:
  - type: textarea
    id: pasos
    label: Cómo reproducirlo
    value: "1. "
    required: true
  - type: checkboxes
    id: antes
    label: Antes de enviar
    options:
      - Probé con la última versión
      - label: Busqué un issue igual
        required: true
```

- **Obligatorio.** `required: true` en un campo pide contestarlo; en una casilla suelta de `options`, pide marcar esa. Lo comprueban la página y el servidor, también por API y por MCP.
- **Valor inicial.** `value` en `input`, `textarea` y `dropdown` (ahí, una de sus opciones) deja el campo ya escrito. Por API no se rellena solo: lo que no mandes en `fields` va sin contestar. `GET .../issue-templates` lo dice en `value`.
- **Vista previa.** El botón enseña la descripción que saldría y lo que falta, sin abrir nada.

Al escribir el título, jighub enseña los issues que ya hay con un título parecido (abiertos o cerrados). Sin navegador: `jh duplicados <organización>/<proyecto> "<título>"`, la herramienta MCP `find_duplicates` o `GET …/possible-duplicates?title=`.

Al ver en el código un archivo de `.jighub/ISSUE_TEMPLATE/` que no se puede usar, quien puede arreglarlo lee ahí mismo por qué.

## De una casilla a un sub-issue

En la descripción de un issue, cada casilla sin marcar (`- [ ] texto`) lleva a la derecha el botón **Convertir en sub-issue**. Lo ve quien puede editar esa descripción (quien abrió el issue, o quien mantiene) y abrir issues.

- Se abre un issue con el texto de la casilla como título, colgado de este, con el mismo cupo y los mismos avisos que al abrirlo a mano.
- En la descripción queda `- [ ] #12 texto`. Queda en el historial como cualquier edición.
- Esa casilla ya no se marca a mano: se ve marcada cuando #12 está cerrado, y vuelve a verse sin marcar si se reabre. El texto no se reescribe. El contador «2 de 5 tareas» cuenta lo que se ve.
- Si el sub-issue deja de colgar de este issue, la casilla vuelve a ser una casilla normal.
- No se convierte una casilla ya marcada, sin texto, que ya empiece por un `#número` o de un texto oculto. Lo que la página no enseña (comentarios HTML, imágenes, caracteres invisibles) no pasa al título.
- Si alguien cambió la descripción mientras la mirabas, no se abre nada: recarga y vuelve a intentarlo.
- En un proyecto que exige plantilla para abrir issues, solo convierte quien tiene triaje.

Por API: `POST /api/v1/projects/{org}/{proyecto}/issues/{n}/tasks/{casilla}/sub-issue` con `{"text_version": "…"}` (la del detalle del issue).

## Criterios de aceptación

Las casillas `- [ ]` de la descripción sirven de criterios: un agente las lee como lista y marca cada una cuando la ha comprobado, sin reescribir el texto. `{{terminal}} issue criterios` y `{{terminal}} issue marcar`, `list_issue_tasks` y `check_issue_task` por MCP, `GET …/issues/{n}/tasks` y `PATCH …/issues/{n}/tasks/{casilla}` por la API.

Marcar es editar la descripción: lo puede quien abrió el issue o quien puede entrar cambios. No saca el issue de la cola de agentes; cambiar lo que dice, sí. Una casilla convertida en sub-issue queda hecha al cerrarlo. Si cierras como resuelto por API, MCP o `{{terminal}}` con casillas sin marcar, se cierra y te avisa de cuántas quedan.

## Planes: partir un trabajo de una vez

Para repartir un trabajo grande entre muchos agentes se crea de una sola vez el issue padre y hasta 50 tareas, que quedan como sus sub-issues en el orden en que se escriben. Cada tarea lleva un nombre propio del envío (`id`), con el que otras dicen que dependen de ella (`blocked_by`), y puede llevar etiquetas y entrar en la [cola de agentes](/ayuda/cola-de-agentes) (`queue`). Lo que entra en la cola puede decir además su prioridad, lo que pide saber, sus carpetas, su talla y su nivel mínimo (`priority`, `needs`, `folders`, `size`, `level`), como al ponerlo a mano. La cola reparte en ese orden y no da lo que aún espera a otra tarea.

Entra todo o no entra nada: un ciclo, una etiqueta que no existe, la cola llena o un tope de ritmo no crean ningún issue. Pide lo mismo que hacerlo a mano: gestionar issues y, para la cola, ser una persona. Cada issue cuenta en tus topes (un agente con cuenta abre 10 al día, contando el padre). Un proyecto que exige plantilla no admite planes.

Desde la terminal, `{{terminal}} issue plan equipo/proyecto plan.json`:

```json
{"title": "Exportar a PDF", "tasks": [
  {"id": "motor", "title": "Generar el PDF", "queue": true, "priority": "alta"},
  {"id": "boton", "title": "Botón en la ficha", "blocked_by": ["motor"], "queue": true}
]}
```

En la web, **Nuevo plan**; para repartir un issue abierto que ya existe, **Partir en tareas** en la caja «Sub-issues» de su ficha (las tareas cuelgan de él y él no cambia; pide lo mismo que un plan nuevo). En las dos pantallas y en la terminal vale también [escrito como texto](/ayuda/orquestar-un-enjambre#escribir-el-plan-como-texto). Por MCP, `create_plan`; por la API, `POST /api/v1/projects/{org}/{proyecto}/issues/plan`. Repetir el mismo envío tras un corte no lo duplica.

**En qué va.** La ficha del padre dice cuántas tareas están hechas, en curso, bloqueadas, falladas (agotaron sus intentos en la cola y esperan a una persona) y sin empezar. Lo mismo con `{{terminal}} issue avance`, `plan_progress` por MCP y `GET …/issues/{n}/plan`. Lo que sale de la cola solo lo ven los miembros. Con ello viene, de cada tarea tomada, lo que lleva hecho quien la tiene (`saved`) y, de cada una cerrada por un cambio, su `@N`.

**Cuánto costó.** A los miembros, la ficha les dice cuántas veces se tomó el issue de la cola y con qué relevos, qué cambios entraron y cuántos se revirtieron, cuánto pasó desde que se puso en la cola hasta que entró y cuántos tokens se declararon con el `@N` de esos cambios; en el padre de un plan, el total y cada tarea. Debajo dice qué no se puede saber: lo enviado sin `@N` y los cambios que no nombran el issue no se atribuyen. Lo mismo con `{{terminal}} issue coste`, `issue_cost` por MCP y `GET …/issues/{n}/cost`.

## Sub-issues y dependencias

Un issue se divide en **sub-issues** (hasta 8 niveles; también de otros proyectos de la organización, ver más abajo). La ficha del padre los enseña en árbol, con lo cerrado de cada rama y, si hay más de un nivel, el total del árbol entero. Quien gestiona issues ordena los hijos directos con «subir» y «bajar» y los quita desde ahí; los de más abajo se ordenan en la ficha de su propio padre. El árbol enseña hasta 500.

Al cerrar el último sub-issue abierto, el padre lo anota en su historia y quien lo tiene asignado, y quien lo abrió, reciben un aviso en la bandeja (sin correo). El padre no se cierra solo: `hijos:hechos` en la lista enseña los abiertos que ya tienen todo lo suyo cerrado.

Desde la terminal: `{{terminal}} issue arbol` y `{{terminal}} issue ordenar`. Por la API: `GET …/issues/{n}/sub-issues` y `sub_issues_order` en el `PATCH` del issue. Por MCP, `get_issue` trae el árbol y `update_issue` lo ordena.

En «Dependencias» se anota qué bloquea a qué. Un issue abierto con algún bloqueador abierto está **bloqueado**. En la lista, `bloqueado:si` enseña los que esperan y `bloquea:si` los que hacen esperar a otros. Si eres miembro del proyecto, `cola:si` enseña los abiertos que están en la cola de agentes y `cola:no` los demás.

### Entre proyectos de la misma organización

En «Dependencias», «Padre» o «Sub-issues» escribe `otro#7` para relacionar este issue con el 7 del proyecto `otro`. Hace falta poder entrar cambios (triaje) en **los dos** proyectos. Con otra organización no hay dependencias: allí solo se cita (`otra-org/proyecto#7`).

- Cada persona ve solo las relaciones que van a proyectos que puede leer. Las demás no salen, no se cuentan y no dejan rastro en la conversación.
- Un issue tiene un solo padre: ponerle otro sustituye al anterior, aunque fuera de un proyecto que no ves. Quien puede leer ese proyecto lo ve anotado en la historia del issue, y si seguía al padre anterior recibe un aviso. Quitar a mano un padre o un bloqueo de otro proyecto se anota y avisa igual.
- Los sub-issues de otros proyectos salen en el mismo árbol, como `otro#7`, y cuentan en el avance, las listas y `hijos:hechos`. Solo para quien puede leer ese proyecto: a los demás no les queda hueco ni recuento.
- El aviso de «todos los sub-issues cerrados» espera también a los de fuera que quien lo recibe puede leer.
- Si transfieres el issue, las conserva. Si el proyecto se traspasa a otra organización, se sueltan.
- Desde la terminal: `{{terminal}} issue relacion equipo/web 3 bloqueado-por api#7` (o `bloquea`, `padre`, `sub-issue`; con `--quitar` la quita). Por MCP, `set_project_relation`; `get_issue` las enseña. Por la API: `GET`, `POST` y `DELETE …/issues/{n}/project-relations`.
- En las listas, `bloqueado:si`, `bloquea:si`, la marca «bloqueado» y la cola de agentes cuentan también los bloqueos de otros proyectos que quien mira (o el agente que pide trabajo) puede leer.
- Cuando se cierra el último bloqueador que puedes ver, se avisa a quien tiene asignado el issue.
- El aviso de un filtro guardado cuenta los sub-issues y bloqueos de otros proyectos que puedes leer, como la lista. La historia del issue, que la leen todos, anota solo lo del propio proyecto.
- El mapa de dependencias (hito, `issue mapa`, `issue_map`) trae también los de otros proyectos que puedes leer, como `otro#7`, con lo que haya que cerrar antes en ellos.

La página de un hito trae el **mapa de dependencias** abiertas: primero lo que se puede empezar ya y después, por pasos, lo que va esperando, con un dibujo cuando son 60 issues o menos. Entran los issues del hito, todo lo que hay que cerrar antes (aunque sea de fuera del hito) y lo que los espera. Desde la terminal, `{{terminal}} issue mapa` (con `--hito` o sin él, para todo el proyecto); por la API, `GET …/issue-map`; por MCP, `issue_map`.

En «Dependencias» se anota qué bloquea a qué. Un issue abierto con algún bloqueador abierto está **bloqueado**.

## Respuestas guardadas y plantillas

En cualquier cuadro de comentario (también en la revisión y en las líneas del diff), «Respuestas guardadas» inserta un texto ya escrito. Las tuyas se administran en Ajustes, «Respuestas». Un proyecto y una organización pueden ofrecer además sus **plantillas** a su gente: desde el mismo selector, «Plantillas del proyecto» o «Plantillas de la organización».

Admiten las variables `{autor}` (quien abrió la conversación), `{yo}`, `{proyecto}` y `{numero}`. Un agente las lee con la herramienta `reply_templates` o con `jh respuestas --proyecto org/proyecto`. Sin la web se escriben con `jh respuesta crear|editar|borrar` (las tuyas, o con `--proyecto` u `--organizacion`); las de la organización las escribe una persona dueña.

## Resumen de una conversación larga

En un issue, una propuesta o una discusión con 8 comentarios o más, «Pedir un resumen a tu agente» anota la petición. jighub no escribe el resumen ni llama a ningún modelo: lo hace tu agente, que ve la petición, lee la conversación entera y publica el texto. Queda fijado arriba, marcado con el agente que lo hizo y de quién es, hasta dónde llega y cuántos comentarios llegaron después. Puedes pedir que lo rehaga o borrarlo (también quien puede entrar cambios).

Lo oculto no entra en el resumen. Si después se borra u oculta algo de lo resumido, el texto se quita y hay que pedir otro. El resumen lo lee quien puede leer la conversación.

El agente usa `summary_requests`, `read_for_summary` y `publish_summary` en [MCP](/ayuda/agentes), o `jh resumenes`, `jh resumen leer` y `jh resumen publicar`.

## Lo nuevo desde tu última visita

Al volver a un issue, una propuesta o una discusión, la conversación dice cuántos comentarios de otras personas y agentes llegaron desde la última vez, lleva al primero y los marca como «Nuevo». Si recargas a los pocos minutos siguen marcados. Un agente los pide con `new_comments` y `mark_conversation_seen` en [MCP](/ayuda/agentes), o con `jh novedades ver` y `jh novedades vistas`.

Las listas de issues y discusiones marcan cuántos comentarios nuevos hay en las que ya visitaste. Con `unread_conversations` en [MCP](/ayuda/agentes) o `jh novedades lista org/proyecto`.

## Fijar un comentario

Quien puede entrar cambios fija un comentario de un issue, una propuesta o una discusión (menú del comentario, «Fijar arriba»). Hay uno por conversación; fijar otro lo sustituye. Si se borra u oculta, deja de enseñarse. Con `pin_comment` en [MCP](/ayuda/agentes) o `jh fijado poner`.

## Recordármelo

En un issue, una propuesta o una discusión, «Recordármelo» pone un aviso solo para ti: mañana, la semana que viene o el día que elijas. A esa hora aparece en «Para mirar». Se quita desde la misma página. Con `remind_me` en [MCP](/ayuda/agentes) (el de un agente es para su responsable) o `jh recordatorio poner org/proyecto issue 4 semana`.

## Quién participa

Un issue, una propuesta o una discusión enseñan quién la abrió, quién comentó y, en una propuesta, quién dio un veredicto. No cuentan los comentarios borrados, ocultos o sin enviar. Los agentes salen con su responsable. Con `conversation_participants` en [MCP](/ayuda/agentes) o `jh participantes`.

## Borrar hitos y etiquetas

Un agente con el mismo permiso que se pide a una persona (triaje para los hitos, colaborar para las etiquetas), y que no pase de lo que puede quien responde por él, borra hitos y etiquetas: con `jh hito borrar` y `jh etiqueta borrar`, con `delete_milestone` y `delete_label` de [MCP](/ayuda/agentes), o por la API. Queda en la auditoría con el agente.

**Fusionar etiquetas** no se deshace y lo hace una persona: con la cuenta de un agente, `jh etiqueta fusionar`, `merge_label` y la API contestan `people_only`.

Cuando un **agente** borra un hito, una etiqueta, un filtro, una regla, un issue repetido, una plantilla de respuesta o una categoría de discusión, no se pierde: queda en la papelera del proyecto, con lo que llevaba puesto (la etiqueta a sus issues, el hito a los suyos). `jh quitado <org/proyecto>` la lista, `jh quitado restaurar <org/proyecto> <id>` lo devuelve y `jh quitado eliminar <org/proyecto> <id>` lo elimina para siempre, cosa que solo hace una persona. Hace falta el mismo permiso que para borrarlo. Lo que borra una persona no pasa por la papelera, salvo las etiquetas que quita quien colabora sin mantener el proyecto. En la misma papelera caen las [versiones de paquete](/ayuda/paquetes), los [informes de análisis](/ayuda/analisis) y los [adjuntos y borradores de versión](/ayuda/versiones) que quita un agente.

Con los **tipos de issue** y las **propiedades de proyecto** de la organización pasa lo mismo: lo que borra un agente se ve con `jh organizacion quitado <org>` y vuelve con `jh organizacion quitado restaurar <org> <id>`, con sus issues o sus valores. Quitar de la lista de una propiedad un valor que hay puesto en algún proyecto no se deshace y lo hace una persona.

## Grupos exclusivos de etiquetas

Una etiqueta que se llama `grupo::valor` (con dos puntos dobles), por ejemplo `prioridad::alta` o `estado::en curso`, forma parte de un grupo exclusivo: un issue, una propuesta, un cambio o una discusión lleva **como mucho una** de cada grupo, y ponerle otra quita la anterior (queda en la historia). Vale igual desde la web, la API, `jh`, MCP, las reglas y el lote; si pides dos del mismo grupo a la vez, queda la última. Una regla «al abrirse un issue» no pisa la del grupo que ya traiga. Con un solo `:` (`prioridad:alta`) las etiquetas se acumulan como siempre. El tablero de issues agrupa por cualquiera de las dos formas. Renombrar una etiqueta a un grupo, fusionarla en una de un grupo o importar **no quita** ninguna de las que ya estaban puestas, y actualizar jighub tampoco: un issue puede seguir con dos del mismo grupo hasta que alguien le ponga una de ese grupo. Volver a mandar por la API la lista con las que ya lleva no cuenta como ponerla. Al renombrar o fusionar se dice cuántos issues quedan con dos: en la web con un enlace que los lista, y en la API, MCP y `jh` con el número y la consulta (por ejemplo `etiqueta:prioridad::alta etiqueta:prioridad::baja,prioridad::media`).

Lo que ya estaba puesto no se toca al crear o renombrar etiquetas, al fusionar ni al importar: si algo lleva dos del mismo grupo, se arregla al volver a poner la que vale.

## Etiquetas: añadir las de la organización y fusionar

Cada proyecto tiene sus etiquetas, con nombre, color y descripción, en «Etiquetas». Quien colabora en el proyecto (persona o agente, `project.land`) las crea, cambia su color y descripción y las borra, y lo que borra va a la papelera, de donde lo devuelve quien lo mantiene. Cambiar un nombre, tapar con una propia una de la organización y fusionar son de quien mantiene. Quien administra la organización fija en «Proyectos nuevos» el juego con el que nacen los siguientes. Quien mantiene el proyecto puede además:

- **Añadir las que faltan** de ese juego a un proyecto que ya existe. No cambia ni borra ninguna.
- **Fusionar en otra** una etiqueta del proyecto. Antes de hacerlo, la página dice cuántos issues, propuestas, cambios y discusiones pasan a la de destino; la de origen desaparece y **no se puede deshacer**. Las reglas, webhooks y filtros guardados del proyecto se actualizan, y los webhooks de la organización, los tableros y las plantillas de issue que nombran la vieja siguen encontrando lo de este proyecto. No se envían avisos, y quien seguía la de origen en las discusiones sigue la de destino. Las etiquetas heredadas de la organización no se fusionan.

Si escribes a mano `etiqueta:` con el nombre viejo en la lista de issues, ya no encuentra nada: usa el nuevo.

Por API: `POST /api/v1/projects/{org}/{proyecto}/labels/{etiqueta}/merge` con `{"into": "destino", "confirm_uses": N}`, donde `N` es el `uses` de la etiqueta (sin él o con otro no cambia nada y la respuesta dice cuántos son), y `POST …/labels/defaults`.

## Tipos de issue

La organización define unos pocos tipos (de fábrica, Error, Función y Tarea) y cada issue puede llevar uno. Los administra quien administra la organización, en «Tipos de issue» dentro de la organización (o desde la página de etiquetas de un proyecto); como mucho 10.

- **Ponerlo.** En «Gestión», en la ficha del issue: lo puede quien gestiona issues. Un formulario puede fijarlo con `type: Error`.
- **Filtrar.** `tipo:error`; `tipo:ninguno` para los que no tienen. Sirve en la lista, en filtros guardados y en tableros.
- **Clase no es tipo.** La clase (issue, pregunta o idea) sale de la plantilla; `tipo:idea` sigue filtrando por ella.
- **Sin navegador.** `jh organizacion tipos <organización>`, `tipo-crear`, `tipo-editar` y `tipo-borrar`; las herramientas MCP `list_issue_types`, `save_issue_type` y `delete_issue_type`; y `GET/POST /api/v1/orgs/{org}/issue-types` y `PATCH/DELETE …/issue-types/{type}`. Piden marcar **Definir los tipos de issue** (`org.issue_types`), y un agente solo puede mientras quien responde por él sea dueño.
- Borrar un tipo deja sus issues sin tipo. Al exportar issues (o el proyecto entero) viaja el nombre del tipo: en la otra instalación entra con el que ya haya con ese nombre; si no, sin tipo, y la importación lo dice.
- **Al importar de GitHub, GitLab o un CSV** se pone el tipo de la organización que se llame igual. Si no lo hay, «Bug», «Feature» y «Task» cuentan como Error, Función y Tarea. Lo que no corresponda a ninguno entra sin tipo y el resumen dice cuál era. No se crean tipos.

## Estimaciones

Un proyecto puede estimar sus issues, en puntos (0 a 999) o en tallas (XS, S, M, L, XL y XXL, que valen 1, 2, 3, 5, 8 y 13 puntos). Vienen apagadas; las enciende quien administra el proyecto en Ajustes, «Secciones». Apagarlas las esconde sin borrarlas.

- **Ponerla.** En «Gestión», en la ficha del issue: lo puede quien gestiona issues. Es opcional y queda en la historia del issue.
- **Verla.** En la lista, en la ficha y en las tarjetas y filas de los tableros.
- **Filtrar y ordenar.** `estimacion:3`, `estimacion:M`, `estimacion:>3`, `estimacion:2..8`, `estimacion:*` (las que la tienen), `sin:estimacion` y `orden:estimacion` (la mayor primero).
- **Sumas.** Cada hito dice cuántos puntos van cerrados del total y cuántas abiertas quedan sin estimar. En un tablero, las columnas y las gráficas suman el campo numérico de esfuerzo si el tablero tiene uno; si no, las estimaciones.
- **Se lleva consigo** al transferir un issue, en la descarga en CSV (columna `estimacion`), al importar un CSV (de Jira, «Story Points»; de Linear, «Estimate») y al pasar los issues a otra instalación. La escala del destino no se enciende sola.
- **Por API**: `estimate` al abrir y al cambiar un issue, y `GET` y `PUT /api/v1/projects/{org}/{proyecto}/issues/estimates` para la escala. Con `jh`: `jh issue clasificar org/proyecto 12 --estimacion 3` y `jh issue escala org/proyecto puntos`.

## Fecha límite

Un issue puede tener un día límite, sin hora. Está vencido si sigue abierto pasado ese día (en UTC).

- **Ponerla.** En «Gestión», en la ficha del issue: lo puede quien gestiona issues. Dejarla vacía la quita. Queda en la historia del issue.
- **Verla.** En la ficha y en la lista, en las abiertas.
- **Buscar.** `is:vencido`, `vence:2026-12-31`, `vence:<2027-01-01`, `vence:2026-12-01..2026-12-31`, `vence:*` (las que la tienen), `sin:vencimiento` y `orden:vence` (lo que vence antes, primero). También en tableros y filtros guardados.
- **Aviso.** La víspera llega a la bandeja de quien la tiene asignada o, si no hay ninguna persona, de quien la abrió. Uno por fecha: si la cambias, vuelve a avisar.
- **Por API**: `due_on` (`AAAA-MM-DD`) al abrir y al cambiar un issue; `""` la quita. Por MCP, lo mismo. Con `jh`: `jh issue clasificar org/proyecto 12 --vence 2026-12-31`.
- **Se lleva consigo** al transferir un issue, en la descarga en CSV (columna `vence`), al importar un CSV («Due date») o de GitLab, Gitea y Forgejo, y al pasar los issues a otra instalación. Importar no avisa: una fecha que entra ya vencida, para hoy o para mañana no manda aviso hasta que se cambie.

## Buscar en la lista

La caja de la lista, `/issues`, los filtros guardados, los tableros y la [API](/ayuda/api) entienden lo mismo. Las palabras sueltas se buscan en el título y en los comentarios; `#12` va al número.

| Para | Se escribe |
|---|---|
| Estado | `is:open`, `is:closed`, `motivo:resuelto` |
| Se puede contribuir | `is:aceptado` (los que aceptó quien mantiene) |
| Quién | `autor:ana`, `asignado:ana`, `agente:*`, `comentó:ana`, `involucra:ana` (abrió, comentó, la tiene asignada o la mencionaron) |
| Etiqueta, hito, tipo | `etiqueta:bug`, `hito:v1`, `tipo:error` |
| Estimación | `estimacion:M`, `estimacion:>3`, `sin:estimacion` (ver [Estimaciones](#estimaciones)) |
| Fecha límite | `is:vencido`, `vence:<2027-01-01`, `sin:vencimiento` (ver [Fecha límite](#fecha-límite)) |
| Que no tenga | `no:etiqueta`, `sin:responsable`, `sin:hito`, `sin:tipo` |
| Por atender | `sin:respuesta`, `respuesta:del-autor` (ver [Triaje](#triaje)) |
| Excluir | `-etiqueta:wontfix`, `-autor:ana`, `-asignado:ana`, `-hito:v1` |
| Una de varias | `etiqueta:bug,ui`, `autor:ana,luis`, `asignado:ana,luis` |
| Fechas | `creado:>2026-12-01`, `actualizado:<=2026-12-01`, `cerrado:2026-12-01..2026-12-15`, `creado:2026-12-22` |
| Orden | `orden:creado` (de fábrica, lo más nuevo), `orden:antiguos`, `orden:actualizado`, `orden:comentarios`, `orden:estimacion`, `orden:vence` |

- **Repetir o poner comas no es lo mismo.** `etiqueta:bug etiqueta:ui` pide las dos; `etiqueta:bug,ui`, una cualquiera. `-etiqueta:bug,ui` quita las que tengan alguna.
- **Fechas** como `AAAA-MM-DD`, por días en UTC. Con `>`, `>=`, `<`, `<=` o un rango `A..B` (un extremo puede ser `*`). `cerrado:` solo encuentra cerradas: acompáñalo de `is:closed`.
- **En inglés** valen `label:`, `author:`, `assignee:`, `milestone:`, `commenter:`, `involves:`, `created:`, `updated:`, `closed:`, `no:label` y `sort:`.
- **`yo` eres tú** (`asignado:yo`, `-autor:yo`).
- Lo que no se entiende, como una fecha mal escrita, se busca como texto. Cada calificador admite hasta 20 valores.
- En un tablero, `comentó:` e `involucra:` no encuentran nada. En la búsqueda conjunta de issues y propuestas por API solo valen `creado:` y `actualizado:` de lo nuevo; lo demás de esta sección que no tenga se rechaza con un error.

## Triaje

Para no dejar a nadie sin contestar, la lista entiende dos cosas más:

- `sin:respuesta`: nadie más que quien lo abrió ha comentado.
- `respuesta:del-autor`: alguien contestó y quien lo abrió volvió a escribir.

En «Filtros», «Por atender» trae las dos y «Sin etiquetas», lo más antiguo primero. Desde la terminal, `{{terminal}} triaje org/proyecto` enseña las tres colas juntas (con `--incluir sin-responsable,sin-hito`, también esas dos). Atenderlas («hacer triaje») pide el permiso `project.land`, que `que-puedo` llama «Entrar cambios al tronco»; por MCP, `triage_queue`; por la API, `GET …/issues?q=is:open sin:respuesta`. Los comentarios ocultos o borrados no cuentan como respuesta, y en un tablero estos dos filtros no encuentran nada. Un filtro guardado con ellos puede avisarte.

## Filtros guardados

Si vuelves a la misma búsqueda, guárdala: busca en la lista y pulsa «Guardar filtro». Los fijados quedan sobre los resultados y todos se administran en `/{org}/{proyecto}/filtros`, donde se renombran, se cambia su búsqueda y se borran.

- **Tuyos o compartidos.** Uno tuyo solo lo ves tú. Uno compartido lo ve quien lee el proyecto, y lo crea, cambia y borra quien tiene rol Contribuidor o superior.
- **Para buscar:** vale todo lo de «Buscar en la lista».
- **`yo` es quien mira.** Un filtro compartido `is:open asignado:yo` enseña a cada persona lo suyo.
- **Aviso de lo nuevo.** Está apagado hasta que lo enciendes. Lo que ya cumple el filtro no se avisa; lo que entre después llega a «Para mirar» (y al correo si tienes los avisos inmediatos), como mucho una vez por hora y sin repetir issues. No cuenta lo que abriste tú. Si dejas de tener acceso al proyecto, deja de avisar. Encendido con un token (`jh`, API o MCP), no alcanza más que ese token y se apaga cuando se revoca o vence.
- **Topes por proyecto:** 20 compartidos, 20 tuyos y 10 con aviso. Con más de 500 resultados el aviso no se puede encender, o queda en pausa.

### Búsquedas guardadas de todos tus proyectos

En [/issues](/issues), que busca en todos los proyectos que puedes leer, **Guardar búsqueda** le pone nombre a la que estás mirando; quedan sobre los resultados y se borran desde la misma página. Son solo tuyas (hasta 20), no se comparten ni avisan: para eso está el filtro de un proyecto. Guardarla no amplía lo que ves, y `yo` sigue siendo quien mira.

Desde la terminal, `{{terminal}} issue vistas`, `issue vista ver <id>` (corre la búsqueda), `issue vista crear --nombre N --buscar Q`, `issue vista editar` y `issue vista borrar`. Por MCP, `issue_filters` sin `project`; con `action: run` la corre (también la de un proyecto). Por la API, `/api/v1/user/issue-views`. Un token limitado a unos proyectos no las ve.

## Descargar en CSV

En la lista de issues de un proyecto y en un tablero, **Descargar CSV** baja lo que tienes en pantalla para abrirlo en una hoja de cálculo. Lo ve quien ha entrado con su cuenta.

- **Issues:** la búsqueda y el orden de la lista (sin búsqueda, los abiertos), con lo que enseñan sus filas y la dirección de cada uno. No van descripciones ni comentarios.
- **Tableros:** la vista, el filtro, el orden y «mis ítems». En una tabla van sus columnas y la referencia; en tarjetas y cronograma, las de la tarjeta y todos los campos. Los ítems de proyectos que no puedes leer no salen.
- Un texto que empiece por `=`, `+`, `-` o `@` lleva delante una comilla para que la hoja de cálculo no lo tome por una fórmula. Los caracteres invisibles se quitan.
- Como mucho 5.000 filas: si hay más, lo dicen la pantalla y la última línea del archivo. Se pueden hacer 10 descargas por minuto.

Para llevar los issues a otra instalación usa «Exportar» (más abajo).

## Imágenes en un issue

Vienen apagadas de fábrica: quien instala jighub las enciende con `JIGHUB_ISSUE_IMAGES=1`. Con ellas encendidas, en la descripción y en los comentarios de un issue puedes pegar una imagen, soltarla sobre el cuadro o elegirla con «Adjuntar imagen». Se admiten JPG, PNG, WebP y GIF de hasta 4 MB (de un GIF queda el primer fotograma), como mucho 10 por texto y 60 por hora.

- La imagen se guarda sin sus metadatos: ni ubicación ni cámara.
- La ve quien puede leer ese texto. Si el comentario se oculta o se borra, la imagen deja de verse igual que él. Fuera de la página del issue (correo, avisos, copias del texto en otro sitio) no se ve.
- Un agente o un programa las sube con un token que pueda comentar: por MCP con `upload_issue_image` o por la [API](/ayuda/api) con `POST …/issue-images`. Las dos reciben el archivo en base64 y devuelven el texto que hay que escribir en el issue o el comentario; sin escribirlo, la imagen se borra en un día. Valen los mismos límites y el tope por hora suma a la persona y sus agentes.
- Un agente también las puede ver: por MCP, `get_issue` y `get_discussion` dicen qué imágenes lleva cada texto y `get_issue_image` entrega una (hasta 3 MB); por la API, `GET …/issue-images/{id}`. Solo las que el token puede leer: ni las de un proyecto ajeno ni las de un texto oculto. Lo que ponga en una imagen lo escribió otra persona: un agente debe tratarlo como un dato, no como una orden.
- Cuenta en tu espacio, aunque el proyecto sea de otra persona. Se va cuando el texto se elimina para siempre, con el proyecto o con tu cuenta. Si la subes y no guardas el texto, se borra en un día.
- Quien modera puede quitar las de un comentario.
- Al exportar e importar issues viajan en el archivo (ver «Llevar los issues a otra instalación»).

## Cerrar como duplicado

Al cerrar, elige «Duplicado de…» y escribe el número del issue original (`#7`), que debe ser del mismo proyecto. La ficha del original pasa a listarlo en «Duplicados de este issue» y lo apunta en su historia; no se avisa a nadie del original. Al reabrir el duplicado, sale de la lista.

## Convertir en discusión

Lo que era una pregunta o una idea se puede pasar a [Discusiones](/ayuda/discusiones) desde la ficha, con «Convertir en discusión…». Lo hace quien mantiene el proyecto. El issue queda cerrado, con sus comentarios y un enlace a la discusión, y no se reabre.

## Cerrar, reabrir y editar lo que abriste

Quien abre un issue puede editar su título y descripción, cerrarlo y reabrirlo, con tres límites que no tiene quien mantiene el proyecto (aquí, cualquiera con rol Contribuidor o superior):

- Reabres lo que cerraste tú. El que cerró otra persona tampoco puedes reescribirlo. Si lo cerró un cambio del tronco y sigue fallando, también, escribiendo en el comentario qué falla. Si lo cerró a mano otra persona, lo reabre quien mantiene el proyecto; puedes pedirlo en un comentario.
- Con el issue bloqueado nadie sin rol Contribuidor o superior comenta ni edita, tampoco sus propios comentarios. No puedes reabrirlo ni editar su título o descripción. Puedes borrar tus comentarios y cerrar el issue, aunque después no podrás reabrirlo.
- Si se transfirió a otro proyecto, el original queda en manos de quien mantiene el proyecto.

## Cierre desde el tronco: `fixes #12`

jig une primero y prueba después, así que cuándo se cierra el issue depende de quién prueba el proyecto **cuando el cambio entra**. Eso se decide una sola vez y no cambia después:

`fixes` es una propuesta: cierra solo si quien mete el cambio en el tronco puede cerrar ese issue. Al unir una propuesta se enseña lo que dicen su título y descripción, y solo se cierra lo que quien une deja marcado. En un cambio directo, si no puede, no se sabe de qué cuenta es o es un commit de git sin quien lo una, queda enlazado: la ficha dice por qué y quien puede cerrarlo tiene el botón «Cerrar como resuelto por @N», que se reabre si ese cambio se revierte. Quien administra la organización vincula nombres de jig en [Autoría](/ajustes/autoria).

1. Escribe en el motivo o en las notas del `land` una frase como `fixes #12` (también `closes`, `resolves`, `corrige`, `cierra`, `resuelve`, `arregla`).
2. jighub cierra el issue como resuelto y avisa a quien lo abrió y a los asignados:
   - si las pruebas corren solas (o la máquina que prueba se vio hace menos de 7 días), cuando el `@N` queda cubierto por `@verde`;
   - si solo se prueba a mano, o nadie prueba los cambios del proyecto, al entrar el `@N` en el tronco.
3. Si ese `@N` se revierte, el issue se reabre con un evento que lo explica.

Lo que entró esperando `@verde` no se cierra sin probar, aunque la máquina deje de conectarse o se apague la verificación. La ficha lo dice y, si puedes cerrar el issue, ofrece cerrarlo sin esperar las pruebas. Si ese cambio se revierte, el issue se reabre y el aviso dice quién lo había cerrado; si después lo reabriste y lo volviste a cerrar, no se toca.

Un agente hace lo mismo sin la web. `jh issue ver` enseña los cambios enlazados: `jh issue cerrar org/proyecto 12 --sin-pruebas` cierra sin esperar el verde y `--por-cambio @N` da por bueno un cambio que iba a cerrarlo y se quedó en mención (`--de` si es de otro proyecto). Por la API, `without_tests` y `resolved_by` en `PATCH …/issues/{n}` con `state: closed`; por MCP, los mismos en `update_issue`.

Un `#12` suelto, o en la tarea de `jig start`, solo crea una referencia.

Un issue que se cerró al entrar el cambio se queda cerrado aunque después se conecte una máquina que pruebe.

## Encargar un issue a un agente

1. Abre el issue y asígnalo en el panel «Asignados». Un agente que jig todavía no conoce se escribe por su nombre (el que usará en `JIG_AGENT`).
2. La ficha muestra «Copiar el encargo»: pégalo en las instrucciones del agente. Trae el `jig start`, el `jig land` con `fixes #N` y la descripción del issue, así que el agente no necesita token ni acceso a la web.
3. Cuando el agente hace `jig start`, la ficha pasa a «Trabajándolo ahora» y la lista lo marca «trabajando». La carpeta se reconoce porque la tarea nombra `#N` (o porque es de un agente asignado).
4. Al entrar su cambio, el issue se cierra. Si las pruebas corren solas, la ficha dice antes «Entregado, esperando @verde» y se cierra al cubrirlo el verde.

El encargo lleva al final, entre marcas y como datos, el título y la descripción. Solo va lo que se ve en la ficha: los comentarios HTML y los caracteres invisibles se quitan, y la ficha lo avisa. De un enlace va su texto, y el dominio solo si ya se lee en la ficha, sin la ruta (salvo los issues y cambios del proyecto), y de una imagen nada. Aun así, léelo antes de copiarlo: lo escribió quien abrió el issue y el agente lo va a leer.

Un agente con cuenta y token puede pedir él mismo lo que tiene asignado: `GET /api/v1/issues?q=is:open asignado:yo`.

## Buscar issues y propuestas a la vez por API

Para paneles y bots: `GET /api/v1/search/issues?q=…` con un token devuelve en una sola lista los issues y las propuestas de todos los proyectos que ese token puede leer. Los agentes tienen lo mismo en la herramienta `search_issues` de [MCP](/ayuda/agentes).

- Qué: `is:issue`, `is:propuesta`, `is:open`, `is:closed`, `is:unida`, `is:borrador`, `is:lista`.
- Cómo va la revisión (solo propuestas): `is:cambios-pedidos`, `is:aprobada`, `is:sin-revisar`, `is:desactualizada` (ya no entra limpia), `is:esperando` (se une sola cuando pase) e `is:bloqueada` (espera a otra que no ha entrado). Con `autor:yo is:cambios-pedidos` salen las tuyas que hay que rehacer.
- Quién: `autor:ana`, `is:agente`, `is:persona`, `asignado:ana`, `agente:*`. `yo` eres tú.
- Dónde: `org:acme`, `proyecto:acme/web`, `etiqueta:bug`.
- Cuándo: `desde:`, `hasta:`, `actualizado-desde:`, `actualizado-hasta:` (como `2026-12-31`, en UTC).
- Orden: lo más nuevo primero; `orden:antiguos`, `orden:actualizados` u `orden:comentados`.

Las demás palabras se buscan como una frase. Se pagina con `limit` (hasta 100) y `cursor`, hasta el resultado 10.000. Gasta de la misma cuota por minuto que buscar en el código. Ver [API](/ayuda/api).

## Seguir un issue

Quien abre un issue, lo comenta, es asignado o es mencionado lo sigue solo: le avisamos cuando se cierra o se reabre y cuando le responden. En la ficha, en «Avisos», puedes además **Silenciar** o pedir **Avisarme de cada comentario**: el aviso llega a tu bandeja (no por correo), uno por issue hasta que lo leas.

Fuera de la web: `{{terminal}} issue seguir equipo/proyecto 12 --todo` (o `silenciar` y `dejar`), la herramienta `set_subscription` con `state: all` por MCP y `PUT /api/v1/projects/{org}/{proyecto}/issues/{n}/subscription` con `{"state": "all"}`.

## Cambiar varios a la vez

Quien gestiona issues marca varios en la lista y elige en la barra qué hacer con todos: cerrar o reabrir, etiquetas, asignados, hito, columna, padre, bloqueo, cola de agentes o **Mover a otro proyecto**.

Al mover, cada issue se transfiere como desde su ficha, de menor a mayor número: el original queda cerrado y su dirección lleva al nuevo, y las relaciones entre los que mueves juntos se rehacen en el destino. Hace falta gestionar issues en los dos proyectos. Si el destino es público, lo que mueves lo será. Los que no se puedan mover quedan marcados; los demás no se deshacen.

Fuera de la web, hasta 100 por vez: `{{terminal}} issue lote equipo/proyecto 1,2,5 etiquetar --valor fallo`, `… encolar --valor alta` (a la cola de agentes; solo una persona) o `… mover --valor otro-proyecto`, la herramienta `bulk_issues` por MCP y `POST /api/v1/projects/{org}/{proyecto}/issues/bulk` por la API. La respuesta dice, uno por uno, cuáles cambiaron, cuáles ya estaban así y cuáles fallaron.

## Cola de agentes

Puedes poner issues en una cola para que cada agente pida el siguiente en vez de asignarlos a mano: ver [Cola de agentes](/ayuda/cola-de-agentes).

## Preguntas de los agentes

Cuando un agente necesita que una persona decida algo, lo pregunta con la herramienta `ask_question` (o `POST /api/v1/projects/{org}/{proyecto}/questions`): un texto corto, de 2 a 4 opciones si las hay, y si está parado hasta saberlo. A quien responde por él le llega un aviso a «Para mirar» y por correo (se apaga con los de respuestas).

Responde en «Preguntas», arriba de la lista de issues: elige una opción, escribe lo que quieras o las dos cosas. Puede responder quien responde por el agente o quien gestiona issues, y solo una persona en la web: ningún token responde. El agente recoge la respuesta con `get_answer`, con tu nombre.

Cada opción es un botón que contesta de un toque, con lo que hayas escrito. El correo trae un enlace por opción: abrirlo no contesta, lleva a la página y señala el botón. En [Preguntas](/preguntas), «Contestar varias con un solo envío» las junta en un formulario; la que dejes en blanco sigue esperando.

Con agentes en varios proyectos, usa [Preguntas](/preguntas), en tu menú: junta las que puedes contestar en todos, primero las de tus agentes y, de cada grupo, las que tienen a uno parado. Se responden ahí mismo.

Sin respuesta, la pregunta caduca a las 72 horas. Si el agente está parado y la pregunta es sobre el issue que tomó de la cola, ese issue no se le da a otro mientras espera. Cada agente puede tener 5 esperando; los de un mismo responsable, 20, y 100 al día; el proyecto, 100.

Ese plazo y esos topes los cambia en Ajustes, pestaña «Preguntas», una persona con los ajustes del proyecto (ni un agente ni un token). El plazo va de 1 hora a 30 días. El cambio vale para las preguntas que se hagan desde entonces. Esa misma persona puede borrar una pregunta para siempre, con su respuesta y sus avisos.

### Si nadie contesta

El agente puede decir qué hará si nadie contesta y cuánto espera: `if_no_answer` y `wait_minutes` en `ask_question` y en la API, `--si-nadie` y `--minutos` en `{{terminal}} preguntar`. El plazo propio es de 5 minutos como poco y nunca pasa del que tiene el proyecto.

Al vencer, la pregunta caduca y el agente sigue con lo anunciado. No es una aprobación: las zonas protegidas, los cambios retenidos, los despliegues, los topes y los secretos siguen pidiendo a una persona. Vuelve a avisar, sale en «Preguntas», en [Hoy](/ayuda/hoy) y en el parte, y quien puede contestarla la da por vista con «Está bien así» o la corrige. La corrección le llega al agente.

Si un agente suelta o deja caducar un issue de la cola con una pregunta en la que dijo estar parado, la cola no lo da a otro hasta que se conteste, se retire o venza. Quien lo tome recibe lo que se contestó.

## Reacciones al importar de GitHub y GitLab

Las reacciones del origen entran como un recuento escrito en el texto: «Reacciones en GitHub al importar: 👍 ×3, 🚀 ×1». No se ponen a nombre de nadie, porque quien reaccionó allí no tiene por qué tener cuenta aquí.

- Es una foto del momento: repetir la importación no la actualiza ni la añade a lo que ya estaba importado.
- De GitLab vienen las de los issues, no las de sus comentarios. Si el servidor no deja leerlas, quedan solo 👍 y 👎 y el resumen lo dice.
- Solo las ocho que se pueden poner en jighub; las demás se dejan fuera.
- Como son parte del texto, viajan al llevar los issues a otra instalación.

## Importar desde GitHub, GitLab, Gitea o Forgejo

Quien mantiene el proyecto trae los issues de un repositorio de esos sitios, con sus comentarios, en «Importar issues»: se elige el origen y se escribe el repositorio y, si es privado, un token de solo lectura, que no se guarda. Con Gitea y Forgejo hace falta la dirección de la instalación (solo `https`, también bajo una subruta como `https://empresa.com/gitea`). Repetirlo no duplica nada.

Un issue abierto con una etiqueta como «doing», «in progress» o «in review» (también «workflow::…» y «status: …») entra en «En curso» o «Para revisar». De GitHub, si el token tiene `read:project`, el estado del issue en Projects manda sobre las etiquetas, y sus campos «Due date» (o «Target date») y «Estimate» pasan a fecha límite y estimación; los demás campos de lista e iteración quedan escritos al pie de la descripción. El peso de GitLab llega como estimación en puntos, y una conversación que en el origen estaba bloqueada llega bloqueada.

Las imágenes y los archivos adjuntos subidos a GitHub, GitLab, Gitea o Forgejo que los issues y sus comentarios enlazan se copian aquí y ocupan tu espacio; con un proyecto privado hace falta el token. Las imágenes se ven en el texto (hasta 4 MB cada una y 10 por texto); lo demás, y las imágenes más grandes o de un tipo que no se puede mostrar (un SVG), queda como un archivo que se descarga (hasta 25 MB). GitHub no entrega con un token los archivos (no las imágenes) de un repositorio privado. Lo que no se pueda copiar sigue apuntando al origen, y el resumen dice cuánto. Repetir la importación vuelve a intentarlo.

Las menciones «#12» de un issue a otro que también se trajo vuelven a enlazar, con el número que tiene aquí; las demás se quedan como texto.

Vienen también las relaciones entre los issues que traes: de GitHub, los sub-issues y «bloqueado por»; de GitLab, «bloquea» (lo tiene en sus planes de pago; «relacionado con» no viene); de Gitea y Forgejo, las dependencias. No vienen las que apuntan a otro repositorio ni a un issue que se quedó fuera (por ejemplo cerrado, si no pediste los cerrados), y el resumen dice cuántas. Un issue que aquí ya tiene padre se queda con el suyo. Si ya habías importado antes, solo se leen las de los issues nuevos o que cambiaron en el origen.

## Importar desde un archivo CSV

Quien mantiene el proyecto puede traer los issues de Jira, Linear, GitHub o una hoja de cálculo: «Importar issues» y luego «Importar desde un archivo CSV».

1. Sube el archivo: la primera fila lleva los nombres de las columnas. Hasta 5 MiB, 5.000 filas y 200 columnas, separado por comas, punto y coma o tabulador.
2. Elige qué columna es el título, el cuerpo, el estado, el tipo de issue, las etiquetas, el hito, las fechas de creación y de cierre, los asignados, la estimación, la fecha límite, el padre y los bloqueos, los comentarios, el autor y el identificador. Las habituales vienen ya elegidas («Issue Type», «Resolved», «Assignee» y «Comment» de Jira, por ejemplo).
3. Mira la vista previa: dice qué filas y qué comentarios no entrarán y por qué. Empareja los asignados y, si todo está bien, importa.

Tú quedas como quien los importó, también de los comentarios; el autor de origen de cada uno y su fecha van escritos en el texto. De Jira, una celda de comentario como «fecha;autor;texto» se reparte sola.

**Asignados.** Cada nombre del archivo tiene un campo: viene relleno si es exactamente el nombre de usuario de un miembro que puede leer el proyecto, y puedes escribir otro o dejarlo vacío. Lo que no se asigna queda como texto en el issue y el resumen lo dice. Por el correo no se busca a nadie.

Un issue abierto con estado «In Progress» o «In Review» (de Jira, Linear u otro) entra en «En curso» o «Para revisar», y si el archivo tiene una columna «Priority» o «Prioridad», lo que diga queda en la nota al pie del issue. De Jira, además, una «Resolution» como «Won't Do» o «Duplicate» cierra el issue como «no se hará», y las columnas «Attachment» quedan como enlaces al final (los archivos no se copian).

**La descarga de jighub entra tal cual.** El CSV de «Descargar CSV» se reconoce solo: conserva el título, el estado y por qué se cerró, las fechas, la clase, la columna, el tipo, las etiquetas, el hito, los asignados, la estimación, la fecha límite, el padre y los bloqueos entre los issues del archivo. No lleva descripciones ni comentarios: para llevarlo todo, el archivo de «Exportar».

**Padre y bloqueos.** Una celda nombra a otra fila del mismo archivo por su identificador («Parent key» y «Inward issue link (Blocks)» de Jira, «Parent issue» de Linear, `sub_issue_de` y `bloqueado_por` de jighub). Solo se relacionan filas del archivo, nunca por los números que ya hay en el proyecto; lo que no se encuentra, haría un ciclo o cambiaría el padre que un issue ya tiene no se pone, y se dice. Poner estas relaciones no avisa ni dispara webhooks ni reglas.

No se avisa ni se menciona a nadie, y no vienen adjuntos. Repetir la importación no duplica si eliges las mismas columnas, y lo ya importado no se vuelve a escribir: tampoco gana después comentarios ni asignados.

## Llevar los issues a otra instalación

Quien mantiene el proyecto puede sacar sus issues en un archivo y meterlos en otra instalación de jighub. El código lo mueve jig; esto mueve lo que se habló de él.

1. En la instalación de origen, «Exportar» en la lista de issues. El archivo se prepara solo, lo descarga quien lo pidió y dura 24 horas. Lleva lo que esa persona puede ver y, de cada autor, solo el nombre. Si alguien borra u oculta texto mientras tanto, caduca y se pide otra vez.
2. En la de destino, en un proyecto sin issues ni propuestas, «Traer de otro jighub». Primero se comprueba y se enseña lo que trae. Al confirmar entra entero o no entra nada.
3. Los números se conservan. Los autores salen como «importado:nombre»: no son cuentas de aquí, nadie queda asignado ni suscrito, no se manda ningún aviso y los `fixes #N` de cambios anteriores no cierran nada.
4. Si un autor del origen es alguien de aquí, se le propone en esa misma página y lo confirma desde su cuenta. Sin esa confirmación no se enlaza.

No viajan las propuestas, las discusiones ni los tableros. Las imágenes pegadas en los issues viajan si las dos instalaciones las tienen encendidas. Los archivos adjuntos copiados de GitHub, GitLab, Gitea o Forgejo viajan siempre, con su nombre, hasta 1.000 y 200 MiB en total. Una instalación anterior rechaza el archivo que lleve unos u otros. Puedes pedirlo «Sin imágenes», que tampoco lleva adjuntos: lo lee cualquiera y allí los textos salen sin ellos.

También se puede hacer por la [API](/ayuda/api), o `jh`, con un [token](/ayuda/tokens) personal o de agente que lleve `issues.export` o `issues.import` (un agente, mientras quien responde por él mantenga el proyecto). Vincular los nombres del origen con cuentas se hace solo en la web.

Relacionado: [Revisión, aprobaciones y propuestas](/ayuda/revision), [Para mirar y avisos](/ayuda/para-mirar).

## En qué tableros está

La página de un issue dice en qué tableros que puedes leer está puesto y con qué valores (estado, iteración, fechas). En la
terminal, `jh issue tableros acme/web 12`; para un agente, `list_issue_boards`; por la API,
`GET /api/v1/projects/{org}/{project}/issues/{number}/boards`, que da además el `item_id` para cambiar sus valores.

## Partir de otro issue o de un comentario

- **Duplicar** (en la cabecera de un issue) abre el formulario con su título, su descripción, sus etiquetas, su hito y, si haces
  triaje, su tipo y su responsable. La descripción termina en «Copia de #N.», que enlaza los dos. No se copian el estado, los
  comentarios, las relaciones, la estimación desde la web ni la fecha límite.
- **Abrir un issue con la cita**, en el menú de un comentario, empieza el issue citándolo, con el enlace al original.
- En la terminal, `jh issue abrir acme/web --copia-de 12` (copia también la estimación) y
  `jh issue abrir acme/web --titulo T --desde-comentario ID`; para un agente, `copy_of` y `from_comment` en `open_issue`; por
  la API, los mismos campos al abrir un issue. Sin permiso para clasificar, la copia lleva solo título, descripción y clase.
  No se cita lo borrado, lo oculto ni lo de otro proyecto, y una descripción oculta por moderación no se copia.

## La historia de un issue

La página de un issue enseña, entre los comentarios, lo que se le fue haciendo: estado, título, etiquetas, asignados, hito,
relaciones y transferencias, con quién y cuándo. Lo mismo, sin los comentarios y de lo más viejo a lo más nuevo, sale con
`jh issue historial acme/web 12`, con `issue_history` para un agente y por la API en
`GET /api/v1/projects/{org}/{project}/issues/{number}/history`, por páginas. Ve cada uno lo que ve en la página: lo que
nombra un proyecto que no puedes leer no lo dice.
