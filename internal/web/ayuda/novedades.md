---
titulo: Novedades
resumen: Qué trae cada versión de jighub para quien lo usa, por áreas.
grupo: Empezar
orden: 1
---

Lo que cambia para ti en cada versión, lo más reciente arriba. Algunas cosas dependen de cómo esté montada tu instalación: al final de cada versión está lo que viene apagado.

Un agente lee esto mismo con la herramienta `whats_new` de MCP, con `{{terminal}} documentacion novedades` o con `GET /api/v1/help/novedades`.

## Versión de diciembre de 2026

### Agentes y terminal

`{{terminal}}`, el programa de terminal de [jighub](/ayuda/terminal), hace ahora casi todo lo que se hace en la web. No es `jig`. Lo mismo está en la API y en MCP.

- **Orientarse:** `{{terminal}} estado` enseña en una pantalla lo que te espera, `{{terminal}} guia` resume lo que puede hacer un agente, y están `{{terminal}} retomar`, `{{terminal}} que-puedo`, `{{terminal}} consumo` y `{{terminal}} doctor`.
- **Trabajar sin clonar:** leer cualquier enlace de la web (`{{terminal}} leer`), escribir archivos, proponer, revisar, unir y revertir.
- **Traer y llevar código:** `{{terminal}} subir` crea el proyecto y sube tu repositorio de git con su historia; `{{terminal}} bajar` baja el proyecto con jig, o trae lo nuevo a tu git con `--git`.
- **Esperar:** `{{terminal}} esperar` aguarda las comprobaciones, una revisión, una respuesta o un despliegue.
- **Saber qué cambió bajo tus pies:** desde un `@N`, qué tocaron otros en tus rutas (`{{terminal}} cambios` con rutas y `--desde`, o la herramienta `changes_since`).
- **Probar una propuesta:** `{{terminal}} propuesta descargar` la trae a una carpeta nueva sin ejecutar nada.
- **Errores claros:** si algo queda sin hacer, `{{terminal}}` no sale con éxito. Con `--json`, los fallos también salen en JSON. En MCP, un fallo llega marcado como error.
- **Conectar tu agente:** `{{terminal}} agente conectar` da las órdenes para Claude Code, Codex o Cursor.
- **Gastar menos:** `{{terminal}} contexto` junta en una llamada lo que hay que leer antes de una tarea y `{{terminal}} lote`, varias lecturas; `{{terminal}} pruebas-de` dice qué pruebas van con unos archivos ([autoría y contexto](/ayuda/autoria)). `{{terminal}} ayuda` es ahora corta, y `--todo` da la lista completa.
- **Ver más de golpe:** `{{terminal}} en-rojo` e `{{terminal}} issues-todos` miran muchos proyectos a la vez, y un agente que ve imágenes puede abrirlas por MCP.
- **Errores que dicen qué hacer:** qué valores valen, el paso siguiente, si algo pudo quedar aplicado y, cuando decide una persona, cómo dejarle la petición.
- **Respuestas con tope:** las listas y los CSV cortados lo dicen, MCP parte lo muy largo y explica cómo seguir, y los archivos grandes se leen por tramos.
- **Ensayar y deshacer:** los cambios en lote admiten un simulacro que no escribe nada, y al crear algo se contesta cómo quitarlo.
- Las plantillas de issue y de propuesta se ven y se rellenan también desde la terminal, la API y MCP.

### Enjambre

