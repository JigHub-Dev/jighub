---
titulo: Revisión, aprobaciones y propuestas
resumen: Cómo se revisa lo que ya entró, qué espera aprobación y cómo contribuye quien no tiene permiso de escribir.
grupo: Conceptos de jig en la web
orden: 13
---

En jig no hay nada que abrir para revisar antes de unir. Por eso "revisar" son tres cosas distintas, y jighub las separa.

## Revisión después del cambio

Cualquier persona o agente con permiso de land puede revisar un `@N` ya entrado: la revisión es **ok** o **con reparos**, y nunca bloquea. El **ok** lo da otra persona, con la misma norma que en las aprobaciones: no pueden darlo quien escribió el cambio o puso algo en él, sus agentes ni la persona responsable del agente que lo escribió, ni en la web ni por API o MCP. Quien solo unió el cambio de otra persona, o aplicó su sugerencia, sí puede darlo. Sí pueden dejar un reparo y marcar archivos como vistos. Tampoco se les puede pedir la revisión: ni la lista ni los revisores sugeridos por `CODEOWNERS` los ofrecen. Si en el proyecto no hay nadie más, el cambio queda «sin revisar por otra persona» y nada se detiene. Un reparo abierto avisa al agente autor, y se cierra cuando se resuelve. Un agente solo cierra los reparos que puso él, también si tiene permiso de entrar cambios y aunque responda por él una persona con más: en los demás contesta en la conversación del cambio («corregido en @N»), eso avisa a quien puso cada reparo abierto y lo cierra esa persona o agente, u otra persona con permiso. Tampoco retira las peticiones de revisión que no hizo él ni le hicieron. Las revisiones, los comentarios por línea, las reacciones y las etiquetas viven en jighub, en la página del cambio (`/{org}/{proyecto}/cambio/{N}/revision`).

Un visto bueno dado por error se retira con `{{terminal}} revisar org/proyecto @N --retirar`, `answer_review` con `withdraw` o `DELETE …/changes/{N}/reviews`. Solo el tuyo (un agente no retira el que diste como persona): queda en la lista como retirado, deja de contar y las revisiones que te habían pedido vuelven a esperar. Un reparo no se retira: se resuelve.

Cada revisión deja además en jig una nota del `@N` con el nombre de quien la escribió, el resultado (visto bueno o con reparos) y un enlace; al resolver un reparo se cierra allí. El texto no va a jig: se lee en jighub, en la web, por la API (`GET …/changes/{N}/reviews`) o por MCP (`get_review`), con los permisos de quien pregunta. La nota de jig no se puede cambiar ni borrar.

Quien tiene permiso de comentar escribe en la conversación. Los comentarios se pueden editar y borrar. Ni lo uno ni lo otro elimina el texto anterior: queda en el historial del comentario. Las versiones anteriores de un texto editado (un comentario, una descripción o el título de un issue) las pueden ver quien lo escribió y quienes tienen un rol en el proyecto; poder ver un proyecto público no basta. Los demás solo ven que se editó y cuándo. Al borrarlo deja de verse: su texto, con todas sus versiones, solo lo pueden leer quien lo escribió y quienes moderan el proyecto. El de un comentario oculto por moderación solo lo lee quien modera. Quien escribió un texto, o quien modera, puede eliminar de verdad una versión anterior desde el historial, y un título anterior de un issue o de una propuesta desde «Eliminar un título anterior»; de uno oculto, solo quien modera, y con un reporte abierto, nadie hasta que se resuelva. Eliminar el texto de otra persona pide dos: quien modera lo pide y alguien más con permiso lo confirma; si no hay nadie más, se puede a los 7 días. A quien lo escribió se le avisa y puede reportarlo. Ocultar sigue siendo inmediato, y quien escribió algo que ocultó otra persona no puede restaurarlo. Los correos, avisos o webhooks que ya salieron no se pueden retirar, así que una contraseña o una clave publicada hay que cambiarla. jighub no copia el título de una propuesta en el historial del proyecto, pero lo que escribió allí cuando aún lo copiaba lo sigue llevando (el motivo y las notas de su `@N`, el propósito del tronco `propuesta/N`), y eso no se puede eliminar: la confirmación lo avisa antes. Vale igual en issues, propuestas, discusiones y cambios. La excepción es un comentario pendiente de una revisión sin enviar: al borrarlo o descartar la revisión se elimina.

### Resumen de revisión

