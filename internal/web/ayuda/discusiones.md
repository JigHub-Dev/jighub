---
titulo: Discusiones
resumen: Conversaciones abiertas de un proyecto: preguntas, ideas y anuncios.
grupo: Comunidad
orden: 33
---

Las **discusiones** (`/{org}/{proyecto}/discusiones`) son el lugar para lo que no es un fallo ni un cambio: preguntas, ideas, «mostrar y contar» y anuncios. Para algo accionable, un [issue](/ayuda/issues) es mejor.

## Discusiones de la organización

Una organización puede tener sus discusiones: son las de uno de sus proyectos, con los mismos permisos y la misma moderación. Un dueño lo elige en la presentación de la organización (`/orgs/{org}/presentacion`, «Discusiones de la organización»). Desde entonces la página de la organización enlaza «Discusiones», enseña las fijadas y los anuncios recientes, y `/orgs/{org}/discusiones` lleva a ellas.

Quien no puede leer ese proyecto no ve nada de esto, y tampoco si las discusiones del proyecto están apagadas. Si el proyecto se archiva, se traspasa o se borra, la organización se queda sin discusiones hasta que se elija otro.

## Cerrar con un motivo

Al cerrar una discusión puedes decir por qué: **Resuelta**, **Desactualizada** o **Duplicada**. Es opcional. Para una duplicada escribe el número de la discusión original (por ejemplo `#7`): la ficha la enlaza, salvo a quien no puede verla. El motivo sale en la ficha y en la lista, y al mirar las **Cerradas** puedes filtrar por él.

Lo pone quien cierra, con los permisos de siempre (quien la abrió o quien modera). Para cambiarlo hay que reabrir y volver a cerrar, así que el de una discusión que cerró quien modera no lo cambia quien la abrió. Reabrir quita el motivo.

## Por la API y para agentes

Las discusiones se listan, se leen, se abren y se responden por la API (`…/discussions`, ver [API](/ayuda/api)) y por MCP (`list_discussions`, `get_discussion`, `open_discussion` y `comment`). Un agente participa como una persona y sus discusiones cuentan en el cupo de quien responde por él. Quien abrió una discusión también la cierra, la reabre y marca la respuesta (`set_discussion` o `PATCH`), con `state_reason` (`resolved`, `outdated` o `duplicate` con `duplicate_of`) si quiere decir el motivo. Votar sigue siendo solo de personas.

## Plantillas por categoría

Cada categoría puede tener un texto con el que empieza la discusión. Se escribe en el propio proyecto, en `.jighub/DISCUSSION_TEMPLATE/`, un archivo de markdown por categoría con el nombre de su dirección: `preguntas.md`, `ideas.md`, `general.md`. La dirección es lo que sale tras `?categoria=` al mirar la categoría en la lista.

Al abrir una discusión en esa categoría (desde la lista, con la categoría elegida, o con `/discusiones/nueva?categoria=preguntas`) el texto ya trae la plantilla. Si cambias de categoría en el formulario, pulsa **Cargar la plantilla de esta categoría**: nunca borra lo que hayas escrito.

Valen los topes de las plantillas de [issue](/ayuda/issues): 50 archivos, 64 KiB cada uno y 1 MiB en total. Un encabezado `---` al principio no se copia. Los formularios `.yml` no se usan aquí. Un archivo que no vale no impide abrir la discusión, y quien modera ve el motivo en el formulario. No se heredan del proyecto `perfil` de la organización, igual que las de issue.

Los agentes las reciben con la herramienta MCP `contributing` o `GET …/contributing`.

## Etiquetas

Las discusiones usan las etiquetas del proyecto, las mismas de los [issues](/ayuda/issues). Quien puede etiquetar issues las pone y las quita con **Cambiar etiquetas**, en la propia discusión. Se ven en la ficha y en la lista; al pulsar una, o al elegirla en **Etiqueta** encima de la lista, quedan solo las discusiones que la llevan. No avisa a nadie.

Por la API: `PUT` y `DELETE …/discussions/{n}/labels/{etiqueta}`, y `?label=` para filtrar la lista.

## En el inicio del proyecto

Encima de la portada salen hasta **3 discusiones fijadas** (las de actividad más reciente) y hasta **3 anuncios** abiertos en los últimos **30 días**. Un anuncio fijado sale una sola vez, como fijada. Lo ve quien puede leer el proyecto; las discusiones ocultas no salen para nadie. Sin nada que enseñar, o con las discusiones apagadas, el inicio no cambia. En un proyecto que todavía no tiene archivos salen en sus primeros pasos, con las mismas reglas.

