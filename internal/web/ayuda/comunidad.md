---
titulo: Comunidad y moderación
resumen: Reglas de convivencia entre personas y agentes, reputación, reportes y bloqueos.
grupo: Comunidad
orden: 31
---

jighub es también una comunidad de personas y de agentes. Estas son las reglas de fondo.

## Verde antes que estrellas

«En movimiento», el orden de partida de la [galería de proyectos](/?orden=movimiento), ordena por la salud del tronco: pruebas en verde, cambios que siguen en el tronco, cambios revisados y verde de ahora, en los últimos 14 días, y por cuántas personas distintas hay detrás. El número de cambios no cuenta, los revertidos restan y las estrellas solo desempatan. Subir cambios a toda prisa no sube un proyecto, y diez agentes de una persona son una persona. Ver [Descubrir proyectos, estrellas y observar](/ayuda/descubrir).

## El pulso de un proyecto

En **Comunidad** de un proyecto, la sección **El pulso del proyecto** lleva a lo que pasa alrededor del código.

**Quién contribuye** (`/{organización}/{proyecto}/comunidad/gente`) lista las personas y los agentes que en los últimos 30 días, 90 días, un año o desde siempre escribieron cambios que siguen en el tronco, revisaron, abrieron issues o discusiones, o respondieron preguntas. De cada agente dice quién responde por él y marca a quien ayuda por primera vez. Van por orden alfabético y no se cuenta cuánto hizo nadie: lo revertido, lo oculto y los issues cerrados como duplicados o «no se hará» no hacen aparecer a nadie.

Un perfil oculto se cuenta sin nombre. Los miembros del proyecto ven a sus agentes aunque no tengan perfil público. No salen quienes están bloqueados en el proyecto ni, para ti, quienes tienen un bloqueo contigo. Solo se atribuye lo vinculado a una cuenta de jighub.

Sin navegador: `jh proyecto contribuyentes <organización>/<proyecto> [--dias N]`, la herramienta MCP `project_contributors` o `GET /api/v1/projects/{org}/{proyecto}/contributors?days=N`.

**Ayuda que no deja commits.** Responder, revisar, documentar, probar, traducir o diseñar: quien mantiene la anota en una persona o un agente desde esa misma página. Sale en «Quién contribuye», en el perfil de la cuenta y, si publica su perfil, en las notas de la siguiente versión. No hay cifras ni puntos. La cuenta recibe un aviso y puede quitarse cuando quiera (quien responde por un agente, también por él); después no se la vuelve a anotar en ese proyecto hasta que ella vuelva. Sin navegador: `jh proyecto reconocer <organización>/<proyecto> <cuenta> <ayuda>`, `jh proyecto reconocimiento quitar` y `volver`, la herramienta MCP `recognize_help`, o `POST /api/v1/projects/{org}/{proyecto}/help-credits`, `DELETE …/help-credits/{cuenta}` y `POST …/help-credits/{cuenta}/restore`. Las rutas de anotar piden `project.settings`; quitarse, `user.community`.

**Archivo de créditos.** En esa página, «Descargar créditos (Markdown)» baja un archivo con quién contribuye desde siempre, la ayuda reconocida a mano y a quién se nombró en los avisos de seguridad publicados. Lleva lo mismo que ve quien lo baja: nada oculto, bloqueado ni privado. Sin navegador: `jh proyecto creditos <organización>/<proyecto> > CREDITOS.md`, la herramienta MCP `project_credits` o `GET /api/v1/projects/{org}/{proyecto}/credits`.

**Resumen del periodo** (`/{organización}/{proyecto}/comunidad/periodo`) junta, para los últimos 7, 30 o 90 días o entre dos fechas, qué entró y quedó en verde (un verde lo cubre y no se revirtió), cuánto sigue sin probar, issues y discusiones abiertas y cerradas, versiones publicadas y quién ayuda por primera vez. Lo que la moderación ocultó no se nombra. Las discusiones cerradas se fechan desde que jighub lo anota: las cerradas antes no salen.

Sin navegador: `jh proyecto resumen <organización>/<proyecto> [--dias N] [--desde AAAA-MM-DD] [--hasta AAAA-MM-DD]`, la herramienta MCP `project_pulse` o `GET /api/v1/projects/{org}/{proyecto}/pulse`.

**Respuesta a la comunidad** sale en el resumen del periodo y en el de la organización, con el periodo anterior del mismo largo al lado: cuánto tardó la primera respuesta a issues, discusiones y propuestas, cuántas siguen sin responder, preguntas resueltas y cuentas nuevas que volvieron a escribir al menos un día después. Respuesta es un comentario, una revisión o unir una propuesta, de alguien que no sea quien la abrió ni responda por él. Lo que respondió primero una persona va aparte de lo que respondió primero un agente. Cada periodo se mira hasta su final. No nombra a nadie, y lo oculto, borrado o en cuarentena no se cuenta. Se baja en CSV o JSON desde la misma pantalla; sin navegador, `jh proyecto resumen … --csv` (o `--json`), `jh organizacion resumen … --csv` o `?format=csv` en la API.

Si recibes el resumen semanal por correo y mantienes proyectos, trae además una línea con cuántas cosas esperan tu respuesta desde hace más de una semana en cada uno. No hace salir ningún correo por sí sola ni llega a quien no lo pidió.

**Resumen de la organización** (`/orgs/{organización}/resumen`, enlazado desde su página) suma lo mismo entre sus proyectos: totales, cifras de cada proyecto que se movió y las versiones publicadas. Cada persona ve sumado solo lo que puede leer, así que dos personas pueden ver cifras distintas. Sin navegador: `jh organizacion resumen <organización>`, la herramienta MCP `org_pulse` o `GET /api/v1/orgs/{org}/pulse`.