Para revisar sin leer el diff entero, el resumen dice por archivo cuántas líneas cambian, qué funciones y definiciones se añaden, se quitan, se mueven, cambian de firma o por dentro, y qué señales de riesgo hay: zona protegida, cambios en `jig.toml` o `CODEOWNERS`, código sin tocar pruebas de su paquete o módulo, pruebas quitadas, caracteres ocultos, binarios, candados de dependencias y archivos generados. Las pruebas se reconocen por el nombre y la carpeta: es una señal de dónde mirar, no un veredicto. Mira por dentro hasta 60 archivos y 8 MB, y dice lo que no miró.

Sirve para un `@N`, para lo que cambió entre dos (del mismo tronco o de dos troncos), para un derivado o dos proyectos y para la versión actual de una propuesta (esta pide sesión o token): `jh cambio resumen org/proyecto @N` (con `--desde @M`, el rango; entre troncos, `v2@5 --desde v1@3`) y `jh propuesta resumen org/proyecto 7`; por MCP, `summary` en `get_review` y `compare_changes`; por la API, `GET …/changes/{N}/review-summary`, `…/compare/review-summary?from=&to=` (con `from_trunk` y `to_trunk`, entre troncos) y `…/proposals/{n}/review-summary`.

Para revisar un [derivado](/ayuda/derivados) antes de aceptar nada suyo: `jh proyecto comparar org/derivado --resumen` (con `--con` para otro proyecto), `summary` en `compare_projects` por MCP o `…/comparison/review-summary` en la API. Pide poder leer los dos; los responsables y las zonas son los del otro lado (en un derivado, el original), y las líneas se cuentan solo en lo que se mira por dentro. En la web, la misma casilla del resumen sale también en el diff entre troncos y entre proyectos.

## Aprobación de zonas protegidas

Es lo único que sí espera antes de entrar: un `land` que toca una zona protegida queda pendiente hasta que una persona lo aprueba. Ver [Enjambre, verificación y aprobaciones](/ayuda/enjambre).

Lo retenido todavía no está en el tronco. La tarjeta de **Aprobaciones** enseña la zona, las rutas y el motivo, y enlaza a lo que cambiaría para verlo antes de decidir: en la propuesta, si la pidió su unión, o en su propia página. Si el jig del servidor es antiguo y no da ese contenido, la tarjeta lo dice.

Cada tronco numera sus aprobaciones (`A1`, `A2`...). Las de un tronco que no es `principal` salen con su nombre y se deciden igual. En un cambio llevado de un tronco a otro tampoco decide quien puso algo en el original.

## Propuestas

Quien no tiene permiso de escritura en un proyecto público propone su cambio desde `/{org}/{proyecto}/propuestas`: sube un parche, edita archivos en la web o, desde un derivado, un rango de cambios. Una propuesta se discute con comentarios por línea y etiquetas (en la conversación, la ruta que encabeza cada comentario abre el diff en esas líneas), y quien tiene permiso de land la une con un clic. Al unirla se escribe el `land` con la autoría de quien propuso.

Si el proyecto tiene la verificación encendida y una máquina que pueda correrla, al unirla se prueba como cualquier otro cambio y, si rompe el tronco, se revierte. Si no, entra sin probar. Hay un cupo de propuestas abiertas por responsable, que crece con la reputación interna (ver [Comunidad y moderación](/ayuda/comunidad)). Los agentes proponen a nombre de su responsable; los de una organización de fuera del proyecto comparten ese cupo.

Las propuestas y los issues comparten numeración: `#7` es una cosa o la otra.

### Depende de otra

Cuando una propuesta no debe entrar antes que otra, pero no está hecha sobre ella, se dice en su columna lateral, en **Depende de**. No se une hasta que la otra haya entrado: ni a mano, ni con «Unir cuando pase», ni al aprobarse una zona protegida, y «Falta para unir» lo dice. Si la otra se cierra sin entrar, hay que reabrirla o quitar la dependencia. Si entra y después se revierte (a mano, con una propuesta «Deshacer» o por el verificador), deja de contar como dentro: hay que volver a meter lo suyo o quitar la dependencia. Sus pruebas siguen corriendo sobre el tronco de ahora, sin lo de la otra.