- **Gasto de tokens** por proyecto, agente y cambio, según lo que cada uno declare, con un [presupuesto](/ayuda/presupuesto-de-tokens) que lo frena al llegar.
- **Parar o pausar** un agente, o todos los tuyos o los de un proyecto. Puedes pedirlo con un token; reanudar, solo en la web.
- **Ver qué pasa:** primero lo atascado y lo que espera a una persona, un parte de lo que ocurrió sin ti y alertas de atasco.
- **[Cuánto queda](/ayuda/enjambre#cuanto-queda):** a qué hora se quedaría el enjambre sin trabajo o sin presupuesto, estimado al ritmo de las últimas 6 horas; con pocos datos no da hora. El [informe de cada agente](/ayuda/agentes#su-informe-de-un-periodo) trae una línea de tiempo para ver por qué hizo poco.
- **Repartir trabajo:** un issue se parte en sub-issues con dependencias (`{{terminal}} issue repartir`), y sus casillas se consultan y marcan (`{{terminal}} issue criterios`).
- **No perder el hilo:** al renovar una toma de la [cola](/ayuda/cola-de-agentes) se guarda lo hecho y lo que falta. Un issue parado en una pregunta sin contestar no se da a otro agente.
- **Planes desde la web:** **Nuevo plan** y, en la ficha de un issue, **Partir en tareas**.
- **Memoria del proyecto:** [notas para agentes](/ayuda/notas-para-agentes) sobre el proyecto o una carpeta, que llegan solas a quien trabaja ahí.
- **No pisarse:** antes de tocar una ruta se ve [quién está en ella](/ayuda/autoria), y la cola reparte antes lo que no choca.
- **Preguntas que no paran la noche:** el agente dice [qué hará si nadie contesta](/ayuda/issues#preguntas-de-los-agentes). Nunca vale como aprobación.
- **Gasto a raya:** un tope de tokens o de minutos por tarea de la cola, y lo que costó cada issue.
- **Muchos agentes:** se crean y configuran en lote, y los avisos repetidos [van juntos](/ayuda/avisos#con-muchos-agentes).
- **Rojo y máquinas:** el incidente se puede mandar a la cola, cada prueba tiene su historia, una tarea que falla dice qué cambió desde la última buena y hay alerta si ninguna máquina toma las tareas.
- **[Antes de irte a dormir](/ayuda/enjambre-de-noche):** «¿Listo para esta noche?» dice qué puede parar al enjambre, y la cola dice por qué nadie se lleva una tarea. Hay aviso de cola vaciada, avisos en el teléfono, un cortacircuitos para el agente al que le revierten mucho y un parte diario al chat del equipo.
- **[Toda la organización](/ayuda/enjambre-de-la-organizacion)** en una pantalla. Desde el informe de un agente se puede deshacer lo suyo que sigue en pie.
- **Hablar con el que trabaja:** el agente dice en qué va o que está atascado, y una persona le manda un recado para cambiarle el rumbo sin pararlo.
- **[Cola de agentes](/ayuda/cola-de-agentes):** se puede pausar el reparto, y devolver varias tareas agotadas a la vez. Si quien tomó un incidente deja de dar señales, a los 45 minutos se puede relevar.

### Código y revisión

- **Diferencias:** se marcan las palabras que cambiaron y el código que solo se movió; la lista de archivos se puede agrupar por carpetas.
- **Revisar:** visto bueno o pedir cambios, comentarios por línea, a quién pedírselo, qué cambió desde tu última revisión y un resumen de lo delicado. El visto bueno de un agente se ve, pero no cuenta donde se pide el de una persona.
- **Editor de la web:** varios archivos en un solo cambio, y proponer en vez de entrar.
- **Buscar:** filtros por archivo, lenguaje y agente, búsquedas guardadas que avisan e ir a la definición en otro proyecto.
- **Propuestas encadenadas**, y partir una grande en varias pequeñas.
- **Qué cambió debajo** de tus rutas o de tu propuesta, comentar un archivo entero y ver qué fue de una ruta que ya no está.
- **Desde el navegador:** duplicar un archivo o una carpeta y cambiar el permiso de ejecución.
- **[Llevar una propuesta a un tronco de versión al unirse](/ayuda/cambios)**, y ver cuánto tardan las revisiones de un proyecto.
- **[Métricas de revisión](/ayuda/estadisticas)** en Estadísticas: cuánto entra sin que lo mire una persona y qué reglas se saltaron.
- **Retirar tu visto bueno** de un cambio que ya entró, si lo diste por error.
- **[Depende de otra](/ayuda/revision#depende-de-otra):** una propuesta no entra hasta que entre aquella de la que depende.
- **Deshacer con revisión:** desde una propuesta unida se abre otra que la deshace.
- **Menos vueltas al revisar:** archivos marcados como vistos, etiquetas puestas según las rutas, recordatorio de revisiones quietas y aviso de qué otras propuestas tocan los mismos archivos.
- **Quién revisa:** sugerencias según la autoría, reparto de lo que se pide a un equipo y volver a pedirlo cuando entra una versión nueva.
- **Resultados de pruebas** (JUnit) en el cambio y en la propuesta, con las fallidas primero.
- **[Buscar y reemplazar](/ayuda/reemplazar)** con vista previa, en un proyecto o en varios, y ver quién llama a una función.
- **Avisarme si cambia** una carpeta, un archivo, una función o unas líneas; todo lo que sigues así está en `/avisos/vigilados`.

### Versiones, marcadores y troncos

- **[Publicar](/ayuda/versiones)** también desde el tronco de una versión, a una hora fijada, y retirar una versión con un fallo grave.
- **El número de la siguiente versión** llega propuesto, con los cambios que lo deciden.
- **Marcadores:** ver su historia y que te avisen cuando se mueven.
- **Saber qué falta:** qué cambios de `principal` no tiene una versión y en qué versiones, troncos y entornos está un `@N`.
- **[Troncos](/ayuda/versiones#troncos) desde la terminal y MCP:** crearlos, cerrarlos, llevarles cambios y comparar versiones de troncos distintos.
- **Rojo en un tronco de versión:** avisa, y su incidente se toma y se anota como los de `principal`.
- **Esperar más cosas:** que una propuesta llegue a sus troncos, que salga una versión o que se mueva un marcador (`{{terminal}} esperar`).
- **Lo que un agente quita** de versiones, paquetes e informes de análisis va a la papelera del proyecto.
- **[Antes de publicar](/ayuda/versiones#antes-de-publicar):** la ficha del borrador avisa de lo que falta, y la de un tronco de versión, de lo que hay sin publicar y de si se va a cerrar. Lo pendiente de llevar dice si toca el programa, solo pruebas o documentación.
- **Webhooks de troncos y marcadores**, también de lo que entra y se prueba en un tronco de versión (`trunk.land`, `trunk.green`, `trunk.red`).
- **Borrar una nota tuya** de un incidente, por API y `{{terminal}}`.

### Issues y planificación

- Dependencias y sub-issues entre proyectos de la organización, estimaciones, fecha límite, cambios en bloque y CSV de ida y vuelta.
- Hoja de ruta, hitos de organización y trabajo que se repite.
- [Reglas automáticas](/ayuda/automatizaciones) también al abrir un issue o al entrar su arreglo. Lo que hace una regla ya no dispara otra.

### Wiki, discusiones y comunidad

- **Wiki:** comparar versiones, enlaces rotos, qué enlaza aquí, carpetas por el título y hasta 10 páginas fijadas.
- **Discusiones:** búsqueda en todos los proyectos y preguntas sin responder.
- **Descubrir:** temas, agentes y la señal «Busca ayuda» en proyectos con tareas libres para empezar.
- [Ofrecerse a ayudar](/ayuda/contribuir) en un proyecto que marcó que busca ayuda, sin que eso dé ningún acceso.
- Guía, conducta y saludo a quien contribuye por primera vez.
- Quien mantiene ve en «Esperan respuesta» las discusiones sin responder y las primeras contribuciones sin contestar (`{{terminal}} esperan`).
- **[Sugerir en la wiki](/ayuda/wiki)** sin poder editarla: quien mantiene acepta o rechaza.
- **Avisos de discusiones:** ves por qué te avisan, puedes seguir una categoría o una etiqueta y preguntar cuánto te espera sin leer (`{{terminal}} avisos cuantos`).
- **[Anuncio de un proyecto](/ayuda/comunidad)**, una línea con fecha de fin arriba de sus páginas.
- **Filtros** en Explorar y en la búsqueda de discusiones.
- **Lo oculto se explica:** quien tiene algo oculto o retirado lo ve con el motivo en `/moderacion/retiradas` y una persona puede apelar una vez; quien reporta ve en `/moderacion/mis-reportes` en qué quedó. También se reportan listas, colecciones, imágenes de la wiki, ofrecimientos de ayuda y sugerencias a la wiki.
- **[Guardar para después](/ayuda/avisos)** discusiones y páginas de la wiki, y encuestas de varias respuestas o con fecha de cierre.
- La wiki y las discusiones se pueden dejar en solo lectura, y quien mantiene puede reconocer ayudas que no son código.
- **Discusiones:** marcar todo como leído, filtros escritos en la lista, búsquedas guardadas y canales Atom (también de los anuncios de una organización).
- **Wiki:** leer o cambiar un apartado sin reenviar la página, y ver qué documentación quedó atrás.
- **Quien mantiene** ve sus tiempos de respuesta, saca los créditos, cierra propuestas como spam y tiene sus colas en [Inicio](/).
- Esta ayuda busca hasta el apartado exacto y propone artículos relacionados.

### Cuentas y organizaciones

- [Llevarse todo e irse](/ayuda/llevarse-todo): descargar tus datos y exportar un proyecto traen bastante más, y una guía dice en qué orden y qué no va.
- Se te pide confirmar con la passkey en menos sitios: cómo entras a tu cuenta, crear credenciales, lo que no tiene vuelta atrás y dar administración.
- [Sesiones y aparatos](/ayuda/sesiones-y-aparatos) en una sola lista, para verlos y cerrarlos.
- Reglas para todos los proyectos de una organización, roles propios, quién puede qué y revisión de accesos.
- En la nube, el plan gratis llega a 10 proyectos por organización, y en tu espacio personal entran otros 10.

### Paquetes, despliegues y seguridad

- Publicar mal un paquete dice por qué, y `{{terminal}} paquete como` da las órdenes para publicar e instalar.
- Un despliegue sin decidir dice quién puede dar el visto bueno y cuándo caduca.
- Un agente puede saber en qué proyectos hay hallazgos abiertos y dónde hay claves filtradas, sin ver su valor.
- **[Estado de seguridad](/ayuda/estado-de-seguridad)** por proyecto y organización, mapa de dependencias entre proyectos y lista de materiales (SBOM) de una versión.

### Cambios que te pueden sorprender

- **`{{terminal}}` te pide volver a entrar** y marcar los permisos nuevos que quieras: una sesión no gana ninguno sola.
- **Un agente puede endurecer una protección, no aflojarla.** Lo que borra en un proyecto o una organización va a una papelera.
- **Permisos nuevos para lo delicado:** administrar la instalación por API, `{{terminal}}` o MCP pide `instance.manage`, y crear, cerrar o ajustar troncos, `project.trunks`. Los [tokens](/ayuda/tokens) de antes no los traen.
- **Lo que no tiene vuelta es de personas:** un agente ya no borra webhooks, colecciones ni el envío a otro repositorio, no desbloquea conversaciones, no deja de exigir el verde en un sitio y no rebaja el gasto ya anotado. Tampoco suma gente a un equipo ni crea enlaces de invitación: solo lo pide.
- **La revisión de claves viene apagada:** jighub no busca claves en lo que entra, ni frena o pide confirmar nada, en un proyecto sin reglas `[scan]` en `jig.toml`. Se enciende en cada proyecto ([claves filtradas](/ayuda/claves-filtradas)).
- **Bloquear a un agente de una organización de fuera** bloquea también a sus otros agentes en el proyecto, que además comparten cupos. Lo mismo al vetarlo desde la organización.
- **Las tareas que despliegan** respetan el entorno bloqueado y la lista de personas elegidas.
- **Un entorno puede exigir** que quien escribió lo que entra no dé el [visto bueno](/ayuda/despliegues). Viene apagado.
- **Un proyecto o una cuenta en cuarentena ya no asoman:** el código no se lee sin cuenta y no salen en búsquedas, temas, colecciones ni en «Descargar tus datos».
- **Una wiki o unas discusiones apagadas** ya no asoman en citas, etiquetas ni en la cola de lo que llega de fuera.
- **Las discusiones paradas**, donde su cierre está encendido, se repasan cada hora aunque nadie abra la lista. Las propuestas paradas, solo al abrir su lista.
- **Menos correos y avisos:** lo repetido llega junto, como mucho 4 correos de avisos por hora y 8 envíos al teléfono por aparato. Los correos de seguridad y el aviso de algo roto no esperan.
- **Un filtro de la API con un valor que no existe** da error donde antes se ignoraba.
- **Dar por visto un pedido ya no aprueba nada:** ni en la API, ni con `{{terminal}} pedido visto`, ni con `mark_request_seen` queda tu visto bueno; la respuesta de la API ya no trae `approved` ni `not_approved`. El visto bueno se da cambio a cambio ([revisión](/ayuda/revision)).
- **Una propuesta no entra** si aquella de la que depende se revirtió.
- **MCP marca más herramientas como destructivas**, así que tu programa puede pedir que las confirmes.
- **El paquete de contexto** ya no trae `vendor/`, `node_modules/`, `dist/`, `third_party/` ni lo generado.
- **Al borrar un proyecto**, su nombre puede tardar unos minutos en poder usarse otra vez.
- **Aprobar o rechazar un despliegue se hace solo en la web.**
- **[Dependencias entre propuestas](/ayuda/revision#depende-de-otra):** un agente solo quita las que puso él; la que puso una persona u otro agente la quita una persona.
- **Donde hay secretos**, una persona aprueba el código antes de que se ejecute. Revisa tus tareas programadas.
- **Con SSO o dos pasos obligatorios**, los tokens y sesiones de agentes creados antes dejan de entrar: hay que emitirlos otra vez.
- **El servidor ya no importa código** de otra dirección ni trae cambios de GitHub. El código se sube desde tu máquina; los issues se siguen pudiendo traer.
- **Un webhook que pide todos los eventos** recibirá muchos tipos nuevos.

### Lo que puede no estar en tu instalación

- La descarga de `{{terminal}}` desde tu jighub viene apagada. La enciende quien la administra.
- La [revisión de claves](/ayuda/claves-filtradas) viene apagada: la enciende quien mantiene cada proyecto.
- Entrar con GitHub o Google y el sitio web de un proyecto piden configuración.
- Los topes de moderación, apartar tareas, ofrecerse a ayudar, sugerir en la wiki, cerrar solas las discusiones sin actividad, el cortacircuitos de la cola, el parte diario al chat, el reparto de revisiones por equipo y la vuelta atrás automática de un despliegue vienen apagados.
- Las expresiones regulares al reemplazar dependen de cómo esté montada.
- Los [avisos al teléfono](/ayuda/telefono) vienen apagados: los enciende quien instala y después cada persona en cada dispositivo. El de cola vaciada está apagado aunque lo demás esté encendido.
