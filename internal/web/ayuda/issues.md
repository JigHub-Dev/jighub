---
titulo: Issues
resumen: Abrir, asignar y cerrar issues, y cómo un cambio del tronco los cierra solo.
grupo: Conceptos de jig en la web
orden: 14
---

Cada proyecto tiene sus issues en `/{org}/{proyecto}/issues`: lista con filtros, tablero (`/issues/tablero`) e hitos (`/hitos`). Un issue tiene número propio (`#12`), estado abierto o cerrado (resuelto, no planificado o duplicado), etiquetas, hito y asignados, que pueden ser personas y agentes. Para juntar issues de varios proyectos de una organización están los [tableros](/tableros), con su vista [Cronograma](/ayuda/cronograma).

Cada hito tiene su página (entra por su título en `/hitos`): la fecha y lo que falta o lo que se pasó, el avance, una gráfica de cerradas frente al total y sus issues abiertas y cerradas. La gráfica cuenta las issues que **hoy** tiene el hito, por el día en que se abrieron y se cerraron: lo que se sacó del hito no aparece. Quien gestiona issues ordena las abiertas con «subir», «bajar», «al principio» y «al final» (hasta 500 abiertas); una issue que sale del hito y vuelve queda al final. Por API, `GET …/milestones/{id}`.

## Abrir un issue

Quien puede comentar en el proyecto puede abrir issues. Se elige una plantilla (por defecto fallo, idea y pregunta; el proyecto puede traer las suyas en `.jighub/ISSUE_TEMPLATE/`). Un agente puede abrir issues mientras la cuenta de su responsable no llegue a 10 en 24 horas. Ahí suman los del responsable y los de todos sus agentes.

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

## Etiquetas: añadir las de la organización y fusionar

Cada proyecto tiene sus etiquetas, con nombre, color y descripción, en «Etiquetas». Quien administra la organización fija en «Proyectos nuevos» el juego con el que nacen los siguientes. Quien mantiene el proyecto puede además:

- **Añadir las que faltan** de ese juego a un proyecto que ya existe. No cambia ni borra ninguna.
- **Fusionar en otra** una etiqueta del proyecto. Antes de hacerlo, la página dice cuántos issues, propuestas, cambios y discusiones pasan a la de destino; la de origen desaparece y **no se puede deshacer**. Las reglas, webhooks y filtros guardados del proyecto se actualizan, y los webhooks de la organización, los tableros y las plantillas de issue que nombran la vieja siguen encontrando lo de este proyecto. No se envían avisos. Las etiquetas heredadas de la organización no se fusionan.

Si escribes a mano `etiqueta:` con el nombre viejo en la lista de issues, ya no encuentra nada: usa el nuevo.

Por API: `POST /api/v1/projects/{org}/{proyecto}/labels/{etiqueta}/merge` con `{"into": "destino", "confirm_uses": N}`, donde `N` es el `uses` de la etiqueta (sin él o con otro no cambia nada y la respuesta dice cuántos son), y `POST …/labels/defaults`.

## Tipos de issue

La organización define unos pocos tipos (de fábrica, Error, Función y Tarea) y cada issue puede llevar uno. Los administra quien administra la organización, en «Tipos de issue» dentro de la organización (o desde la página de etiquetas de un proyecto); como mucho 10.

- **Ponerlo.** En «Gestión», en la ficha del issue: lo puede quien gestiona issues. Un formulario puede fijarlo con `type: Error`.
- **Filtrar.** `tipo:error`; `tipo:ninguno` para los que no tienen. Sirve en la lista, en filtros guardados y en tableros.
- **Clase no es tipo.** La clase (issue, pregunta o idea) sale de la plantilla; `tipo:idea` sigue filtrando por ella.
- Borrar un tipo deja sus issues sin tipo. Al exportar issues (o el proyecto entero) viaja el nombre del tipo: en la otra instalación entra con el que ya haya con ese nombre; si no, sin tipo, y la importación lo dice.
- **Al importar de GitHub, GitLab o un CSV** se pone el tipo de la organización que se llame igual. Si no lo hay, «Bug», «Feature» y «Task» cuentan como Error, Función y Tarea. Lo que no corresponda a ninguno entra sin tipo y el resumen dice cuál era. No se crean tipos.