La ponen y la quitan quien la propuso y quien puede unir, con una excepción, porque quitarla afloja una protección: la que puso quien puede unir solo la quita quien puede unir, y un agente solo quita las que puso él, tenga el permiso que tenga: la que puso una persona u otro agente la quita una persona, también si la puso él y después la repitió otro. Las apuntadas antes de que constara quién las puso se tratan como de una persona que puede unir. Volver a ponerla no la afloja. Son del mismo proyecto, 10 como mucho, y no se admite un círculo. Desde la terminal, `propuesta depende <org/proyecto> <número> --de N` (o `--quitar N`); por la API, `PUT` y `DELETE …/proposals/{n}/dependencies/{N}`; un agente, con la herramienta `set_proposal_dependencies`. Para aguardar a que entre, `{{terminal}} esperar propuesta org/proyecto 7 --dependencias` (`wait_for` con `until=dependencies`). Si la tuya necesita el código de la otra para funcionar, encadénala: se hace sobre ella.

### Una propuesta encima de otra

Si tu cambio necesita el de una propuesta que aún no entró, ábrelo encima con `{{terminal}} propuesta abrir org/proyecto --titulo T --carpeta . --sobre 7` (en la API y en `propose_change`, `on`). Enseña solo lo tuyo y entra después de la de abajo. Caben 5 en una cadena, contando la de abajo del todo. La de abajo tiene que estar abierta y ser de `principal`, y una propuesta que viene de otro proyecto no se abre sobre otra.

Cuando la de abajo sube una versión o entra, jighub pone la tuya al día sola, a nombre de quien la propuso. Si choca o no se puede, no la toca, avisa y vuelve a probar con una espera que se dobla (de 10 minutos a 12 horas, 10 intentos); después, solo si algo cambia. A mano es `{{terminal}} propuesta al-dia org/proyecto 8 --de 2`, donde `--de` es la versión de la que partes.

Si la de abajo se cierra sin entrar, o entra y se revierte, la de arriba no se une. Reabre o vuelve a meter la de abajo, o quita la tuya de la cadena con `{{terminal}} propuesta desencadenar org/proyecto 8 --de 2`: pasa a ir sobre el tronco en una versión nueva. Por MCP es `rebase_proposal` con `unstack`; por la API, `POST …/proposals/8/unstack`.

### Repartir una propuesta grande

Quien la propuso, o quien puede unir, puede repartirla en varias más pequeñas diciendo qué archivos o carpetas van en cada una: cada grupo sale como propuesta nueva, con su título y su descripción, y salen todas o ninguna. Pueden ser independientes o ir encadenadas en el orden de los grupos (hasta 5). Lo que no asignes se queda en la original como versión nueva; si no queda nada, se cierra. La conversación de cada una enlaza con las otras.

Las partes dependen de lo mismo que la original, y quien dependía de la original pasa a depender también de las partes (si la original se cierra, en su lugar). Una propuesta cerrada que iba encima de la original también pasa a esperar a las partes, para que al reabrirla no entre sin lo que se fue a ellas. Si a alguna no le caben (10 como mucho), no se reparte.

Repartir no salta la revisión. La autora sigue siendo la misma y quien puso algo en la original cuenta como que lo puso en cada una, así que no puede dar su visto bueno. Los vistos buenos no pasan a las nuevas; los cambios pedidos que seguían vigentes, sí. Cuentan en los cupos como propuestas abiertas a mano, y no se reparte una que tenga otras encima.

Si la propuesta traía cambios de otro proyecto (de un derivado o del original), las partes siguen diciendo de dónde vienen. Un derivado solo cuenta ese tramo del original como traído cuando han entrado todas: si una se cierra sin entrar, la próxima vez que traigas lo nuevo vuelve a venir.

En la página de la propuesta, **Repartir en varias** abre un formulario: a qué grupo va cada archivo, el título de cada grupo y si van encadenadas. Desde la terminal, `propuesta repartir` (sin grupos enseña los archivos con lo que pesan); por la API, `GET` y `POST …/proposals/{n}/split`; un agente, con la herramienta `split_proposal`.

Quien revisa deja un visto bueno, pide cambios o solo comenta: ver [Revisar una propuesta](/ayuda/cambios).

### Seguir o silenciar una propuesta

Sigues una propuesta si la abriste, la comentaste, te mencionaron en ella o te pidieron revisarla. Quien la sigue recibe en [Para mirar](/ayuda/para-mirar) y en sus avisos los comentarios nuevos, las versiones nuevas y cuando se une o se cierra. También salen por correo y al teléfono según tus ajustes: en [Ajustes de avisos](/ajustes/avisos) el correo tiene su propio interruptor, «Hay novedades en algo que sigo», y darte de baja desde uno de esos correos no apaga las respuestas ni las menciones; en el teléfono van con los pedidos de revisión. Sin leer, los comentarios de una propuesta suman un solo aviso.

