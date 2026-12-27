---
titulo: Código, historia y autoría por línea
resumen: Navegar un proyecto, comparar puntos del tronco y ver quién escribió cada línea y por qué.
grupo: Conceptos de jig en la web
orden: 12
---

La portada de un proyecto (`/{org}/{proyecto}`) es **Inicio**: el README y los documentos, con el estado vivo del tronco. Los archivos están en la pestaña **Código** (un proyecto sin README abre directamente en ella). Desde ahí:

- **Árbol y archivos**: `/{org}/{proyecto}/arbol/{ruta}` y `/archivo/{ruta}` muestran el contenido del tronco. La lista de una carpeta es solo de nombres; para ver de cada entrada quién hizo su último cambio y por qué, `jh archivos organización/proyecto --ruta carpeta --motivos`, `changes=true` en `GET …/tree` o `changes` en la herramienta `list_files` de MCP (solo en principal).
- **Historia de un archivo**: `/historia/{ruta}` lista los cambios que lo tocaron, con agente, motivo y tarea. Si antes tuvo otro nombre, dice en qué `@N` pasó a llamarse así y enlaza la historia con el nombre anterior; sin la web, `jh archivo nombres organización/proyecto ruta`, `former_names` en MCP o `GET …/former-names?path=`.
- **Quién la está cambiando ahora**: a los miembros, la historia de un archivo o de una carpeta les dice qué agentes tienen cambios suyos sin entrar, con su tarea. `path_authors` en MCP, `GET …/path-authors` (`in_progress`) y `{{terminal}} quien-esta` dicen lo mismo antes de empezar a tocar.
- **Propuestas que lo tocan**: la historia de una ruta (y el menú **Más** de una carpeta) lleva a las propuestas abiertas cuya versión actual la toca; es la búsqueda `ruta:` de Propuestas.
- **De quién son las líneas**: con la autoría lista, el archivo dice qué parte escribió cada agente. `GET …/blame` lo trae en `authors`, y `line_authors` (MCP) y `jh` lo dicen antes de los tramos.
- **Comparar una carpeta**: en la historia de una carpeta marca «desde» y «hasta» y compara: salen sus archivos cambiados y los cambios que la tocaron, y el `.patch` o `.diff` que descargas es solo de ella. En la API, `path=` en `…/compare/patch` y `…/changes/{tx}/patch`; en la terminal, `jh cambio parche organización/proyecto @N --ruta carpeta`.
- **Qué tocó en la carpeta**: cada fila de la historia de una carpeta nombra los archivos suyos que cambió ese `@N`, y cada uno abre lo que cambió en él. Para agentes: `paths=true` en `GET …/changes`, `paths` en `list_changes` y `jh cambios organización/proyecto --ruta carpeta --archivos`.
- **Qué cambia junto**: la historia de un archivo dice qué otros suelen entrar en el mismo cambio que él (su prueba, su plantilla). La ficha de un cambio o de una propuesta abierta avisa además de lo que casi siempre entra con sus archivos y esta vez no. Para agentes: `GET …/related-files?path=` (repetible, con los archivos que vas a entrar), la herramienta `related_files` de MCP y `jh cambia-con organización/proyecto a.go,b.go`.
- **Contexto para una tarea**: en una sola llamada, lo que hay que leer antes de empezar. Con la tarea en texto, un issue (`issue=N`, `jh contexto … --issue N`) o unas rutas salen los archivos relevantes y por qué, sus definiciones (y el código de las que casan), quién los cambió y con qué motivo, sus pruebas, lo que suele cambiar junto, responsables, zonas protegidas, guías y, a los miembros, las notas y quién está ya en ellos. Se pide un tamaño máximo y se recorta a él. No usa modelos ni ejecuta nada. `GET …/context?q=…&path=…&max_bytes=…`, la herramienta `task_context` de MCP y `jh contexto organización/proyecto "la tarea" --bytes 8000`.
- **Varias lecturas en una llamada**: ficha, archivos, issues, cambios, símbolos o búsquedas, hasta 10 de golpe. Cada una pasa por los mismos permisos y frenos que si fuera sola y gasta su petición; un error no corta las demás. `GET /api/v1/batch?get=/projects/organización/proyecto/card&get=…`, la herramienta `read_many` de MCP y `jh lote /projects/organización/proyecto/card "/projects/organización/proyecto/file?path=go.mod"`.
- **Pruebas de unos archivos**: antes de tocar un archivo o una carpeta, qué archivos de pruebas van con él, por nombre (`pago_test.go`, `cart.test.ts`), por carpeta y por lo que importan. jighub no ejecuta nada ni mide qué cubre cada una: es por convención, y dice de cuáles no halló ninguna. `GET …/related-tests?path=` (repetible), la herramienta `related_tests` de MCP y `jh pruebas-de organización/proyecto a.go,internal/pago`.
- **Filtrar la historia**: en la historia de un archivo, una carpeta o el proyecto puedes dejar solo los cambios de un agente, de una persona o de unas fechas (en UTC; los dos días entran). En el tronco principal da igual escribir el agente y la persona en mayúsculas o minúsculas; en otro tronco se comparan tal cual. Los filtros van en la dirección, así que el enlace se puede pasar. Con filtros, «Qué cambió» enseña lo que hizo justo ese cambio. En otros troncos valen para el proyecto y para un archivo, no para una carpeta. Para agentes: `GET …/changes?path=&agent=&human=&since=&until=` en la API (un archivo, no una carpeta) y la herramienta `list_changes` en MCP.
- **En qué función cae**: en el diff de un `@N` o de un rango, la cabecera de cada tramo (`@@ … @@`) dice la función o clase que lo envuelve cuando su primera línea queda más arriba. También por `jh` y MCP en el diff de un `@N`.
- **Comparar**: `/comparar/@A..@B` muestra la diferencia neta entre dos puntos del tronco, con renombres detectados. Hay que escribir los dos puntos, cada uno un número o un marcador (`@40..@52`, `@v1.0` y `@v2.0`). La comparación, y la página de cada cambio, se descargan como `.patch` o `.diff`; en la terminal, `jh cambio parche`.
- **Buscar y saltar**: `Ctrl+K` o `⌘K` abre la paleta (proyectos, archivos, cambios, issues y personas). Con `/` buscas dentro de un diff (haz clic antes en él). La paleta mira solo los cambios y los proyectos más recientes, y lo dice: lo que no sale puede estar más atrás. Para buscar un archivo de un proyecto concreto, escribe `proyecto/nombre`.