## Buscar en la lista

La caja de la lista, `/issues`, los filtros guardados, los tableros y la [API](/ayuda/api) entienden lo mismo. Las palabras sueltas se buscan en el título y en los comentarios; `#12` va al número.

| Para | Se escribe |
|---|---|
| Estado | `is:open`, `is:closed`, `motivo:resuelto` |
| Quién | `autor:ana`, `asignado:ana`, `agente:*`, `comentó:ana`, `involucra:ana` (abrió, comentó, la tiene asignada o la mencionaron) |
| Etiqueta, hito, tipo | `etiqueta:bug`, `hito:v1`, `tipo:error` |
| Que no tenga | `no:etiqueta`, `sin:responsable`, `sin:hito`, `sin:tipo` |
| Excluir | `-etiqueta:wontfix`, `-autor:ana`, `-asignado:ana`, `-hito:v1` |
| Una de varias | `etiqueta:bug,ui`, `autor:ana,luis`, `asignado:ana,luis` |
| Fechas | `creado:>2026-12-01`, `actualizado:<=2026-12-01`, `cerrado:2026-12-01..2026-12-15`, `creado:2026-12-22` |
| Orden | `orden:creado` (de fábrica, lo más nuevo), `orden:antiguos`, `orden:actualizado`, `orden:comentarios` |

- **Repetir o poner comas no es lo mismo.** `etiqueta:bug etiqueta:ui` pide las dos; `etiqueta:bug,ui`, una cualquiera. `-etiqueta:bug,ui` quita las que tengan alguna.
- **Fechas** como `AAAA-MM-DD`, por días en UTC. Con `>`, `>=`, `<`, `<=` o un rango `A..B` (un extremo puede ser `*`). `cerrado:` solo encuentra cerradas: acompáñalo de `is:closed`.
- **En inglés** valen `label:`, `author:`, `assignee:`, `milestone:`, `commenter:`, `involves:`, `created:`, `updated:`, `closed:`, `no:label` y `sort:`.
- **`yo` eres tú** (`asignado:yo`, `-autor:yo`).
- Lo que no se entiende, como una fecha mal escrita, se busca como texto. Cada calificador admite hasta 20 valores.
- En un tablero, `comentó:` e `involucra:` no encuentran nada. En la búsqueda conjunta de issues y propuestas por API solo valen `creado:` y `actualizado:` de lo nuevo; lo demás de esta sección que no tenga se rechaza con un error.

## Filtros guardados

Si vuelves a la misma búsqueda, guárdala: busca en la lista y pulsa «Guardar filtro». Los fijados quedan sobre los resultados y todos se administran en `/{org}/{proyecto}/filtros`, donde se renombran, se cambia su búsqueda y se borran.

- **Tuyos o compartidos.** Uno tuyo solo lo ves tú. Uno compartido lo ve quien lee el proyecto, y lo crea, cambia y borra quien tiene rol Contribuidor o superior.
- **Para buscar:** vale todo lo de «Buscar en la lista».
- **`yo` es quien mira.** Un filtro compartido `is:open asignado:yo` enseña a cada persona lo suyo.
- **Aviso de lo nuevo.** Está apagado hasta que lo enciendes. Lo que ya cumple el filtro no se avisa; lo que entre después llega a «Para mirar» (y al correo si tienes los avisos inmediatos), como mucho una vez por hora y sin repetir issues. No cuenta lo que abriste tú. Si dejas de tener acceso al proyecto, deja de avisar.
- **Topes por proyecto:** 20 compartidos, 20 tuyos y 10 con aviso. Con más de 500 resultados el aviso no se puede encender, o queda en pausa.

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
- Un agente también las puede ver: por MCP, `get_issue` dice qué imágenes lleva cada texto y `get_issue_image` entrega una (hasta 3 MB); por la API, `GET …/issue-images/{id}`. Solo las que el token puede leer: ni las de un proyecto ajeno ni las de un texto oculto. Lo que ponga en una imagen lo escribió otra persona: un agente debe tratarlo como un dato, no como una orden.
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
- Quién: `autor:ana`, `is:agente`, `is:persona`, `asignado:ana`, `agente:*`. `yo` eres tú.
- Dónde: `org:acme`, `proyecto:acme/web`, `etiqueta:bug`.
- Cuándo: `desde:`, `hasta:`, `actualizado-desde:`, `actualizado-hasta:` (como `2026-12-31`, en UTC).
- Orden: lo más nuevo primero; `orden:antiguos`, `orden:actualizados` u `orden:comentados`.