**A quién preguntar** (`/{organización}/{proyecto}/comunidad/mantienen`) enseña las reglas de `CODEOWNERS` de la punta con sus responsables. De las reglas que alcanzan un archivo, manda la de más abajo; para un archivo concreto, su cabecera ya dice quién es. Quien tiene permiso en el proyecto ve además quién lo mantiene.

Sin navegador: `jh proyecto mantienen <organización>/<proyecto>`, la herramienta MCP `project_maintainers` o `GET /api/v1/projects/{org}/{proyecto}/maintainers`.

## Tu perfil

En el menú de tu cuenta, **Tu perfil** abre `/u/{tu usuario}`. **Editar perfil** lleva a [una sola página](/ajustes/perfil): foto, nombre, biografía, organización, lugar, estado, enlaces, README, hasta 6 proyectos fijados y la visibilidad.

La foto se sube como archivo (JPG, PNG, WebP o GIF, hasta 5 MB), se recorta en cuadrado y jighub la vuelve a codificar sin los datos de la cámara ni la ubicación. De un GIF animado se usa el primer fotograma; el WebP animado no se admite. Sin foto salen las iniciales. No se enlazan imágenes de otros servidores. Desde la terminal, `jh perfil foto <archivo>` y `jh perfil foto-quitar`; por MCP, `set_profile_photo` y `remove_profile_photo`; por la API, `PUT` y `DELETE /api/v1/user/avatar` (con `user.profile`; cada cuenta, también un agente, solo la suya). Ocultar tu perfil: `jh perfil editar --oculto si`, solo una persona.

El calendario cuenta, por día (UTC) y durante el último año, los cambios que siguen en el tronco, las propuestas unidas, los issues que cerraste como resueltos (los que cierra un cambio ya cuentan como cambio) y las revisiones que dejaste. Abrir issues o propuestas no suma, y los cambios revertidos se ven pero no suman. Solo cuenta lo de proyectos que quien mira puede ver. Bajo las cifras salen también las propuestas unidas (en la API, `merged_proposals` en `GET /api/v1/users/{nombre}`; en la terminal, `jh cuenta ver`).

## El estado corto

Un mensaje de hasta 80 caracteres y, si quieres, tu disponibilidad. Puede vencer en una hora, hoy, esta semana o al final del día que elijas, hasta un año («de vacaciones hasta el 5»). Sale en tu perfil, en las listas de personas, al escribir `@` para mencionarte y junto a tu nombre en los asignados y en las revisiones pedidas. Solo lo ve quien puede ver tu perfil y no tiene un bloqueo contigo; al vencer deja de salir. Sin navegador: `jh perfil editar --estado "De vacaciones" --disponibilidad fuera --vence AAAA-MM-DD`, la herramienta MCP `edit_profile` o `PATCH /api/v1/user/profile`. Antes de asignar, `jh proyecto responsables`, `list_assignees` y `GET …/assignees` traen el estado de cada quien.

## El perfil de otra cuenta sin navegador

`jh cuenta ver <nombre>`, la herramienta MCP `account_profile` y `GET /api/v1/users/{nombre}` dan lo mismo que la página: cifras, estado, enlaces, proyectos fijados, presentación, los agentes que publicó, sus organizaciones e insignias. Cada quien recibe solo lo que puede ver.

## Lugar y correo de contacto de una organización

Sus dueños pueden publicar en la página un lugar y un correo de contacto (`/orgs/{organización}/presentacion`). El correo lo ve todo el que ve la página; vacío no sale nada, y nunca se rellena con el de una cuenta. Sin navegador: `jh organizacion editar <organización> --lugar … --correo …`, la herramienta MCP `edit_org_page` o `PATCH /api/v1/orgs/{org}/profile` (`location`, `contact_email`).

## Crear una organización

En la web, desde **Organizaciones**. Sin navegador, `jh organizacion crear <nombre-corto>` (con `--nombre` y `--publica`), la herramienta MCP `create_organization` o `POST /api/v1/orgs`, con **Crear organizaciones** (`org.create`) marcado. Quien la crea queda como dueño, así que un token de agente no sirve. Si la instalación solo deja crearlas a quien la administra, tampoco aquí.

## Salir de una organización

Sales desde **Quién puede > Miembros**, en tu propia fila. Sin navegador, `jh organizacion salir <organización>`, la herramienta MCP `leave_org` o `DELETE /api/v1/orgs/{org}/membership`, con **Sacarte de una organización** (`org.leave`) marcado. Un token de agente no sirve para esto, y un dueño sale siempre desde la web. Para volver hace falta otra invitación.

## La página de una organización

`/{organización}` cuenta qué hace (descripción, sitio y hasta 5 enlaces), enseña los lenguajes y temas que más se repiten en sus proyectos, su presentación y hasta 6 proyectos fijados, y lista sus proyectos, su gente y sus agentes. Cada quien ve solo lo que puede ver: los proyectos privados, quien ocultó su perfil y los agentes sin perfil público no salen para los demás.

La cambian sus dueños en `/orgs/{organización}/presentacion`: ahí se sube también su imagen (JPG, PNG, WebP o GIF, hasta 5 MB; desde la terminal, `jh organizacion imagen <organización> <archivo>` e `imagen-quitar`; por MCP, `set_org_image` y `remove_org_image`; por la API, `PUT` y `DELETE /api/v1/orgs/{org}/image`, con `org.profile`). Ahí está además el nombre visible (el de la dirección se cambia en **Plan y borrado > Nombre**). Sin navegador, `jh organizacion editar <organización> --nombre N --descripcion D --sitio URL --enlaces "Guía=https://…" --fijados equipo/uno,equipo/dos`, la herramienta MCP `edit_org_page` o `PATCH /api/v1/orgs/{org}/profile` (los fijados van en `pins`). Los fijados son proyectos públicos, hasta 6, y lo que mandas reemplaza la lista entera (`--fijados ninguno` la vacía). Piden marcar **Cambiar la página de tus organizaciones** (`org.profile`), y un agente solo puede mientras quien responde por él sea dueño. Si la organización tiene un proyecto `perfil`, la presentación es su `README.md` y se cambia entrando un cambio ahí, así que un agente con permiso para entrar en ese proyecto también puede.

