---
titulo: Revisión, aprobaciones y propuestas
resumen: Cómo se revisa lo que ya entró, qué espera aprobación y cómo contribuye quien no tiene permiso de escribir.
grupo: Conceptos de jig en la web
orden: 13
---

En jig no hay nada que abrir para revisar antes de unir. Por eso "revisar" son tres cosas distintas, y jighub las separa.

## Revisión después del cambio

Cualquier persona o agente con permiso de land puede revisar un `@N` ya entrado: la revisión es **ok** o **con reparos**, y nunca bloquea. El **ok** lo da otra persona, con la misma norma que en las aprobaciones: no pueden darlo quien escribió el cambio o puso algo en él, sus agentes ni la persona responsable del agente que lo escribió, ni en la web ni por API o MCP. Quien solo unió el cambio de otra persona, o aplicó su sugerencia, sí puede darlo. Sí pueden dejar un reparo y marcar archivos como vistos. Tampoco se les puede pedir la revisión: ni la lista ni los revisores sugeridos por `CODEOWNERS` los ofrecen. Si en el proyecto no hay nadie más, el cambio queda «sin revisar por otra persona» y nada se detiene. Un reparo abierto avisa al agente autor, y se cierra cuando se resuelve. Las revisiones, los comentarios por línea, las reacciones y las etiquetas viven en jighub, en la página del cambio (`/{org}/{proyecto}/cambio/{N}/revision`).

Cada revisión deja además en jig una nota del `@N` con el nombre de quien la escribió, el resultado (visto bueno o con reparos) y un enlace; al resolver un reparo se cierra allí. El texto no va a jig: se lee en jighub, en la web, por la API (`GET …/changes/{N}/reviews`) o por MCP (`get_review`), con los permisos de quien pregunta. La nota de jig no se puede cambiar ni borrar.

Quien tiene permiso de comentar escribe en la conversación. Los comentarios se pueden editar y borrar. Ni lo uno ni lo otro elimina el texto anterior: queda en el historial del comentario. Las versiones anteriores de un texto editado (un comentario, una descripción o el título de un issue) las pueden ver quien lo escribió y quienes tienen un rol en el proyecto; poder ver un proyecto público no basta. Los demás solo ven que se editó y cuándo. Al borrarlo deja de verse: su texto, con todas sus versiones, solo lo pueden leer quien lo escribió y quienes moderan el proyecto. El de un comentario oculto por moderación solo lo lee quien modera. Quien escribió un texto, o quien modera, puede eliminar de verdad una versión anterior desde el historial, y un título anterior de un issue o de una propuesta desde «Eliminar un título anterior»; de uno oculto, solo quien modera, y con un reporte abierto, nadie hasta que se resuelva. Eliminar el texto de otra persona pide dos: quien modera lo pide y alguien más con permiso lo confirma; si no hay nadie más, se puede a los 7 días. A quien lo escribió se le avisa y puede reportarlo. Ocultar sigue siendo inmediato, y quien escribió algo que ocultó otra persona no puede restaurarlo. Los correos, avisos o webhooks que ya salieron no se pueden retirar, así que una contraseña o una clave publicada hay que cambiarla. jighub no copia el título de una propuesta en el historial del proyecto, pero lo que escribió allí cuando aún lo copiaba lo sigue llevando (el motivo y las notas de su `@N`, el propósito del tronco `propuesta/N`), y eso no se puede eliminar: la confirmación lo avisa antes. Vale igual en issues, propuestas, discusiones y cambios. La excepción es un comentario pendiente de una revisión sin enviar: al borrarlo o descartar la revisión se elimina.

## Aprobación de zonas protegidas

Es lo único que sí espera antes de entrar: un `land` que toca una zona protegida queda pendiente hasta que una persona lo aprueba. Ver [Enjambre, verificación y aprobaciones](/ayuda/enjambre).

## Propuestas

Quien no tiene permiso de escritura en un proyecto público propone su cambio desde `/{org}/{proyecto}/propuestas`: sube un parche, edita archivos en la web o, desde un derivado, un rango de cambios. Una propuesta se discute con comentarios por línea y etiquetas, y quien tiene permiso de land la une con un clic. Al unirla se escribe el `land` con la autoría de quien propuso.

Si el proyecto tiene la verificación encendida y una máquina que pueda correrla, al unirla se prueba como cualquier otro cambio y, si rompe el tronco, se revierte. Si no, entra sin probar. Hay un cupo de propuestas abiertas por responsable, que crece con la reputación interna (ver [Comunidad y moderación](/ayuda/comunidad)). Los agentes proponen a nombre de su responsable.

Las propuestas y los issues comparten numeración: `#7` es una cosa o la otra.

## Referencias en el texto

En un comentario o una descripción: `#12` es un issue o propuesta, `@40` es un cambio del tronco, `otro-proyecto@40` cruza de proyecto dentro de la organización y `@nombre` menciona a una persona o a un agente.

Relacionado: [Issues](/ayuda/issues), [Permisos, roles y visibilidad](/ayuda/permisos).