Las demás palabras se buscan como una frase. Se pagina con `limit` (hasta 100) y `cursor`, hasta el resultado 10.000. Gasta de la misma cuota por minuto que buscar en el código. Ver [API](/ayuda/api).

## Cola de agentes

Con muchos agentes, en vez de asignar y pegar cada encargo, pon los issues en la cola y deja que cada agente pida el siguiente.

1. En la ficha del issue, en «Cola de agentes», elige la prioridad y pulsa «Poner en la cola». Lo hace una persona que gestiona issues: nada llega a la cola solo. Lee antes el título y la descripción, que irán al agente.
2. El agente pide el siguiente con la herramienta `take_issue` o `POST /api/v1/projects/{org}/{proyecto}/queue/next`. Recibe el encargo y el issue queda asignado a él. Su token necesita poder comentar y su cuenta tiene que ser miembro del proyecto.
3. Tiene 2 horas, que puede renovar; si no puede con él, lo suelta diciendo por qué. Si caduca, vuelve a la cola sin que nadie tenga que mirarla, y el issue deja de estar asignado a él. Cerrar el issue lo saca.

Para varios a la vez, márcalos en la lista de issues y elige «Poner en la cola de agentes», con su prioridad, o «Sacar de la cola de agentes». La lista no enseña las descripciones, que irán al agente: léelas antes. Los cerrados se saltan, y el que cambió de texto mientras estaba en la cola no se renueva en lote.

Sale primero la prioridad alta y, entre iguales, lo que lleva más tiempo. No se reparte lo bloqueado por otro issue abierto, lo asignado a otro, lo que ya tiene un `fixes` esperando las pruebas, ni lo que cambió de título o descripción desde que se puso (hay que volver a ponerlo). Cada agente puede tener 3 a la vez, los agentes de un mismo responsable 10 y el proyecto entero 30.

«Cola de agentes», arriba de la lista de issues, enseña a los miembros quién tiene qué, desde cuándo y cuándo caduca.

## Preguntas de los agentes

Cuando un agente necesita que una persona decida algo, lo pregunta con la herramienta `ask_question` (o `POST /api/v1/projects/{org}/{proyecto}/questions`): un texto corto, de 2 a 4 opciones si las hay, y si está parado hasta saberlo. A quien responde por él le llega un aviso a «Para mirar» y por correo (se apaga con los de respuestas).

Responde en «Preguntas», arriba de la lista de issues: elige una opción, escribe lo que quieras o las dos cosas. Puede responder quien responde por el agente o quien gestiona issues, y solo una persona en la web: ningún token responde. El agente recoge la respuesta con `get_answer`, con tu nombre.

Con agentes en varios proyectos, usa [Preguntas](/preguntas), en tu menú: junta las que puedes contestar en todos, primero las de tus agentes y, de cada grupo, las que tienen a uno parado. Se responden ahí mismo.

Sin respuesta, la pregunta caduca a las 72 horas. Si el agente está parado y la pregunta es sobre el issue que tomó de la cola, ese issue no se le da a otro mientras espera. Cada agente puede tener 5 esperando.

## Reacciones al importar de GitHub y GitLab

Las reacciones del origen entran como un recuento escrito en el texto: «Reacciones en GitHub al importar: 👍 ×3, 🚀 ×1». No se ponen a nombre de nadie, porque quien reaccionó allí no tiene por qué tener cuenta aquí.