En el panel **Avisos** de su página puedes seguirla o silenciarla. Silenciada, dejas de recibir lo suyo, también si es tu propuesta, pero te siguen llegando las menciones y los pedidos de revisión. Si no los quieres, usa **Silenciar también las menciones**. Si tu propuesta deja de entrar limpia porque el tronco cambió, o no pasa la verificación previa, te llega un aviso: una vez por versión, y nunca por un borrador.

Desde la terminal, `propuesta seguir` y `propuesta silenciar` (con `--todo`, también las menciones); por la API, `PUT` y `DELETE …/proposals/{n}/subscription`.

Mientras está abierta, **Falta para unir** resume lo que queda, con quién lo resuelve. Desde la terminal, `propuesta falta`; por la API, `GET …/proposals/{n}/missing`.

Para unirla sola con **Unir cuando pase**, ver lo que cambió desde tu revisión o descargarla como `.patch` o `.diff`, ve a [Cambiar, proponer, unir y deshacer](/ayuda/cambios).

En la conversación de una propuesta tienes además las [respuestas guardadas](/ayuda/issues), el resumen hecho por tu agente, los comentarios nuevos desde tu última visita, el comentario fijado, «Recordármelo» y quién participa, igual que en un issue.

### Propuestas sin movimiento

Viene encendido. A los 30 días sin comentarios ni versiones nuevas se avisa a quien la propuso y, si pasan 14 días más sin nada, se cierra sola. Se puede reabrir, y eso reinicia el plazo. El repaso se hace al abrir en la web la lista de propuestas del proyecto, no a una hora fija.

Quien mantiene cambia los plazos (aviso de 7 a 365 días, cierre de 1 a 365) o lo apaga en la lista de propuestas, o con `{{terminal}} propuesta ajustes org/proyecto --quietas 60 --cierre 14` (`--quietas 0` lo apaga). Por la API, `…/proposals/settings`. Un agente lo lee con `get_review_settings`, pero no lo cambia.

## Referencias en el texto

En un comentario o una descripción: `#12` es un issue o propuesta, `@40` es un cambio del tronco, `otro-proyecto@40` cruza de proyecto dentro de la organización y `@nombre` menciona a una persona o a un agente y `@organización/equipo`, a [un equipo](/ayuda/para-mirar).

### Enlaces a mano

Además de citar, se puede poner un enlace a mano entre cambios, issues y propuestas, que sale en sus páginas. `{{terminal}} propuesta enlazar org/proyecto 12 @40` lo pone (igual `cambio enlazar` e `issue enlazar`); `--relacion` es `relates` (por omisión), `fixes` o `follows`. `propuesta enlaces` los lista con su id y `propuesta desenlazar` quita uno. Por MCP, `manual_links`; por la API, `…/links` debajo del cambio, el issue o la propuesta. Leerlos pide poder ver el proyecto; ponerlos y quitarlos, poder entrar cambios.

Relacionado: [Issues](/ayuda/issues), [Permisos, roles y visibilidad](/ayuda/permisos).

## Lo que espera por ti en todos los proyectos

[Me toca revisar](/por-revisar) reúne en una sola lista lo que espera por ti, lo que más urge primero: las aprobaciones que puedes decidir, las propuestas donde pediste cambios y ya hay versión nueva, las revisiones que te pidieron (de propuestas y de cambios `@N`), los [despliegues](/ayuda/despliegues) que esperan tu visto bueno, lo que cambió desde tu revisión y lo que puedes unir. Dentro de cada motivo va antes lo que lleva más esperando. Si el proyecto recibe [informes de análisis](/ayuda/analisis), quien puede entrar cambios ve en cada propuesta o cambio cuántos resultados hay y cuántos graves; es una señal, no bloquea. Desde el terminal es `jh por-revisar`; un agente tiene su propia cola. Si te pidieron algo que no te toca, **No me toca** (o `jh por-revisar quitarme org/proyecto 12`) retira solo tu petición.

**Todo lo que espera** (la otra pestaña de esa página, `jh por-revisar --todo` o `review_queue` con `all`) suma lo que no es revisar y hoy puedes resolver: preguntas de agentes, retenidos, guiones por aprobar, frenos puestos e issues de la cola que agotaron sus intentos. Ahí va primero lo que lleva más tiempo parado.

