---
titulo: Troncos, marcadores y versiones
resumen: Nombres para puntos del tronco, publicar versiones y los troncos de un proyecto.
grupo: Conceptos de jig en la web
orden: 15
---

## Marcadores

Un **marcador** es un nombre que apunta a un `@N`. jig pone dos: `@verde` y `@verde-completo`. Un proyecto puede crear los suyos, por ejemplo `@produccion`. Hay dos tipos: **fijos**, que no se mueven (como una etiqueta de git), y **móviles**, que se mueven a mano. En la web se ven en el tronco, en cada cambio y en los rangos (`@produccion..@verde`). Se crean y se mueven desde la pestaña Troncos de cada proyecto, con permiso de land. Para ver el código en un marcador, escribe su nombre en «Ir a otro cambio» o ponlo donde va el número en la dirección (`/arbol/@produccion`); `/descargar/produccion.zip` baja ese código.

## Marcadores protegidos

En la pestaña Troncos, quien mantiene el proyecto escribe patrones de nombre, uno por línea (hasta 20). El asterisco vale por cualquier tramo: `v*` protege `v1.0` y `v2.0-rc1`. Un nombre que case solo lo crea, mueve o borra quien mantiene, también al publicar una versión o borrar su borrador, en la web, en la API y con `jh`. En una versión ya publicada con un nombre que case, solo quien mantiene cambia el título, las notas y si es preliminar, y sube, borra o reemplaza sus adjuntos; una subida que ya iba en camino cuando se publicó o se protegió el nombre no se guarda. Con un token, además tiene que llevar el permiso `project.settings`. Los demás pueden guardar borradores con ese nombre, con sus notas y adjuntos, pero no publicarlos. Cada cambio de la lista y cada intento negado quedan en la auditoría. Por la API: `…/protected-markers`.

La regla la aplica jighub. Los tokens que jighub entrega a `jig` no permiten tocar marcadores, pero quien administra el servidor de jig puede hacerlo directamente allí, y las reglas `[markers]` de `jig.toml` mueven marcadores móviles sin pasar por jighub. No pongas en esas reglas un nombre que quieras reservar a quien mantiene.

## Versiones