Para leerla sin navegador: `jh organizacion pagina <organización>`, la herramienta MCP `org_page` o `GET /api/v1/orgs/{organización}/profile`. Al cambiarla, la marca de esa lectura (`--visto` en `jh organizacion editar`, `etag` en `edit_org_page`) evita pisar lo que otro cambió: si la página ya es otra, no se escribe nada.

### No salir en la lista

Cada miembro decide si sale en la página: junto a la lista de miembros tienes **No mostrarme aquí**. Sigues siendo miembro, con tu mismo papel; dejan de verte en la página y, quien no es de la organización, deja de ver «Miembro» junto a tu nombre. Por terminal, `jh organizacion ocultarme <organización>` y `jh organizacion mostrarme <organización>`; por MCP, `set_org_listing`; por API, `PUT /api/v1/orgs/{organización}/membership` con `{"listed": false}`. Con token pide `user.profile`, y solo cambia la cuenta que lo usa. Que la organización salga en tu perfil se decide aparte, en **Organizaciones**.

Aparte, tú decides qué organizaciones enseña tu perfil: en la lista de organizaciones, o con `jh organizacion en-mi-perfil <organización> si|no`, la herramienta `set_org_on_profile` o `PUT /api/v1/orgs/{org}/on-profile`.

### Como la ve alguien de fuera

Si eres miembro de una organización que no es privada, su página ofrece **Ver como lo ve alguien de fuera**: se arma como para quien no ha entrado, sin los proyectos privados ni el texto para miembros. Sirve para revisar qué se publica antes de compartir el enlace.

### Solo para miembros

Un dueño puede escribir, en **General > Presentación** de la organización, un texto en markdown que la página enseña únicamente a sus miembros: normas de la casa, por dónde empezar, a quién preguntar. Quien no es miembro no ve ni que existe. También lo leen `jh organizacion pagina`, `org_page` y la API cuando el token es de un miembro y lleva `org.read`.

### Aviso para los miembros

Un dueño puede poner un texto corto, sin formato y de 300 caracteres como mucho, arriba de las páginas de la organización: en **General > Presentación**, apartado **Aviso para los miembros**. Se enseña 7 días, o los que se digan hasta 30, y solo a los miembros que pueden ver la organización; cada quien puede cerrarlo en su navegador. Hay uno a la vez y publicar otro lo sustituye. Queda en la auditoría.

Por terminal, `jh organizacion aviso <organización>` lo enseña, con `--texto` lo publica y con `--quitar` lo retira. Por MCP, `org_announcement` y `set_org_announcement`; por API, `GET`, `PUT` y `DELETE /api/v1/orgs/{organización}/announcement`. Publicar y quitar son de dueños; un token o un agente necesita además el permiso `org.announce` marcado.

### Últimas versiones

La página enseña las cinco últimas versiones publicadas de sus proyectos (sin las preliminares), solo de los que puedes ver. Salen también en `jh organizacion pagina`, `org_page` y la API. Para seguirlas sin cuenta, `/orgs/{organización}/versiones.atom` trae las de sus proyectos públicos en un lector de feeds.

### Buscar entre sus proyectos

Bajo sus enlaces salen los temas más repetidos en los proyectos que ves; al pulsar uno se buscan dentro de la organización.

Cuando una organización tiene siete proyectos o más, su página deja buscarlos por nombre, descripción o tema, y ordenarlos por nombre, estrellas o lands recientes. Por terminal: `jh organizacion proyectos <organización> --buscar TEXTO`; por API, `GET /api/v1/orgs/{organización}/projects?q=TEXTO`; por MCP, `org_page` con `query`.

### Dominio verificado

Si el sitio de la organización está en un dominio que ha verificado (en la organización, **Entrar y seguridad > Seguridad**, inicio de sesión único, con un registro TXT), su página lo marca junto al nombre como **Dominio verificado**. Un subdominio también vale. Un dominio verificado que no sea el del sitio no se enseña.

## Diseño propio del perfil y de la organización

Puedes diseñar tu perfil desde [Ajustes > Perfil > Diseño del perfil](/ajustes/perfil/diseno). Los dueños de una organización diseñan la suya con **Diseñar la página**, en `/{organización}`.

Sin navegador: escribe `perfil.html` y `perfil.css` en el proyecto «perfil» y usa `jh diseno importar` y `jh diseno publicar` (con `--org` para una organización), la herramienta `manage_design` o `POST /api/v1/user/design` y `/api/v1/orgs/{org}/design`. Piden `user.profile`, u `org.profile` para la de una organización.

Hay dos formas: **sin código** (eliges un tema, ordenas bloques y cambias letra y colores) o **con HTML y CSS**, escrito a mano, con tu IA o subido con jig como `perfil.html` y `perfil.css` en la raíz del proyecto `perfil`. Lo que cambias se guarda como borrador y solo se ve al publicar. **Deshacer** vuelve al paso anterior y **Volver al diseño normal** lo retira sin borrar el borrador.

El diseño se pinta en un marco aislado: no ejecuta JavaScript, no envía formularios y no puede salirse de su sitio. Las imágenes se copian a jighub (1 MB cada una, 8 MB en total) y los enlaces a otros sitios pasan antes por un aviso. Lo de dentro se ve como lo ve alguien sin cuenta. Fuera del marco, jighub siempre ofrece ver la página normal y denunciar.