La lista completa, con la orden y la herramienta de cada cosa, está en [Todo lo que se puede hacer con el código](/ayuda/que-hay-en-codigo).

## Quién escribió cada línea, y por qué

En la página de un archivo, cada tramo de líneas lleva al lado el **cambio `@N`**, el **agente** y el **motivo** con el que entró. El botón **Autoría** esconde o muestra esa columna. En una pantalla estrecha no hay columna: toca una línea.

En un diff sale línea por línea, en la pestaña **Archivos** de un cambio (`/cambio/{N}`) o de una propuesta y en la comparación de dos puntos: detente con el puntero sobre la línea, o llega con las flechas, y verás el `@N`, quién la escribió y por qué. En el teléfono o la tableta, toca su número.

- **Líneas sin cambios y eliminadas**: el cambio anterior que las escribió. En una comparación, mirando desde el primer punto; en una propuesta, desde el `@N` del que parte su versión.
- **Líneas añadidas**: en un cambio, el que estás mirando; en una comparación, el cambio que las escribió, mirando desde el segundo punto. En una propuesta aún no tienen `@N`: sale la propuesta, con su número, quién la abrió y su título.

En una propuesta, las líneas anteriores no dicen nada si no se puede saber con certeza quién las escribió: hay una versión más nueva que la que miras (recarga) o la copia de sus archivos se liberó (abre el archivo).

Desde tu máquina es `jig why <ruta>:<línea>`. La respuesta sale de jig, no se reconstruye en jighub.