Una **versión** (`/{org}/{proyecto}/versiones`) se apoya en un marcador fijo con la etiqueta de la versión (`v1.4`). Al publicarla se congela su resumen de cambios: por tarea y por etiqueta, con los agentes y las personas que participaron. Las notas escritas se pueden editar (con un [nombre protegido](#marcadores-protegidos), solo quien mantiene); el `@N` y la etiqueta, no. Cada versión ofrece archivos `tar.gz` y `zip` reproducibles con su suma SHA-256. Los borradores solo los ven quienes pueden hacer land.

Cuando principal ya va por delante de una versión publicada, su página dice cuántos cambios han entrado desde entonces y lleva a verlos y, si puedes hacer land, a publicar la siguiente. La lista lo dice en la última versión.

### Notas escritas solas

En **Nueva versión** las notas ya vienen escritas con lo que entró desde la versión publicada anterior: las propuestas unidas con su título y número, los issues que se cerraron, los demás cambios con su motivo y los autores. Puedes cambiarlas o borrarlas, y nada se guarda ni se publica hasta que tú lo pidas. Si cambias el `@N` sin haber tocado el borrador, se vuelve a escribir y lo ves antes de guardar.

Para empezar desde otra versión, o en «Editar las notas», elige cuál y pulsa **Generar notas**: el borrador se añade debajo de lo que ya tenías escrito.

Desde la API, un borrador creado sin `notes` las trae escritas. Al publicar de una vez, sin borrador, no se escribe nada solo. También con `jh version notas` y en la API (`…/releases/generate-notes`).

### Agrupar por etiqueta

Cada cambio cuenta con las etiquetas puestas al cambio, a su propuesta y a los issues que cerró. Las notas se reparten en secciones, en orden, y un cambio entra en la primera que le toque; lo que no encaja en ninguna va a **Otros**. Si no hay nada que repartir, se agrupan en propuestas, issues cerrados y cambios por tarea.

De partida hay tres secciones: Novedades (`mejora`), Errores corregidos (`bug`) y Documentación (`documentación`). Quien mantiene elige otras en **Ajustes, Notas de versión**, una por línea, así:

```
Lo nuevo = mejora, idea
Arreglado = bug
```

Ahí también se nombran las etiquetas que dejan un cambio fuera de las notas. Admite 20 secciones, 20 etiquetas por sección y 20 de exclusión. También en la API (`…/release-note-settings`).

Como las notas las lee cualquiera que vea el proyecto, no nombran nada de otros proyectos ni lo que la moderación ocultó, y de eso tampoco se leen las etiquetas. Los cambios revertidos no salen. Entran como mucho los 300 cambios más nuevos y 60.000 caracteres; si no cabe todo, se avisa.

No confundir con `jig release`: ese comando solo libera la carpeta de un agente y no tiene relación con las versiones.

Para seguirlas con un lector de feeds, `/organización/proyecto/versiones.atom` trae las versiones publicadas. En un proyecto privado el lector manda un token con permiso de lectura en `Authorization: Bearer`. `/organización/proyecto/versiones/ultima` lleva a la última publicada que no es preliminar.

Para un guion de instalación, `/organización/proyecto/versiones/ultima/descargar/codigo.tar.gz` (o `codigo.zip`) baja siempre el código de esa versión, y con el nombre de un adjunto baja ese adjunto. Añade `.sha256` para su suma. Con `curl`, usa `-L`; en un proyecto privado, manda además el token en `Authorization: Bearer`. El tronco tiene [su propio feed](/ayuda/cambios).

## Reacciones y discusión de una versión

La ficha de una versión publicada admite **reacciones**, las mismas de la conversación: reacciona quien puede comentar en el proyecto, con los mismos bloqueos y límites de interacción, y se quita pulsando otra vez. Un borrador no las tiene.

Quien mantiene el proyecto puede **abrir la discusión de la versión** en los anuncios: con la casilla al publicar («Abrir discusión de esta versión al publicarla») o después, desde la ficha. Hace falta tener las discusiones encendidas y una categoría de anuncios sin archivar. Cada versión tiene una sola discusión, y un borrador ninguna. La ficha enlaza la discusión y la discusión enlaza la versión. Si la discusión se oculta, la ficha solo la enseña a quien modera. No manda avisos ni correos aparte de los de cualquier discusión.

Si la versión se publica pero la discusión no se puede abrir, se dice por qué y se puede abrir después.

También por la API (`…/releases/{etiqueta}/reactions` y `…/releases/{etiqueta}/discussion`) y por MCP (`get_release`, `react_release`, `open_release_discussion`). La discusión la abre una persona que mantiene, con su token; una cuenta de agente no puede.

## Subir adjuntos desde un guion

Para publicar los binarios que compilas sin pasar por el navegador: `jh version subir organización/proyecto v1.4 dist/app-linux`. El archivo se llama como en tu disco, o como diga `--nombre`, y `--reemplazar` cambia el que ya tenga ese nombre (el viejo se sigue bajando hasta que el nuevo está entero). `jh version quitar-archivo` lo borra. Por la API es `POST …/releases/{etiqueta}/assets/{nombre}` con el archivo como cuerpo. Los topes y los permisos son los de la web.

## Que te avisen

En **Versiones**, **Avisarme**: marca las versiones nuevas o cualquier marcador móvil (por ejemplo `@produccion`). El aviso llega a «Para mirar», y a tu correo según tus ajustes. Cuando lo mueven con `jig`, se nota en un minuto o poco más; varios movimientos en una hora son un solo aviso. Si borran el marcador, te llega un último aviso y se deja de vigilar. Puedes vigilar 20 marcadores por proyecto y 200 cosas en total. También por la API (`…/release-watch`) y por MCP (`release_watch`, `set_release_watch`).

## Troncos

Un proyecto tiene un tronco `principal`. Además puedes crear otros, con nombre y propósito, por ejemplo para mantener una versión anterior o aislar una obra grande. Se crean y se cierran en la pantalla Troncos (`/{org}/{proyecto}/troncos`), con permiso de land; uno cerrado no se vuelve a abrir. Para trabajar en uno desde tu máquina: `jig start "tarea" --trunk v1`. Para copiarle un arreglo de `principal` sin usar la máquina, abre el cambio y pulsa [Llevar a una versión](/ayuda/cambios).

Relacionado: [Tronco, @N, verde y reversión](/ayuda/tronco), [Revisión, aprobaciones y propuestas](/ayuda/revision), [API](/ayuda/api).

## En qué versión salió un cambio

La página de un cambio `@N` dice **Desde** qué versión publicada lo incluye: la primera cortada en ese `@N` o después. Si esa es preliminar, dice además desde cuál es estable. Una versión que ya tenía el cambio revertido no cuenta. Si ninguna lo incluye todavía, lo dice.

## ¿Ya está puesto el arreglo?

No hace falta abrir el cambio. Un issue que cerró un `@N` de este proyecto, y una propuesta unida al tronco principal, dicen en la misma ficha desde qué versión publicada va incluido. A quien pertenece al proyecto le dicen además en qué [entornos](/ayuda/despliegues) está.