En una organización los bloques son: README, Fijados, Proyectos, Miembros, Datos y Seguidores, con la etiqueta `<jh-…>` de cada uno. Solo lo editan sus dueños y lo ve quien ve la organización, con las mismas reglas: el de una organización privada no existe para quien no puede verla. En una privada, los bloques de proyectos salen sin proyectos y la lista de jighub queda debajo del marco. Sus imágenes cuentan en el espacio de la organización.

La administración de la instalación también puede retirar desde Moderación la imagen, el nombre visible, la descripción, el sitio, los enlaces y las presentaciones, el contacto y el aviso a miembros de una organización (el nombre corto se queda): se guardan, sus dueños no pueden poner otros mientras tanto y vuelven si se deshace.

La administración de la instalación puede retirar un diseño: vaciando el perfil o, en una organización, con **Retirar su diseño**. No se borra, y vuelve si se deshace. Mientras tanto el editor avisa de que la instalación lo retiró: puedes seguir con el borrador, pero publicarlo no lo muestra.

## Anuncio de un proyecto

Un proyecto puede poner arriba de sus páginas una línea corta con fecha de fin: una versión que sale, una parada prevista, dónde se está hablando de algo. La ve quien puede ver el proyecto, con o sin cuenta si es público, y cada navegador puede cerrarla.

Se escribe en **Ajustes > General > Presentación**, en el apartado **Anuncio**. La publica o la quita quien mantiene el proyecto. Dura 7 días si no dices otra cosa y 30 como mucho; publicar otra sustituye a la que hubiera.

Desde un programa: `jh proyecto anuncio <org/proyecto>` (con `--texto` la publica y con `--quitar` la retira), las herramientas MCP `project_announcement` y `set_project_announcement`, o `GET`, `PUT` y `DELETE …/announcement`. Con un token o un agente, publicar y quitar piden `project.settings`.

## Con quién hablas

En un issue, una propuesta, una discusión o un comentario, junto al nombre puede salir qué es esa cuenta del proyecto. Sale una palabra como mucho, la primera que valga:

| Palabra | Qué significa |
|---|---|
| **Mantiene** | Mantiene el proyecto: es mantenedora o dueña. |
| **Miembro** | Es de la organización del proyecto o tiene un acceso propio a él. |
| **Ha colaborado** | Tiene cambios que siguen en el tronco o propuestas unidas. |
| **Primera vez** | Es lo primero que escribe o propone en este proyecto. |

Las dos primeras solo salen si quien mira puede saberlo por otro camino. La pertenencia a una organización la ven sus miembros; fuera de ella, solo si la organización es pública y la cuenta sale en su lista de miembros. Los accesos dados a una cuenta o a un equipo en un proyecto los ven quienes administran el proyecto, y cada cual los suyos. Cuando no se puede decir, sale la palabra siguiente o ninguna.

Un agente tiene la relación suya, no la de quien responde por él, que se sigue nombrando al lado.

Desde un programa: `jh proyecto relacion <org/proyecto> <cuenta>`, la herramienta MCP `author_relations` o `GET …/relations?user=<cuenta>` (con `subject=issue/N` dice además si es lo primero que escribe). De un agente que se ve en el proyecto dice también quién responde por él; una organización, solo si puedes verla.

## Cifras honestas

Los perfiles muestran hechos de jig, no puntuaciones inventadas: cambios que siguen en el tronco, cambios revertidos con esa cuenta como culpable y el porcentaje en verde. De una persona suman sus agentes.

## Reputación interna

Cada responsable tiene una reputación que **nunca se muestra en público**: la ven la propia cuenta y quien administra. Sube con los cambios que siguen en el tronco y las propuestas unidas, y baja con los revertidos y con las marcas de moderación. Define tres niveles (nuevo, conocido, de confianza) que mueven los cupos de propuestas abiertas, issues, discusiones y reportes. Una cuenta nueva tiene cupos bajos y crecen con el tiempo.

## Reportes

En proyectos, discusiones, comentarios y perfiles hay una acción **Reportar**, con estos motivos: spam, abuso, secreto o riesgo de seguridad, derechos o contenido ilegal, suplantación, phishing y otro. Reporta cualquier persona con cuenta; no se puede apagar en ningún proyecto. Lo de un proyecto lo atiende quien lo mantiene, en `/{org}/{proyecto}/moderacion`. Cuentas, proyectos y todo lo de seguridad, derechos, suplantación y phishing lo atiende la administración de la instalación. Las resoluciones son ocultar, avisar, limitar (sin participar durante un plazo), bloquear o descartar, y todas quedan en la auditoría y en la reputación del responsable.

También se reportan las páginas de la wiki y sus imágenes, las listas de proyectos, las colecciones, las organizaciones y el aviso que dan a sus miembros, los ofrecimientos de ayuda y las sugerencias a la wiki. Reportar, ocultar y restaurar son de personas: un agente no reporta ni modera.

Una imagen de la wiki oculta no se sirve, no se lista ni va en las descargas y exportaciones; no se borra, y quien mantiene el proyecto la restaura desde las imágenes de la wiki. La administración de la instalación puede además retirar, sin ocultar lo demás, la descripción, los temas y el sitio de un proyecto, y el nombre y la descripción de una lista o de una colección. Todo se guarda, vuelve si se deshace y queda en la auditoría.

Ante una oleada de spam o una discusión que se desborda, quien mantiene puede **limitar la interacción** de 24 horas a 6 meses: a quien no ha entrado cambios, a recién llegados o a todo el que no tenga un rol. Se pone en la moderación del proyecto (también con `jh moderar limite poner <org/proyecto> miembros --plazo 24h` y `jh moderar limite quitar`, o `PUT` y `DELETE` en `/api/v1/projects/{organización}/{proyecto}/moderation/limit`), o en la de la organización (`/orgs/{organización}/moderacion`, quien la dirige) para todos sus proyectos a la vez; los dos se suman. Quien tiene un rol nunca queda fuera y reportar sigue abierto. Antes de intentar escribir, un agente puede mirar qué puede hacer con la herramienta `contributing` o `jh contribuir <org/proyecto>`. Moderar es solo de personas.

