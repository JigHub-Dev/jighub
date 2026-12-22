---
titulo: Código, historia y autoría por línea
resumen: Navegar un proyecto, comparar puntos del tronco y ver quién escribió cada línea y por qué.
grupo: Conceptos de jig en la web
orden: 12
---

La portada de un proyecto (`/{org}/{proyecto}`) es **Código y README**, como en GitHub. Arriba lleva una franja con el estado vivo del tronco. Desde ahí:

- **Árbol y archivos**: `/{org}/{proyecto}/arbol/{ruta}` y `/archivo/{ruta}` muestran el contenido del tronco. Cada fila de una carpeta enseña el motivo del último cambio que la tocó.
- **Historia de un archivo**: `/historia/{ruta}` lista los cambios que lo tocaron, con agente, motivo y tarea.
- **Filtrar la historia**: en la historia de un archivo, una carpeta o el proyecto puedes dejar solo los cambios de un agente, de una persona o de unas fechas (en UTC; los dos días entran). El agente y la persona se comparan tal cual están escritos. Los filtros van en la dirección, así que el enlace se puede pasar. Con filtros, «Qué cambió» enseña lo que hizo justo ese cambio. En otros troncos valen para el proyecto y para un archivo, no para una carpeta. Para agentes: `GET …/changes?path=&agent=&human=&since=&until=` en la API (un archivo, no una carpeta) y la herramienta `list_changes` en MCP.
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

## Plegar bloques

En un archivo que se ve como código, cada línea seguida de otras con más sangrado tiene una flecha junto a su número: pulsarla pliega o despliega ese bloque. Sale al pasar por encima o al llegar con el tabulador, y en pantallas táctiles está siempre. **Plegar todo**, en la barra del archivo, los cierra de una vez.

- Ir a una línea plegada (un enlace `#L120`, la tecla `l`, una definición) la abre.
- El buscador del navegador no encuentra lo plegado: despliega antes.
- Se calcula por el sangrado, no por la sintaxis, y no se recuerda al salir del archivo.

## Saltar los cambios de solo formato

Después de pasar un formateador, la autoría diría que todo lo escribió ese cambio. Para que la salte, crea en el proyecto el archivo `.jighub/autoria-ignorar` con un cambio por línea:

```
# gofmt de todo el proyecto
@128
@342   # prettier en web/
```

Desde entonces, en la página de un archivo cada línea lleva el cambio, el agente y el motivo de **quien había escrito lo que dice**, con «~» delante. Un aviso nombra los cambios saltados y deja **verla sin saltarlos**. Es el `.git-blame-ignore-revs` de GitHub, con una diferencia: una línea solo cambia de autor si lo que dice ya estaba antes (salvo espacios, saltos de línea, comillas, `;` y comas antes de cerrar). Si el cambio listado además escribió algo nuevo, esas líneas siguen siendo suyas.

- La lista es la de la punta del tronco que miras y la cambia quien puede entrar cambios, como cualquier archivo.
- Valen hasta 500 cambios (los últimos de la lista); en un archivo se saltan 10 como mucho.
- No sigue código movido a otro archivo ni se aplica todavía a la autoría de los diffs ni a la historia de unas líneas.
- Para agentes: `GET …/blame?path=&skip_formatting=true`. Si formateas con un agente, que añada su `@N` a la lista en el cambio siguiente.

Para compartir unas líneas con un **Enlace permanente**, mira [Citar líneas](/ayuda/simbolos).

## La historia de unas líneas

La autoría dice quién tocó cada línea por última vez. Para saber **por cuántos cambios pasó un tramo**, elígelo en el archivo (clic en el número de la primera y Mayús+clic en el de la última) y pulsa **Historia de las líneas**; o usa el botón de lista de un bloque en la columna de autoría. Sale cada cambio que las tocó, también los que solo quitaron algo de en medio, con su agente, su motivo y lo que cambió ahí, hasta el que las escribió. Sigue al archivo por sus renombres.

- Se puede pedir un tramo de 1000 líneas como mucho, de archivos de texto de hasta 1 MiB.
- Cada vez se miran hasta 100 cambios del archivo y se enseñan hasta 30; si queda historia, **Mirar los anteriores** sigue donde lo dejó.
- Un diff que no se puede leer (binario, enlace o demasiado grande) corta ahí, y la página lo dice.
- Las claves reconocidas salen tapadas.
- No sigue un trozo que se movió a otro archivo. Los cambios de solo formato que lista el proyecto salen marcados, no se saltan.

Para agentes: `GET …/line-history?path=&lines=10-30` en la API y la herramienta `line_history` en MCP.

## Quién puso o quitó un texto

La búsqueda de código solo mira lo que hay ahora. Para saber **cuándo apareció o desapareció** algo, abre la **Historia** del proyecto, de una carpeta o de un archivo y pulsa **Buscar un texto**. Sale cada cambio en el que el texto entró, salió o se movió de un archivo a otro, con su agente, su motivo y las líneas. Editar una línea sin tocar el texto no cuenta.

- Se busca tal cual, distinguiendo mayúsculas: de 3 caracteres a 200 bytes, en una sola línea.
- La carpeta o el archivo pueden no existir ya. Con un archivo que existe, se le sigue por sus renombres.
- Cada vez se miran hasta 200 cambios; **Mirar los anteriores** sigue donde lo dejó. Cada persona lleva una búsqueda a la vez.
- No mira binarios. Si un cambio tiene archivos demasiado grandes para leerlos, la página lo nombra.
- Las claves reconocidas salen tapadas y no se pueden buscar.

Con **Expresión regular** se busca un patrón RE2 en cada línea (distingue mayúsculas), como `func \w+Tope\(`. La instalación puede tenerlas apagadas.

Para agentes: `GET …/text-history?q=&path=&regex=true` en la API y la herramienta `text_history` en MCP.

## La página de un cambio

`/{org}/{proyecto}/cambio/{N}` tiene cuatro partes: **Resumen** (motivo, nota del agente, lo que comprobó el servidor, zonas, estado respecto al verde, enlaces y la conversación), **Archivos** (el diff, con comentarios por línea), **Revisión** (dejar el cambio como revisado, con o sin reparos; no lo revierte) y **Pruebas**. Una descripción larga en markdown, etiquetas y enlaces a issues y otros cambios son una capa propia de jighub sobre el `@N`, que no se modifica.

Relacionado: [Tronco, @N, verde y reversión](/ayuda/tronco), [Revisión, aprobaciones y propuestas](/ayuda/revision), [Atajos de teclado](/ayuda/atajos).

## A quién preguntar

La historia de un archivo o de una carpeta dice arriba **quién ha trabajado aquí**: los agentes, con la persona de detrás, que más cambios hicieron entre los 1.000 más nuevos que tocaron la ruta, y cuándo fue el último. Las importaciones no cuentan. Para agentes: `GET …/path-authors?path=` y la herramienta `path_authors` en MCP.