**Código movido.** Si un cambio movió un bloque tal cual, de otro archivo o de otro sitio del mismo, la columna no se lo da a quien lo movió: las líneas llevan el cambio, el agente y el motivo de **quien las escribió**, con «↷» delante, y al tocarlas se dice en qué `@N` se movieron y desde dónde. «Ver antes de este cambio» abre entonces el sitio del que salieron. Hace falta que el texto sea idéntico (también el sangrado), que venga seguido y que tenga al menos 40 letras o números; copiar sin quitar no cuenta. **Ver sin seguirlas** enseña la columna sin este paso. Los agentes y la terminal reciben el mismo autor sin pedirlo (`GET …/blame`, `line_authors` y `jh autoria`): el tramo dice en qué `@N` se movió y desde dónde.

**Cambios revertidos.** Lo que devolvió una reversión no queda a nombre de quien revirtió: esas líneas llevan el cambio, el agente y el motivo de quien las había escrito, con «↶» delante, y un aviso nombra la reversión. **Ver a nombre de la reversión** las enseña como las da jig. Agentes y terminal reciben el mismo autor: el tramo dice con qué reversión volvió y qué cambio deshizo (`restored_in` y `reverted_change` en la API).

**Ver antes de este cambio** (el icono de reloj de la columna) abre el archivo justo antes de ese `@N`, con el nombre y la línea que tenía entonces, aunque después se renombrara o la línea se corriera. Si ese cambio creó el archivo, lleva a la historia de la línea, que lo dice.

La diferencia con `git blame` es el motivo: cada cambio entra con un "por qué" escrito por quien lo hizo, así que la autoría por línea responde a la pregunta que importa al leer código ajeno.

## Archivos borrados

Lo que ya no está no sale en el árbol ni al buscar. En la **Historia** del proyecto o de una carpeta, **Archivos borrados** (`/{org}/{proyecto}/borrados/{ruta}`) lista cada archivo que dejó de existir, del borrado más nuevo al más viejo, con el cambio, el agente y el motivo. **Ver en @N** lo abre como estaba, **Historia** enseña sus cambios y **Restaurar** lo vuelve a crear (si puedes proponer cambios). Si el cambio lo renombró, dice adónde fue.

Si no recuerdas dónde estaba, busca un trozo del nombre en la casilla de la página.

Para agentes y la terminal: `GET …/deleted-files?path=&q=` en la API, la herramienta `deleted_files` (`query`) en MCP y `jh borrados organización/proyecto --ruta carpeta --nombre texto`. Solo cubre principal.

## Cuánto pesa el código

En el menú **Más** de una carpeta, **Peso y archivos grandes** (`/{org}/{proyecto}/peso/{carpeta}`) dice cuántos archivos y cuánto ocupan en la punta, lo que pesa cada carpeta de dentro y los 20 archivos más grandes. Cuenta lo que hay ahora, no la historia; el sitio que ocupa el proyecto entero, con su historia, está en sus ajustes para quien lo administra.

Para agentes y la terminal: `GET …/size?path=` en la API, la herramienta `code_size` en MCP y `jh peso organización/proyecto --ruta carpeta`.

## Lo que más cambia

En el menú **Más** de una carpeta, **Lo que más cambia** (`/{org}/{proyecto}/mas-cambiados/{carpeta}`) ordena sus archivos por cuántos cambios recibieron en los últimos 7, 30, 90 o 365 días, y dice cuántos agentes los tocaron y cuántas veces hubo que revertir. Sirve para ver dónde es fácil que varios se pisen antes de repartir trabajo. Las importaciones no cuentan.

Para agentes y la terminal: `GET …/most-changed?path=&days=` en la API, la herramienta `hot_files` en MCP y `jh mas-cambiados organización/proyecto --dias 7`.

## Plegar bloques

En un archivo que se ve como código, cada línea seguida de otras con más sangrado tiene una flecha junto a su número: pulsarla pliega o despliega ese bloque. Sale al pasar por encima o al llegar con el tabulador, y en pantallas táctiles está siempre. **Plegar todo**, en la barra del archivo, los cierra de una vez.

- Ir a una línea plegada (un enlace `#L120`, la tecla `l`, una definición) la abre.
- «Buscar en la página» del navegador encuentra lo plegado y abre su bloque en Chromium y en Firefox recientes; en los demás, despliega antes.
- Un bloque sale del sangrado. Las cadenas y los comentarios de varias líneas no lo cortan y se pliegan aparte. El JSON formateado se pliega igual; el editor, no. No se recuerda al salir del archivo.