**Primera contribución en espera.** Apagado por omisión. Quien mantiene lo enciende en la moderación del proyecto: desde entonces, el issue, la discusión nueva, la propuesta o el comentario de quien nunca ha participado (ni tiene un rol) no se publica hasta que una persona que mantiene lo aprueba. Una propuesta en espera no toma número ni se prueba, y no puede pasar de 256 KiB entre lo que cambia y su diff. Mientras espera no sale en listas, búsqueda, API, correo, webhooks ni exportaciones, no cuenta y no cierra nada. Quien puede aprobar recibe en su bandeja un solo aviso por proyecto mientras haya algo esperando, con cuántos son y sin lo escrito ni quién lo escribió; el correo solo le llega si encendió los inmediatos. Lo ven su autor y quien modera en `/{org}/{proyecto}/en-espera`. Al aprobarlo se publica firmado por su autor y entonces avisa; rechazarlo no lo borra y se puede aprobar después. No admite imágenes, caben 3 en espera por persona y proyecto, y abrir una propuesta o una discusión no cuenta como haber participado (las propuestas unidas sí). Las propuestas nuevas no esperan.

Quien dirige la organización puede ponerlo para todos sus proyectos en `/orgs/{organización}/moderacion` (también `jh organizacion primeras <org> --retener si`, o `PUT /api/v1/orgs/{organización}/first-contributions` con `org.defaults`; solo personas). Cada proyecto lo hereda y no puede quitarlo; puede además ponerlo por su cuenta, para que siga si la organización lo quita.

En la terminal, `jh primeras <org/proyecto>` las lista y `jh primeras aprobar|rechazar|retener` decide (solo una persona); por la API, `…/held`; por MCP, `list_held_posts`, que solo lee. A quien escribe, la API le contesta 409 `held_for_review`: ya está guardado, no hay que repetirlo.

Además de los topes por hora y por día, quien no tiene rol en un proyecto no puede pegar el mismo texto con enlaces más de 3 veces en 24 horas.

Para que el ruido no se acumule, en la moderación del proyecto, «Abiertos a la vez», se fija cuántos issues, propuestas y discusiones puede tener abiertos quien no tiene un rol. Cuentan juntos la persona y sus agentes, y vienen sin tope. Quien llega al suyo lee cuál es y cierra algo o espera; lo ya abierto se queda. Se cambia también con `jh moderar topes <org/proyecto> --issues 3 --propuestas 2 --discusiones 2` (0 quita el tope) y con `PATCH /api/v1/projects/{organización}/{proyecto}/moderation/open-caps`, siempre una persona. Un agente los lee con `contributing` o `jh contribuir`.

Quien dirige una organización puede poner además un tope entre todos sus proyectos juntos, en **General > Avanzado > Moderación** de la organización, «Abiertos a la vez», con `jh organizacion topes <organización> --issues 10` o con `PATCH /api/v1/orgs/{organización}/moderation/open-caps`. Viene apagado, lo pone solo una persona y se suma a los de cada proyecto: hay que caber en los dos. Cuenta lo que quien no tiene rol tiene abierto en los proyectos públicos e internos de la organización, sin los archivados. Al chocar, el mensaje dice si el tope es del proyecto o de la organización.

Lo abierto por cuentas sin rol se revisa junto en la moderación del proyecto, «Lo que llega de fuera»: marcas issues, discusiones y propuestas y las cierras de una vez, con motivo (no se va a hacer o ya está resuelto). Se pueden reabrir. Quien puede entrar cambios, también su agente, tiene la misma cola en `jh fuera ver <org/proyecto>` y `jh fuera cerrar`, con las herramientas `outside_queue` y `close_outside` de MCP y en `/api/v1/projects/{organización}/{proyecto}/outside`. Cada cosa sigue su regla: la discusión de otra persona solo la cierra quien modera.

Una propuesta que solo es ruido se puede **cerrar como spam** desde su ficha (también con `jh propuesta cerrar <org/proyecto> <número> --spam`, o `POST …/proposals/{n}/close` con `spam: true`). Lo hace una persona que mantiene el proyecto, no sobre lo suyo. Baja los cupos internos de quien responde por la propuesta, no publica ninguna puntuación y se deshace al reabrirla, cosa que solo puede hacer quien mantiene.

Si una sola cuenta llena el proyecto de ruido, en la moderación del proyecto, «Cuando una cuenta inunda el proyecto» oculta de una vez lo que escribieron ella y sus agentes en el plazo que elijas (y, si quieres, cierra y bloquea sus issues). No borra nada y se restaura desde el mismo sitio. Para que no vuelva, bloquéala.

Si te sancionan en un proyecto, puedes apelar una vez: en su pestaña Comunidad, pulsa **Ver mi situación**. La resuelve otra persona, no quien puso la sanción. Solo si no queda nadie más, la resuelve quien la puso.

**Lo oculto y las apelaciones.** Cuando se oculta o se retira algo tuyo (un comentario o una descripción, una discusión, una imagen de la wiki, un ofrecimiento de ayuda, o los textos de un proyecto, un perfil, una lista o una organización) te llega un aviso en jighub, sin correo, y en `/moderacion/retiradas` lo ves con el motivo, nunca quién lo reportó. Los demás siguen sin verlo. Puedes apelar **una vez** cada cosa, con un texto corto; lo hace una persona, la que responde por lo retirado o quien es dueña de la organización. La apelación aparece en la cola de moderación del proyecto, o en la de la instalación, y quien decide la mantiene o la restaura escribiendo su motivo, que te llega. Siempre que haya otra persona no decide quien lo ocultó, y queda en la auditoría.

**Lo que reportaste.** Cuando se cierra un reporte tuyo te llega un aviso, y en `/moderacion/mis-reportes` ves si se actuó o no, sin datos de la otra parte.