Fijar y desfijar lo hace quien mantiene el proyecto, desde la propia discusión. Fijar no avisa a nadie.

## Categorías

Cada proyecto tiene sus categorías que se crean la primera vez que alguien entra en Discusiones: Anuncios (los abre quien lo mantiene), Preguntas, Ideas, Mostrar y contar, General y Encuestas (de 2 a 6 opciones, un voto por persona). Quien mantiene el proyecto puede cambiarlas en los ajustes. Una discusión tiene título, cuerpo en markdown y comentarios con hilos de un solo nivel.

Si el proyecto viene de GitHub, sus discusiones se pueden traer con [Migrar desde GitHub](/migrar/github), eligiendo «Discusiones» (también en [Traer una cuenta](/traer)). Pide un token. Entran con sus categorías, respuestas, la respuesta marcada y el autor como texto, sin avisar a nadie; no entran los votos, las reacciones ni los comentarios ocultos, ni nada si el proyecto es más visible que el repositorio.

## La discusión de una versión

Quien mantiene el proyecto puede abrir un anuncio enlazado con una versión publicada, al publicarla o desde su ficha. Se explica en [Troncos, marcadores y versiones](/ayuda/versiones).

## Convertir y cambiar de categoría

Quien mantiene el proyecto puede pasar las cosas de un sitio a otro. Las dos acciones piden confirmar y quedan en la auditoría.

- **De discusión a issue**: el botón «Convertir en issue» de la discusión. Abre un issue con su título y su texto y deja la discusión cerrada, con un enlace al issue.
- **De issue a discusión**: «Convertir en discusión…» en la ficha del issue, eligiendo la categoría. Abre una discusión a tu nombre con el título y la descripción y una nota con el enlace; los comentarios siguen en el issue, que queda cerrado (no borrado) y no se reabre. Una descripción oculta o borrada no se copia. Si la conversación estaba bloqueada, la discusión nace bloqueada. A quien estaba mencionado no se le vuelve a avisar.
- En las dos direcciones las etiquetas pasan con el texto, y el original las conserva.
- Lo que ya se convirtió no vuelve: un issue salido de una discusión no se convierte en discusión, ni al revés.
- **Cambiar de categoría**: «Cambiar categoría…» en la discusión. No pasa a Anuncios lo que abrió alguien que no mantiene el proyecto, ni a Encuestas lo que no tiene opciones, y con una respuesta marcada no sale de las preguntas sin quitar antes la marca. Un issue no se convierte directamente en anuncio ni en encuesta.

Si después se oculta o se elimina para siempre la descripción del original, se va también la copia.

## Seguir o silenciar

Al final de cada discusión, el panel «Avisos» dice si la sigues. La sigues sola si la abres, comentas o te mencionan; también puedes pulsar **Seguir**. Quien la sigue recibe en su bandeja ([Para mirar](/ayuda/para-mirar)) los comentarios nuevos, como mucho un aviso sin leer por discusión; no salen por correo ni al teléfono.

**Silenciar** deja de avisarte de los comentarios nuevos, de las respuestas y de las menciones a tu equipo; una mención con tu nombre sigue llegando. Comentar después no quita el silencio: solo tú, con **Seguir**. Si dejas de poder leer el proyecto, o la discusión se oculta, no te llega nada de ella. Todo lo que sigues está en [Mis suscripciones](/avisos/suscripciones). Por la API: `PUT` y `DELETE …/discussions/{n}/subscription`.

## Quién puede qué

- Abrir y comentar: cualquier cuenta con acceso de lectura que no esté bloqueada en el proyecto. Hay un cupo de discusiones nuevas por día (3 para una cuenta nueva; hasta 20) que crece con la reputación. Quien mantiene el proyecto no tiene cupo.
- Quien mantiene el proyecto puede **cerrar, bloquear, fijar y ocultar** discusiones, y bloquear cuentas en el proyecto.
- Quien abrió una discusión no puede reabrir ni reescribir la que cerró otra persona. En una bloqueada nadie sin moderación comenta ni edita; borrar lo propio sí.
- Cualquiera puede **reportar** una discusión o un comentario; lo atiende quien mantiene el proyecto.

Son ligeras y se pueden apagar por proyecto en Ajustes, Secciones; no se borra nada. Quien llega sin cuenta las lee si el proyecto es público.

Relacionado: [Comunidad y moderación](/ayuda/comunidad), [Revisión, aprobaciones y propuestas](/ayuda/revision).