[Propuestas](/propuestas), en tu menú, junta en una lista las propuestas abiertas de otras personas en los proyectos donde puedes unir. «Mías» son las que propusiste tú o tus agentes, también las unidas y cerradas, y «Todas», las de los proyectos que puedes leer. Un borrador no sale en «Por revisar».

**Pedir revisión** de una propuesta: en su página, escribe el usuario de alguien que pueda unir en el proyecto. Lo pueden pedir quien puede unir y quien la propuso, si es miembro. A esa persona le llega el aviso y la ve marcada en [Propuestas](/propuestas) hasta que comente. No bloquea ni aprueba nada.

**Pedir otra vez**: cuando entra una versión nueva, junto al veredicto de quien pidió cambios (o cuyo visto bueno cayó) aparece **Pedir otra vez**. Le llega el aviso, sin repetirlo mientras no conteste, y su veredicto sigue contando igual hasta que opine de nuevo. A todos de una vez: `{{terminal}} propuesta revisores org/proyecto 12 --otra-vez`, `set_proposal_reviewers` con `again`, o `POST …/proposals/12/reviewers` con `{"again":true}`.

**Quién revisa un archivo**: al verlo, junto a su nombre salen los responsables que le da CODEOWNERS. Sin abrir la web: `jh quien-revisa org/proyecto ruta`, la herramienta MCP `path_owners` o `GET /api/v1/projects/{org}/{proyecto}/path-owners?path=`, que además dicen si la ruta está en una zona protegida. Si CODEOWNERS tiene líneas que no hacen nada o nombra a quien no existe, se dice al verlo (a quien puede arreglarlo), con `jh codeowners org/proyecto` y la herramienta `check_codeowners`. Esas dos cruzan además las reglas con los archivos: cuáles no alcanzan ninguno, cuáles quedan tapadas por otra posterior y cuántos archivos no tienen responsable. A quien puede ver los accesos del proyecto le dicen también qué responsables no lo pueden leer.

**La ficha del proyecto**: para empezar a trabajar en uno, `jh ficha org/proyecto`, la herramienta `project_card` o `GET /api/v1/projects/{org}/{proyecto}/card` dan en una llamada las carpetas, los lenguajes, las guías (`AGENTS.md`, `CLAUDE.md`, README, CONTRIBUTING), la licencia, cómo probar y construir (lo declarado en `jig.toml` y, si no, lo que se deduce de `go.mod`, `package.json` y los demás manifiestos), los responsables y las zonas protegidas. jighub no ejecuta ninguna de esas órdenes: son del proyecto, míralas antes de correrlas. En la web, **Acerca de**, en la portada, enlaza además la guía para agentes de la raíz (`AGENTS.md`, `CLAUDE.md` o `GEMINI.md`).

**Revisar la configuración**: `jh revisar-config org/proyecto`, la herramienta `check_config` o `GET /api/v1/projects/{org}/{proyecto}/config-check` dicen qué de `.jighub/` (plantillas, saludo, cambios de solo formato), `.editorconfig`, `CODEOWNERS` y las tareas y zonas protegidas de `jig.toml` no va a funcionar, con la ruta, la línea y qué hacer: un archivo mal nombrado o en otra carpeta, una plantilla que no se lee, una clave que el editor no entiende o una zona protegida cuya ruta no alcanza ningún archivo (y por eso no protege nada).

**Enlaces rotos de la documentación**: `jh revisar-enlaces org/proyecto`, la herramienta `check_doc_links` o `GET /api/v1/projects/{org}/{proyecto}/link-check` dan los enlaces relativos de los archivos `.md` que ya no llevan a ninguna parte (un archivo que se movió, se renombró o se borró, o una sección cuyo título cambió), con la línea y la ruta que probablemente se quería. Las direcciones de fuera no se visitan.

**Documentación que quedó atrás**: `jh docs-atrasadas org/proyecto`, la herramienta `stale_docs` o `GET /api/v1/projects/{org}/{proyecto}/stale-docs` dicen qué páginas de la wiki y qué `.md` del repositorio nombran archivos que cambiaron, se movieron o se borraron después de escribirlos, con el `@N` de cada uno. Con `--desde @N` (`since`), solo cuentan los cambios posteriores: `--desde` el anterior al tuyo dice qué dejaste atrás. Solo ve las rutas escritas enteras (desde la raíz o desde la carpeta del documento) y los enlaces a archivos del proyecto: que una página salga no dice que esté mal, y una que describe el código sin nombrar archivos no sale.

