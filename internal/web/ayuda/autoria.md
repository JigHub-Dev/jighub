---
titulo: Código, historia y autoría por línea
resumen: Navegar un proyecto, comparar puntos del tronco y ver quién escribió cada línea y por qué.
grupo: Conceptos de jig en la web
orden: 12
---

La portada de un proyecto (`/{org}/{proyecto}`) es **Código y README**, como en GitHub. Arriba lleva una franja con el estado vivo del tronco. Desde ahí:

- **Árbol y archivos**: `/{org}/{proyecto}/arbol/{ruta}` y `/archivo/{ruta}` muestran el contenido del tronco. Cada fila de una carpeta enseña el motivo del último cambio que la tocó.
- **Historia de un archivo**: `/historia/{ruta}` lista los cambios que lo tocaron, con agente, motivo y tarea.
- **Comparar**: `/comparar/@A..@B` muestra la diferencia neta entre dos puntos del tronco, con renombres detectados. Hay que escribir los dos números (`@40..@52`).
- **Buscar y saltar**: `Ctrl+K` o `⌘K` abre la paleta (proyectos, archivos, cambios, issues y personas). Con `/` buscas dentro de un diff (haz clic antes en él). La paleta mira solo los cambios y los proyectos más recientes, y lo dice: lo que no sale puede estar más atrás. Para buscar un archivo de un proyecto concreto, escribe `proyecto/nombre`.

## Quién escribió cada línea, y por qué

En la página de un archivo, cada tramo de líneas lleva al lado el **cambio `@N`**, el **agente** y el **motivo** con el que entró. El botón **Autoría** esconde o muestra esa columna. En una pantalla estrecha no hay columna: toca una línea.

En un diff sale línea por línea, en la pestaña **Archivos** de un cambio (`/cambio/{N}`) o de una propuesta y en la comparación de dos puntos: detente con el puntero sobre la línea, o llega con las flechas, y verás el `@N`, quién la escribió y por qué. En el teléfono o la tableta, toca su número.

- **Líneas sin cambios y eliminadas**: el cambio anterior que las escribió. En una comparación, mirando desde el primer punto; en una propuesta, desde el `@N` del que parte su versión.
- **Líneas añadidas**: en un cambio, el que estás mirando; en una comparación, el cambio que las escribió, mirando desde el segundo punto. En una propuesta aún no tienen `@N`: sale la propuesta, con su número, quién la abrió y su título.

En una propuesta, las líneas anteriores no dicen nada si no se puede saber con certeza quién las escribió: hay una versión más nueva que la que miras (recarga) o la copia de sus archivos se liberó (abre el archivo).

Desde tu máquina es `jig why <ruta>:<línea>`. La respuesta sale de jig, no se reconstruye en jighub.

La diferencia con `git blame` es el motivo: cada cambio entra con un "por qué" escrito por quien lo hizo, así que la autoría por línea responde a la pregunta que importa al leer código ajeno.

## La página de un cambio

`/{org}/{proyecto}/cambio/{N}` tiene cuatro partes: **Resumen** (motivo, nota del agente, lo que comprobó el servidor, zonas, estado respecto al verde, enlaces y la conversación), **Archivos** (el diff, con comentarios por línea), **Revisión** (dejar el cambio como revisado, con o sin reparos; no lo revierte) y **Pruebas**. Una descripción larga en markdown, etiquetas y enlaces a issues y otros cambios son una capa propia de jighub sobre el `@N`, que no se modifica.

Relacionado: [Tronco, @N, verde y reversión](/ayuda/tronco), [Revisión, aprobaciones y propuestas](/ayuda/revision), [Atajos de teclado](/ayuda/atajos).