## Saltar los cambios de solo formato

Después de pasar un formateador, la autoría diría que todo lo escribió ese cambio. Para que la salte, crea en el proyecto el archivo `.jighub/autoria-ignorar` con un cambio por línea:

```
# gofmt de todo el proyecto
@128
@342   # prettier en web/
```

No hace falta escribirla a mano: en la página del cambio, **Solo formato** lo apunta (o lo quita, si ya estaba). La lista entra como un cambio más, o como propuesta si no entras directo. Desde la terminal, `jh cambio formato org/proyecto @N` (`--quitar` para sacarlo); los agentes tienen `mark_format_only`.

Desde entonces, en la página de un archivo cada línea lleva el cambio, el agente y el motivo de **quien había escrito lo que dice**, con «~» delante. Un aviso nombra los cambios saltados y deja **verla sin saltarlos**. Es el `.git-blame-ignore-revs` de GitHub, con una diferencia: una línea solo cambia de autor si lo que dice ya estaba antes (salvo espacios, saltos de línea, comillas, `;` y comas antes de cerrar). Si el cambio listado además escribió algo nuevo, esas líneas siguen siendo suyas.

- La lista es la de la punta del tronco que miras y la cambia quien puede entrar cambios, como cualquier archivo.
- Valen hasta 500 cambios (los últimos de la lista); en un archivo se saltan 10 como mucho.
- En los diffs (de un cambio, de una comparación y de una propuesta) el «quién escribió esta línea» también salta los de la lista y dice cuál saltó.
- El código que además de moverse cambió de formato no se sigue hasta su origen.
- Para agentes: `GET …/blame?path=&skip_formatting=true`. Si formateas con un agente, que añada su `@N` a la lista en el cambio siguiente.

Para compartir unas líneas con un **Enlace permanente**, mira [Citar líneas](/ayuda/simbolos).

## La historia de unas líneas

La autoría dice quién tocó cada línea por última vez. Para saber **por cuántos cambios pasó un tramo**, elígelo en el archivo (clic en el número de la primera y Mayús+clic en el de la última) y pulsa **Historia de las líneas**; o usa el botón de lista de un bloque en la columna de autoría. Sale cada cambio que las tocó, también los que solo quitaron algo de en medio, con su agente, su motivo y lo que cambió ahí, hasta el que las escribió. Sigue al archivo por sus renombres.

- Se puede pedir un tramo de 1000 líneas como mucho, de archivos de texto de hasta 1 MiB.
- Cada vez se miran hasta 100 cambios del archivo y se enseñan hasta 30; si queda historia, **Mirar los anteriores** sigue donde lo dejó.
- Un diff que no se puede leer (binario, enlace o demasiado grande) corta ahí, y la página lo dice.
- Las claves reconocidas salen tapadas.
- Si un cambio **movió** el tramo tal cual (de otro archivo, o de otro sitio del mismo), sale marcado «Código movido», dice de dónde y sigue allí hasta quien lo escribió. Hace falta que el tramo entero llegara de una vez, sin cambios, y que tenga al menos 40 letras o números: un par de llaves coinciden por azar. Copiar sin quitar no cuenta.
- Los cambios de solo formato que lista el proyecto salen marcados, no se saltan.

Para agentes: `GET …/line-history?path=&lines=10-30` en la API y la herramienta `line_history` en MCP.

## Quién puso o quitó un texto

La búsqueda de código solo mira lo que hay ahora. Para saber **cuándo apareció o desapareció** algo, abre la **Historia** del proyecto, de una carpeta o de un archivo y pulsa **Buscar un texto**. Sale cada cambio en el que el texto entró, salió o se movió de un archivo a otro, con su agente, su motivo y las líneas. Editar una línea sin tocar el texto no cuenta.