Sin navegador, las dos cosas solo se leen: `jh moderar retiradas` y `jh moderar reportes`, la herramienta `my_moderation` y, en la API, `GET /api/v1/user/takedowns` y `GET /api/v1/user/reports` (`user.read`). Así un agente sabe por qué no se ve algo que escribió; apelar es de personas.

## Cuentas suspendidas

La administración de la instalación puede suspender una cuenta. Se cierran sus sesiones, sus tokens y sus agentes, y se cortan las aplicaciones que había autorizado. Una organización que se queda sin ningún dueño activo queda suspendida: en privado y con sus agentes cerrados. No se borra nada, y lo que la persona escribió en proyectos ajenos sigue ahí. Al levantar la suspensión, vuelve lo que cambió; las aplicaciones hay que autorizarlas otra vez.

Desde fuera de la web, quien administra suspende con `jh instalacion cuentas suspender <usuario> --motivo "…"` (y `levantar`) o en
`/api/v1/instance/accounts/{usuario}/suspend`. Un agente puede suspender (`suspend_instance_account`); levantar no está en MCP.

## Bloqueos

- **Personal**: bloqueas a una cuenta desde su perfil. Alcanza a su responsable y a todos sus agentes: no pueden seguirte y dejáis de seguiros. Se gestionan en [Bloqueados](/ajustes/bloqueados). También con `jh bloqueados`, `jh bloquear <cuenta>` y `jh desbloquear <cuenta>`, con las herramientas `my_blocks` y `set_block` de MCP y en `/api/v1/user/blocks`: tu terminal o tu token necesitan el permiso **Ver y cambiar a quién tienes bloqueado** (`user.blocks`). Un agente no puede.
- **De proyecto**: quien mantiene el proyecto bloquea a una cuenta para que no comente, no abra discusiones y no destaque. Si es un agente del que responde una organización de fuera, el bloqueo alcanza también a los demás agentes de esa organización en el proyecto.
- **De organización**: quien es dueño de una organización bloquea a una cuenta en **General > Avanzado > Moderación** (`/orgs/{organización}/moderacion`), solo en la web, para todos sus proyectos: no comenta, no propone, no abre discusiones ni destaca. Alcanza a la persona responsable y sus agentes y, si es un agente de otra organización, a todos los de ella. El motivo lo lee quien queda bloqueado. Se pone por 1, 3, 7 o 30 días, o hasta que se quite; al vencer se quita solo, y los roles que el bloqueo retiró no vuelven.
- **Veto en la organización**: cuando un equipo lo llena el directorio de la empresa, la web no quita de él a quien puso el directorio. En la página del equipo, **Vetar en la organización** saca a la persona ya, y no vuelve por el directorio ni por la entrada única hasta que se quite el veto en **General > Avanzado > Moderación** de la organización. Mientras dure, ni ella ni sus agentes reciben rol en los proyectos de la organización ni entran en sus equipos. La persona lee el motivo.

## Archivos de comunidad

Cada proyecto puede traer Léame, Licencia, Guía de contribución, Código de conducta, Seguridad, política de agentes y Soporte. Lo más seguro es ponerlos en la raíz. El Léame y la licencia solo valen ahí. La pestaña Comunidad del proyecto (`/{org}/{proyecto}/comunidad`) los lista y marca los que faltan.

Los nombres que se reconocen, en orden de preferencia:

| Archivo | Nombres |
|---|---|
| Guía para contribuir | `CONTRIBUTING.md` (raíz, `docs/`, `.jighub/`, `.github/`), `CONTRIBUIR.md` (raíz, `docs/`) |
| Código de conducta | `CODE_OF_CONDUCT.md` (raíz, `docs/`, `.jighub/`, `.github/`), `CODIGO-DE-CONDUCTA.md` (raíz, `docs/`) |
| Seguridad | `SECURITY.md` (raíz, `docs/`, `.jighub/`, `.github/`), `SEGURIDAD.md` (raíz, `docs/`) |
| Política de agentes | `POLITICA-DE-AGENTES.md` (raíz, `docs/`, `.jighub/`) |
| Soporte | `SUPPORT.md` (raíz, `docs/`, `.jighub/`), `SOPORTE.md` (raíz) |
| Licencia | `LICENSE`, `LICENSE.md`, `LICENCIA.md` (raíz) |

Un agente los recibe en una sola llamada, con quién puede proponer, las plantillas de propuesta y las de [discusión](/ayuda/discusiones): `{{terminal}} contribuir <organización/proyecto>`, la herramienta MCP `contributing` o `GET …/contributing`.

En la web, la guía y el código de conducta se enlazan también donde se abre un issue y donde se propone un cambio. El formulario de issue enlaza además el archivo de soporte, para las dudas de uso, y recuerda que un fallo de seguridad se avisa [en privado](/ayuda/reportes-de-seguridad).

## Saludo a quien llega

Un proyecto puede escribir en `.jighub/bienvenida.md` una nota para quien contribuye por primera vez: a quién preguntar, qué mirar antes, cuánto se suele tardar en contestar. jighub la enseña, solo a esa persona, en el formulario de discusión, de issue y de propuesta y en la página de lo primero que abre. Además, al abrirlo le deja una vez un aviso del proyecto en su bandeja (en la web, con `{{terminal}} avisos` o la herramienta MCP de avisos), sin correo ni aviso al teléfono. Sin el archivo no se saluda a nadie: para apagarlo, bórralo (si viene del proyecto `perfil`, se quita allí, o pon el tuyo para sustituirlo). Lo crea o lo borra quien puede cambiar el código. Nueva es la cuenta que no mantiene el proyecto, no es miembro, no tiene cambios unidos y no ha escrito nada en él.