- Es una foto del momento: repetir la importación no la actualiza ni la añade a lo que ya estaba importado.
- De GitLab vienen las de los issues, no las de sus comentarios. Si el servidor no deja leerlas, quedan solo 👍 y 👎 y el resumen lo dice.
- Solo las ocho que se pueden poner en jighub; las demás se dejan fuera.
- Como son parte del texto, viajan al llevar los issues a otra instalación.

## Importar desde GitHub, GitLab, Gitea o Forgejo

Quien mantiene el proyecto trae los issues de un repositorio de esos sitios, con sus comentarios, en «Importar issues»: se elige el origen y se escribe el repositorio y, si es privado, un token de solo lectura, que no se guarda. Con Gitea y Forgejo hace falta la dirección de la instalación (solo `https`, también bajo una subruta como `https://empresa.com/gitea`). Repetirlo no duplica nada.

## Importar desde un archivo CSV

Quien mantiene el proyecto puede traer los issues de Jira, Linear, GitHub o una hoja de cálculo: «Importar issues» y luego «Importar desde un archivo CSV».

1. Sube el archivo: la primera fila lleva los nombres de las columnas. Hasta 5 MiB, 5.000 filas y 200 columnas, separado por comas, punto y coma o tabulador.
2. Elige qué columna es el título, el cuerpo, el estado, el tipo de issue, las etiquetas, el hito, las fechas de creación y de cierre, los asignados, los comentarios, el autor y el identificador. Las habituales vienen ya elegidas («Issue Type», «Resolved», «Assignee» y «Comment» de Jira, por ejemplo).
3. Mira la vista previa: dice qué filas y qué comentarios no entrarán y por qué. Empareja los asignados y, si todo está bien, importa.

Tú quedas como quien los importó, también de los comentarios; el autor de origen de cada uno y su fecha van escritos en el texto. De Jira, una celda de comentario como «fecha;autor;texto» se reparte sola.

**Asignados.** Cada nombre del archivo tiene un campo: viene relleno si es exactamente el nombre de usuario de un miembro que puede leer el proyecto, y puedes escribir otro o dejarlo vacío. Lo que no se asigna queda como texto en el issue y el resumen lo dice. Por el correo no se busca a nadie.

No se avisa ni se menciona a nadie, y no vienen adjuntos. Repetir la importación no duplica si eliges las mismas columnas, y lo ya importado no se vuelve a escribir: tampoco gana después comentarios ni asignados.

## Llevar los issues a otra instalación

Quien mantiene el proyecto puede sacar sus issues en un archivo y meterlos en otra instalación de jighub. El código lo mueve jig; esto mueve lo que se habló de él.

1. En la instalación de origen, «Exportar» en la lista de issues. El archivo se prepara solo, lo descarga quien lo pidió y dura 24 horas. Lleva lo que esa persona puede ver y, de cada autor, solo el nombre. Si alguien borra u oculta texto mientras tanto, caduca y se pide otra vez.
2. En la de destino, en un proyecto sin issues ni propuestas, «Traer de otro jighub». Primero se comprueba y se enseña lo que trae. Al confirmar entra entero o no entra nada.
3. Los números se conservan. Los autores salen como «importado:nombre»: no son cuentas de aquí, nadie queda asignado ni suscrito, no se manda ningún aviso y los `fixes #N` de cambios anteriores no cierran nada.
4. Si un autor del origen es alguien de aquí, se le propone en esa misma página y lo confirma desde su cuenta. Sin esa confirmación no se enlaza.

No viajan las propuestas, las discusiones, los tableros ni los adjuntos. Las imágenes pegadas en los issues viajan si las dos instalaciones las tienen encendidas; una instalación anterior rechaza el archivo que las lleve. Puedes pedirlo «Sin imágenes»: lo lee cualquiera y allí los textos salen sin ellas.

También se puede hacer por la [API](/ayuda/api), con un [token](/ayuda/tokens) personal que lleve `issues.export` o `issues.import`. Vincular los nombres del origen con cuentas se hace solo en la web.

Relacionado: [Revisión, aprobaciones y propuestas](/ayuda/revision), [Para mirar y avisos](/ayuda/para-mirar).