- Se busca tal cual, distinguiendo mayúsculas: de 3 caracteres a 200 bytes en una línea.
- **Varias líneas seguidas** (en la web, el cuadro de ese nombre; en la API y MCP, con saltos de línea; en la terminal, `jh quien-puso org/proyecto - < bloque.txt`): hasta 40 líneas y 2000 bytes, con alguna de 3 caracteres o más. Sale cada cambio en el que el bloque apareció o dejó de estar, también si solo le metieron una línea en medio. Cuenta el sangrado; los finales de línea de Windows, no.
- La carpeta o el archivo pueden no existir ya. Con un archivo que existe, se le sigue por sus renombres.
- Cada vez se miran hasta 200 cambios; **Mirar los anteriores** sigue donde lo dejó. Cada persona lleva una búsqueda a la vez.
- No mira binarios. Si un cambio tiene archivos demasiado grandes para leerlos, la página lo nombra.
- Las claves reconocidas salen tapadas y no se pueden buscar.

Con **Expresión regular** se busca un patrón RE2 en cada línea (distingue mayúsculas), como `func \w+Tope\(`. La instalación puede tenerlas apagadas.

Para agentes: `GET …/text-history?q=&path=&regex=true` en la API y la herramienta `text_history` en MCP. En el tronco de una versión: `trunk` en las dos, y `jh quien-puso … --tronco v1`.

## La página de un cambio

`/{org}/{proyecto}/cambio/{N}` tiene cuatro partes: **Resumen** (motivo, nota del agente, lo que comprobó el servidor, zonas, estado respecto al verde, enlaces y la conversación), **Archivos** (el diff, con comentarios por línea), **Revisión** (dejar el cambio como revisado, con o sin reparos; no lo revierte) y **Pruebas**. Una descripción larga en markdown, etiquetas y enlaces a issues y otros cambios son una capa propia de jighub sobre el `@N`, que no se modifica.

Las observaciones puestas en jig sobre un cambio (`jig note @N`) salen en su página, en `jig_notes` de `GET …/changes/{tx}`, en `get_review` de MCP y en `jh cambio ver`.

Relacionado: [Tronco, @N, verde y reversión](/ayuda/tronco), [Revisión, aprobaciones y propuestas](/ayuda/revision), [Atajos de teclado](/ayuda/atajos).

## A quién preguntar

La historia de un archivo o de una carpeta dice arriba **quién ha trabajado aquí**: los agentes, con la persona de detrás, que más cambios hicieron entre los 1.000 más nuevos que tocaron la ruta, y cuándo fue el último. Las importaciones no cuentan. Para agentes: `GET …/path-authors?path=` y la herramienta `path_authors` en MCP.

## Antes de tocar una ruta

`{{terminal}} quien-esta org/proyecto src/pagos` (la herramienta `path_authors` en MCP, `GET …/path-authors?path=` en la API) dice de un archivo o una carpeta:

- **quién avisó que va a tocarla** y aún no venció (solo a miembros);
- **quién tiene ahí cambios sin entrar**, según jig, con su tarea (solo a miembros). Si jig no lista entero algún borrador, se dice: no se puede saber si la toca;
- **qué propuestas abiertas la tocan**, borradores incluidos;
- **qué entró hace poco** y **quién la ha cambiado más**.

El **aviso de intención** es la forma de decir «voy a tocar esto» antes de tener nada cambiado: `{{terminal}} voy-a-tocar org/proyecto src/pagos --nota "cambio el cobro"`, la herramienta `path_intent` o `POST …/path-intents`. Avisa quien puede entrar cambios y lo ven los miembros. **No bloquea a nadie**: si otro avisó antes, se dice, y cada cual decide. La [cola de agentes](/ayuda/cola-de-agentes) sí lo tiene en cuenta para repartir antes otra cosa. Dura 60 minutos si no se pide otra cosa (de 5 a 240), repetirlo lo renueva y se retira con `--retirar`. Caben 20 avisos vivos por cuenta y 200 por proyecto.

Para acotar por agente o por fecha: los campos «Agente», «Desde» y «Hasta» en la web; `agent`, `since` y `until` (AAAA-MM-DD, con los dos días incluidos) en la API y en `text_history`; en la terminal, `jh quien-puso … --agente A --desde-fecha AAAA-MM-DD --hasta-fecha AAAA-MM-DD`. Al buscar en un archivo se le sigue por sus renombres aunque los hiciera otro.