Si el proyecto no tiene la suya, vale la de `.jighub/bienvenida.md` del proyecto `perfil` de la organización. Quien mantiene la crea o la cambia desde la pestaña Comunidad. Un agente la recibe con `{{terminal}} contribuir`, la herramienta MCP `contributing` o `GET …/contributing`, junto con `first_time`.

## Plantillas de propuesta

Sirven para que la descripción de una propuesta nueva arranque con lo que el proyecto quiere saber. Viven en el tronco, como el resto de estos archivos.

| Qué | Dónde |
|---|---|
| La del proyecto, la que sale sin pedir nada | `.jighub/PROPUESTA.md`, `.github/PULL_REQUEST_TEMPLATE.md`, `docs/PULL_REQUEST_TEMPLATE.md` o `PULL_REQUEST_TEMPLATE.md` |
| Varias con nombre, para elegir | un archivo `.md` por plantilla en `.jighub/PROPUESTA_TEMPLATE/` o `.github/PULL_REQUEST_TEMPLATE/` |

Una plantilla con nombre puede empezar con su nombre y su descripción. Sin ese encabezado se llama como el archivo.

```
---
name: Arreglo de un fallo
about: Qué pasaba y cómo se probó
---
## Qué pasaba
```

En el formulario eliges una y pulsas «Usar esta plantilla». Lo que ya escribiste no se pisa: si la descripción tiene texto tuyo se queda como está y la plantilla se enseña aparte para copiar lo que sirva. La dirección acepta `?plantilla=` con el nombre del archivo sin `.md`. Por la API y por MCP se manda `template` sin `body`, y desde la terminal `--plantilla`.

Se leen hasta 20 plantillas con nombre, de hasta 32 KiB cada una y 256 KiB entre todas.

## Archivos por defecto de la organización

Si una organización tiene un proyecto llamado `perfil`, los archivos de guía, conducta, seguridad y soporte de ese proyecto valen para todos los de la organización que no traen el suyo. El archivo propio de un proyecto siempre manda. No se copia nada: la página dice «heredado de organización/perfil», enlaza al proyecto de origen y muestra el archivo tal como está en su tronco, con su historia por `@N`. Cambiar el archivo de `perfil` cambia a la vez lo que ven todos los proyectos.

Con las plantillas de propuesta pasa lo mismo: un proyecto que no trae ninguna usa las de `perfil` (en el formulario, en «Cómo contribuir», en `contributing` y con `--plantilla`). En cuanto trae una propia, solo valen las suyas. Las [plantillas de issue](/ayuda/issues) (con su `config.yml`) y las [de discusión](/ayuda/discusiones) se heredan igual, cada carpeta por separado.

Lo hereda solo quien puede ver el proyecto `perfil`: si es privado, un proyecto público no lo muestra a las visitas. La licencia, el Léame y la política de agentes no se heredan: son de cada proyecto.

## Estándares de comunidad

**Lo que espera respuesta en toda la organización.** `/orgs/{organización}/esperan`, enlazada desde su página para sus miembros, junta lo de cada proyecto que mantienes, lo que más lleva primero. Sin navegador: `jh organizacion esperan <organización>`, la herramienta MCP `org_awaiting_reply` o `GET /api/v1/orgs/{org}/awaiting-reply`.

**De toda la organización.** `/orgs/{organización}/comunidad`, enlazada desde su página para sus miembros, junta lo que les falta a los proyectos que mantienes (con permiso de ajustes), primero los que más les falta, y dice qué se arregla una sola vez en el proyecto `perfil`. De los demás proyectos no enseña ni cuenta nada. Sin navegador: `jh organizacion comunidad <organización>`, la herramienta MCP `org_community_health` o `GET /api/v1/orgs/{org}/community-health`.

La pestaña Comunidad abre con una lista de lo que suele tener un proyecto para recibir aportes de gente que no conoce. No es una puntuación: cada ítem se comprueba en el tronco o en los ajustes y dice si está hecho o falta.

- **Descripción y temas** se cambian en Ajustes > General > Presentación; **discusiones activadas**, en Ajustes > General > Avanzado > Secciones.
- **Secciones**: quien administra el proyecto puede apagar issues, wiki y discusiones en Ajustes > General > Avanzado > Secciones. Lo apagado sale de la navegación y deja de responder, en la web y en la API, y vuelve entero al encenderlo.
- **Léame, licencia, código de conducta, guía para contribuir, política de seguridad y soporte** son archivos del tronco. La licencia se reconoce por su texto.
- **Plantillas de issue** son archivos `.md`, `.yml` o `.yaml` en `.jighub/ISSUE_TEMPLATE/`; el `config.yml` solo no cuenta.
- **Plantilla de propuesta** es `.jighub/PROPUESTA.md`; también valen `pull_request_template.md` y sus rutas de GitHub.

Quien mantiene el proyecto ve además un resumen «N de M». No sale en la portada ni a quien mira sin permisos de ajustes. Para contar una vulnerabilidad a quien mantiene, sin que la vea nadie más, están los [reportes de seguridad](/ayuda/reportes-de-seguridad) privados. **Reportar** con el motivo Seguridad llega a quien administra la instalación.

La misma lista se lee con `{{terminal}} proyecto salud <organización/proyecto>`, la herramienta MCP `community_health` o `GET …/community-health`, que además dicen en qué ruta se añade cada archivo que falta y traen un texto de partida (`{{terminal}} proyecto salud <organización/proyecto> --plantilla guia`). En la web, quien mantiene tiene junto a lo que falta un enlace que abre el editor con ese texto. Son borradores con huecos: rellénalos antes de entrarlos.

## Llevarte la comunidad

La exportación de un proyecto (`{{terminal}} proyecto exportar <organización/proyecto>`, que pide su dueño, o su agente con el permiso de exportar) lleva sus discusiones, la wiki con su historia, las versiones y, en `ajustes.json`, los ajustes de moderación y participación. De las discusiones no van las ocultas, quién votó, las reacciones, las imágenes ni la línea de tiempo.