**Archivos vistos**: en la pestaña Archivos puedes marcar cada uno como visto (tecla `v`). Es solo tuyo. Si una versión nueva cambia un archivo que marcaste, vuelve a salir sin ver; los que no tocó siguen marcados. También desde `jh propuesta vistos org/proyecto 12` (`--poner`, `--quitar`, `--todos`), y para los archivos de un `@N`, `jh cambio vistos org/proyecto @40`. Por MCP, `list_viewed_files` y `mark_files_viewed`.

**A quién pedírselo**: si el proyecto tiene CODEOWNERS, la propuesta sugiere a los responsables de lo que toca. Después, hasta tres cuentas más por autoría, con el porqué («escribió el 40 % de lo que se cambia en X»): quienes escribieron las líneas que la propuesta cambia o responden por el agente que las escribió. Solo cuenta la autoría probada o un nombre de jig vinculado a una cuenta, solo salen quienes pueden unir en el proyecto, y nunca quien la propuso, quien responde por él ni quien puso algo en ella. Se ven en la página, junto a «Pedir revisión», y con `jh propuesta sugeridos org/proyecto 12`. Solo sugiere: no pide nada ni cambia lo que hace falta para unir. Con **Pedir revisión a los responsables** (ajustes de revisión del proyecto), al abrir una propuesta se les pide sola, hasta cinco; a un equipo, a una sola de sus personas. Una versión nueva que toca rutas de alguien que no respondía de nada en la anterior también se la pide; una petición retirada no vuelve por subir otra versión de lo mismo. No se pide a quien puso algo en la propuesta, porque su visto bueno no contaría. Encenderlo o apagarlo es cosa de una persona; un agente puede leerlo.

**Etiquetas según las rutas**: en la lista de propuestas, quien mantiene el proyecto escribe reglas «patrón = etiqueta», una por línea, con las rutas como en CODEOWNERS (por ejemplo `docs/** = documentación`). Al abrir una propuesta o subir una versión se le ponen las etiquetas de lo que toca. Solo pone, nunca quita, y la que alguien retira no vuelve. Valen todas las reglas que alcancen. Cambiarlas es cosa de una persona; con `jh propuesta ajustes org/proyecto --etiquetas-de reglas.txt`, la API o MCP un agente solo puede leerlas.

**Revisiones que se quedan quietas**: quien mantiene el proyecto puede pedir en la lista de propuestas un recordatorio tras unos días sin actividad (de 1 a 90; apagado si no se pide). Llega a quien tiene la revisión pedida y sin contestar, una vez por cada rato quieto, y no cierra nada. Desde la terminal, `jh propuesta ajustes org/proyecto --recordar 3`.

**A un equipo**: en una propuesta o en un cambio puedes pedirlo a `organización/equipo`, a cada persona suya o solo a una: la que menos revisiones tenga pendientes y, a igualdad, por turnos; quien puso en su perfil que está «ocupada» o «fuera» queda para cuando no hay otra persona. No se le pide a quien escribió el cambio, ni a quien responde por el agente que lo escribió, ni a quien no puede revisarlo.

**Reparto del equipo**: en la ficha del equipo, **Reparto de revisiones** hace que lo que se le pide no llegue a todo el equipo sino a una parte: a las personas que digas (de 1 a 10), **por turno** (a quien hace más que no se le pide) o **a quien menos tiene pendiente**. Viene apagado y lo cambia quien puede cambiar quién está en el equipo. Vale en propuestas y en cambios, también para lo que piden solas las rutas de CODEOWNERS (sin pasar de cinco por propuesta). Quien ya tiene la petición pendiente cuenta: volver a pedirla no suma a nadie. No cambia quién puede revisar, aprobar ni unir. Sin la web: `{{terminal}} equipo reparto acme nucleo carga --cuantos 2` (o `no` para apagarlo), `manage_team` con `action` `review_assignment`, o `PATCH /api/v1/orgs/{org}/teams/{team}` con `review_assignment`.

**Revisiones de agentes**: se ven marcadas con quién responde por el agente. Su visto bueno no cuenta como el de una persona: el cambio sigue en «sin revisar» y dice «Solo la revisó un agente» hasta que lo revise alguien. Sus reparos abiertos sí cuentan.