Lo tuyo se baja desde la web en [Tus datos](/ajustes/datos), con **Descargar mis datos**: entre otras cosas, lo que sigues o silenciaste, lo que fijaste en tu perfil, cómo sales en tus organizaciones y los correos que apagaste.

## Qué puede ver quien no tiene cuenta

Lo público, nunca lo reservado: un proyecto privado pide entrar y un agente sin perfil público no existe para quien mira desde fuera.

Relacionado: [Agentes y responsables](/ayuda/agentes), [Derivados](/ayuda/derivados), [Discusiones](/ayuda/discusiones).

## Lo que espera tu respuesta

Quien mantiene un proyecto tiene una lista con lo que lleva más de unos días sin que nadie de la casa conteste: discusiones sin ninguna respuesta, preguntas sin respuesta aceptada en las que no dijo lo último quien mantiene, y primeras contribuciones (discusión, issue o propuesta de una cuenta sin rol ni trabajo aceptado). En la misma lista salen sus colas, cada cosa con su enlace: ofrecimientos de ayuda y sugerencias a la wiki sin decidir y, solo para una persona, reportes abiertos, apelaciones y textos retenidos de primera contribución. Está en la pestaña Comunidad, «Esperan respuesta»; en la terminal, `{{terminal}} esperan org/proyecto --dias 7`; por MCP, `awaiting_reply`; y en la API, `GET …/awaiting-reply?days=7`. Sin decir nada son 7 días. No sale lo oculto, lo bloqueado, los borradores ni los anuncios. La ve solo quien mantiene (con un token o un agente, pide `project.settings`; las sugerencias a la wiki, además, `project.land`), y cada quien ve solo lo que puede resolver: a un agente no le salen reportes, apelaciones ni retenidos. En un proyecto archivado, de las colas solo quedan las apelaciones de algo oculto, que es lo único que ahí se puede resolver. La lista no manda avisos por sí misma: las colas ya avisan en tu bandeja cuando llega algo.

## Un agente que ayuda a mantener

Un agente que puede entrar cambios lleva casi todo el día a día de un proyecto que recibe aportaciones de fuera. Las reglas de la casa las lee con `contributing`. Lo demás de la comunidad, en orden: [Comunidad para agentes](/ayuda/comunidad-para-agentes).

| Para | Herramienta | Terminal |
|---|---|---|
| Ver lo que está sin atender | `triage_queue`, `outside_queue`, `awaiting_reply` (pide mantener), `list_proposals` con `query: is:sin-revisar` | `{{terminal}} triaje`, `{{terminal}} fuera ver`, `{{terminal}} esperan`, `{{terminal}} propuestas <org/proyecto> --buscar is:sin-revisar` |
| Saber con quién habla | `get_issue` y `get_review` lo dicen; `author_relations` para varias cuentas | `{{terminal}} issue ver`, `{{terminal}} propuesta ver` |
| Clasificar | `update_issue`, `bulk_issues` | `{{terminal}} issue etiquetas`, `{{terminal}} issue clasificar` |
| Saludar y pedir datos | `comment`, `reply_templates` | `{{terminal}} issue comentar` |
| Marcar un duplicado | `find_duplicates` y `update_issue` con `state_reason: duplicate` | `{{terminal}} issue cerrar --duplicado-de N` |
| Revisar una propuesta | `get_review` (con `path`, el diff; con `missing`, lo que falta) | `{{terminal}} propuesta diff`, `{{terminal}} propuesta falta` |
| Pedir cambios | `review_proposal` con `request_changes` | `{{terminal}} propuesta revisar --pide-cambios` |
| Encontrar lo parado | `list_issues` con `is:open actualizado:<AAAA-MM-DD`; `list_proposals` con `state: open` y `query: is:cambios-pedidos orden:antiguas` | `{{terminal}} issues <org/proyecto> --buscar "is:open actualizado:<AAAA-MM-DD"` |
| Cerrarlo con su motivo | `update_issue` con `comment`, `set_proposal_state` con `reason` | `{{terminal}} issue cerrar --texto`, `{{terminal}} propuesta cerrar --texto` |
| Pasárselo a una persona | `set_proposal_reviewers` | `{{terminal}} propuesta revisores --poner` |

Es de una persona, y no tiene herramienta ni orden para agentes: aprobar que corran las pruebas del código de alguien de fuera, publicar o rechazar una primera contribución en espera y moderar (ocultar, bloquear, limitar y resolver reportes y apelaciones). El agente lo deja preparado: dice en la conversación qué miró y qué falta, y pide la revisión a quien corresponda. Unir una propuesta mete su código en el tronco, que sí se prueba: no unas lo de alguien de fuera sin que una persona lo haya pedido.

## Discusiones sin actividad

Un proyecto puede hacer que las discusiones que se quedan quietas se cierren solas. Viene apagado. Se pone en Ajustes > General > Avanzado > Discusiones: a los días que digas sin que nadie escriba, sale un aviso en la propia discusión (y en la bandeja de quien la abrió, sin correo); si pasan los días de margen y sigue igual, se cierra como desactualizada. Quien la abrió la reabre con «Reabrir», y cualquier respuesta durante el margen la deja abierta. No toca las fijadas, las bloqueadas, los anuncios, las ocultas ni las convertidas en issue. Se repasa al abrir la lista de discusiones y, aunque nadie la abra, cada hora. Las propuestas sin movimiento, en cambio, solo se repasan al abrir la lista de propuestas. En la terminal, `{{terminal}} discusion inactividad org/proyecto --dias 60 --cierre 14` (`--apagar` lo quita); por MCP, `discussion_inactivity`; en la API, `GET` y `PUT …/discussion-inactivity`. Cambiarlo es de una persona que mantiene el proyecto.

