---
titulo: Buscar código en todos tus proyectos
resumen: Un texto o una expresión regular en el código de todos los proyectos que puedes ver, también para saber quién usa una función desde otro proyecto.
grupo: Conceptos de jig en la web
orden: 19
---

En **Buscar, Código** (`/buscar/codigo`) se busca texto exacto o una expresión regular en el código de todos los proyectos que puedes ver. Hace falta entrar con tu cuenta. Las expresiones regulares solo valen donde la instalación las tiene encendidas.

Sirve, por ejemplo, para saber quién usa una función desde otro proyecto: escribe su nombre y marca «Palabra completa». Compara texto, no tipos: dos funciones con el mismo nombre salen juntas.

## Qué se puede escribir

Lo mismo que en la búsqueda de un proyecto (texto, «frase exacta», expresión regular RE2, `ruta:`, `-ruta:`, `archivo:`, `-archivo:`, `lenguaje:`, `-lenguaje:`, `agente:` y `-agente:`) y además:

- `org:acme` busca solo en los proyectos de esa organización.
- `proyecto:acme/web` (o `org:acme proyecto:web`) busca en ese proyecto.

Junto a cada archivo sale el último cambio que lo tocó: quién, qué `@N` y su motivo. Si la historia de un proyecto aún no está leída entera, `agente:` no puede comprobarlo todo y la página lo dice («no se miró entero»).

## Qué se mira y hasta dónde

Gasta lo mismo que una búsqueda normal, repartido entre los proyectos, así que no siempre llega a todo. Cuando no llega, la página lo dice.

- En cada proyecto se mira el último `@N` que tiene índice de búsqueda, que puede ir un poco por detrás de la punta. El `@N` sale junto al nombre del proyecto. Un proyecto sin índice aparece en «Sin mirar».
- Se miran hasta 50 proyectos por vez, en orden de organización y nombre. «Seguir en los siguientes proyectos» continúa.
- De cada proyecto salen hasta 5 archivos; «Ver todo en este proyecto» abre la búsqueda completa allí. Buscando en uno solo (`proyecto:`) salen 30, y por la API, MCP y `jh` se piden los siguientes (`skip`, `--saltar`). Si solo interesa dónde, `files_only` (MCP) o `--solo-archivos` (`jh`) dejan fuera las líneas.
- En total, hasta 1 000 líneas, 10 segundos de búsqueda (y 12 contando la lectura de las listas de archivos), dentro de tu cuota de 30 segundos por minuto.
- Como en cada proyecto, quedan fuera los binarios, lo minificado, los archivos de más de 1 MiB y, sin `ruta:`, el código generado y las dependencias.
- Solo el tronco principal. Otro tronco se busca de un proyecto cada vez: `proyecto:acme/web tronco:v1` busca en la punta de `v1` (en la web abre la búsqueda del proyecto).

Un proyecto que no puedes ver no se mira ni se cuenta.

## Que te avise de lo nuevo

Tras buscar, **Avisarme si aparece algo nuevo** guarda la búsqueda; en la búsqueda de un proyecto queda ceñida a él (`proyecto:`). Cuando en un proyecto que puedes leer aparece una línea que coincide y no estaba, te llega a «Para mirar», y a tu correo según tus ajustes. Lo que ya hay no avisa. Se miran cada pocos minutos, en el `@N` que tiene índice. Si en un proyecto coinciden más de 1 000 líneas, de ese no avisa: afina la búsqueda. Hasta 20; se quitan en [Búsquedas guardadas](/ajustes/busquedas). Por la API: `GET` y `POST /api/v1/user/saved-searches`, `DELETE …/{id}`; por `jh`: `busquedas`, `busqueda guardar` y `busqueda quitar`.

## Cómo va con el tiempo

En [Búsquedas guardadas](/ajustes/busquedas), **Evolución** dice cuántas líneas y archivos coinciden en cada proyecto a lo largo de sus `@N`, con un dibujo, una tabla y **Descargar CSV**. Sirve para seguir una migración o los TODO que quedan.

- Se anota el primer recuento de cada proyecto y cada cambio, desde que se guarda la búsqueda. No se recalcula toda la historia.
- En una búsqueda ceñida a un proyecto (`proyecto:`), **Contar cambios anteriores** cuenta hasta 8 repartidos desde el `@N` que digas (sin él, los últimos 200). Tarda unos minutos.
- Con una **meta** (0 para eliminar algo), la página dice si se cumplió y te llega un aviso cuando las coincidencias de un proyecto suben, también si vuelve una línea que ya estaba antes.
- Un «≥» es «al menos tantas»: había 1 000 o más, o archivos sin índice.
- Solo la ves tú, y solo de los proyectos que puedes leer en ese momento. Se guarda un año, hasta 200 puntos por proyecto.

Por la API: `GET /api/v1/user/saved-searches/{id}/evolution` (`?format=csv`), `PUT …/goal` y `POST …/sample`. Por `jh`: `{{terminal}} busqueda evolucion`, `{{terminal}} busqueda meta` y `{{terminal}} busqueda muestra`. Por MCP: `search_evolution`, `set_search_goal` y `sample_search_history`. Son de la cuenta de una persona: con un token de agente no están.

## Por la API

`GET /api/v1/search/code?q=…` con un token. Devuelve solo proyectos que el token puede leer. Ver [API](/ayuda/api).

Para buscar en un cambio concreto de un proyecto, con `proyecto:` en la consulta añade `ref=@35` o un marcador (`ref=verde`); por `jh`, `jh buscar "texto proyecto:acme/web" --cambio @35`; por MCP, `ref` en `search_code`. Un `@N` antiguo se indexa al pedirlo: si no dio tiempo, lo dice y se repite en unos segundos.

## En otro tronco

En el aviso «Miras el tronco…», **Buscar texto en este tronco** busca en su punta; en «En» va un número (`@3`). Por la API y MCP, `ref=v1@3` o `ref=v1@tip`; por `jh`, `--cambio v1@tip`. `agente:` y `-agente:` valen (con un tope de 10 000 cambios hacia atrás). Las definiciones y el último cambio de cada archivo solo salen en el tronco principal. **Avisarme si aparece algo nuevo aquí** también vale: guarda la búsqueda con `tronco:v1`, que va con `proyecto:` y sin `agente:`.

## Para agentes (MCP)

La herramienta `search_code` de [MCP](/ayuda/agentes) hace la misma búsqueda. Mira solo los proyectos que alcanza el token del agente, aunque quien responde por él vea más, y dice lo que no miró.

Un proyecto que todavía no tiene índice de búsqueda sale entre los que no se miraron y se pide su índice: repite la búsqueda en un momento.

## En qué está escrito

La portada del proyecto reparte los bytes por lenguaje. De una carpeta, o desde fuera de la web: `jh lenguajes organización/proyecto --ruta internal`, la herramienta MCP `project_languages` o `GET /api/v1/projects/{org}/{proyecto}/languages?path=`.

Si el reparto no refleja el proyecto, se corrige en el `.gitattributes` de la raíz, con los mismos atributos que GitHub y GitLab:

```
externo/**    linguist-vendored
*.gen.go      linguist-generated
docs/**       linguist-documentation
*.h           linguist-language=C++
*.md          linguist-detectable
```

Lo que ya queda fuera por omisión (`vendor`, `node_modules`, `dist`, binarios y lockfiles) no se vuelve a contar. Una línea que no vaya a funcionar sale en `jh revisar-config`.

## Acotar

En «En» va un `@N` o el nombre de un marcador: `verde` busca en lo último que pasó las pruebas.

`contiene:texto` deja solo las coincidencias de archivos que además llevan ese texto, y `-contiene:texto` las de los que no lo llevan: `func Manejar -contiene:rls.WithOrg`. No distinguen mayúsculas; con espacios, entre comillas.

`símbolo:Nombre`, solo, en la búsqueda de un proyecto lleva a la página de [símbolos](/ayuda/simbolos): dónde se define y quién lo usa. Desde una carpeta, «Más» y «Buscar en esta carpeta» abre la búsqueda con su filtro `ruta:` puesto. Debajo de la cabecera de resultados salen los lenguajes y las carpetas donde hay coincidencias, con cuántos archivos cada uno: al pulsar uno se añade su filtro a la búsqueda. Si de un archivo no se ven todas las líneas, «Buscar solo en este archivo» las trae.

## Enlazar y descargar

En una búsqueda de un proyecto, «Enlace permanente a esta búsqueda» la fija en el cambio que se miró: quien lo abra ve lo mismo aunque el tronco haya seguido. «Descargar CSV» (con sesión) baja las coincidencias, una por fila, con las claves reconocidas tapadas; hasta 5000 filas y 10 descargas por minuto.

## Definiciones

Si lo buscado es un nombre de programa (una función, un tipo), encima de las coincidencias sale «Se define en», con el archivo y la línea. Sale del índice de símbolos: en un proyecto recién llegado puede tardar en aparecer.

## Archivos por su nombre

Al buscar texto dentro de un proyecto, encima de las coincidencias salen los archivos que se llaman como lo escrito. Para ir directo a uno, la tecla `t`.

En todos los proyectos: en `/buscar/codigo`, marca **Solo nombres de archivo** (`jh buscar "Dockerfile" --nombres`, `find_files` sin `project` o `GET /api/v1/search/files?q=…`). De cada proyecto salen 10; con `proyecto:`, hasta 100.

Sin abrir la web: `jh buscar-archivos organización/proyecto "server lenguaje:go"`, la herramienta `find_files` de MCP o `GET /api/v1/projects/{org}/{proyecto}/files?q=…`. Las palabras tienen que estar en la ruta; con `*` o `?` son un patrón (`*_test.go`) y valen `ruta:`, `-ruta:`, `archivo:` y `lenguaje:`.

Solo con filtros es el listado de un árbol: `jh buscar-archivos organización/proyecto "ruta:internal/**"` da todo lo que hay debajo, por orden de ruta, y `--despues` sigue (en la API y MCP, `after`).

`archivo:server.go` es ese archivo, por su nombre o el final de su ruta (`archivo:web/server.go`); con `*` es un patrón (`-archivo:*_test.go`). `-lenguaje:` deja fuera un lenguaje y `-agente:` lo último que tocó un agente.

## TODO y FIXME

`…/por-hacer` (enlazado desde la búsqueda de un proyecto) lista las líneas de `principal` (o del tronco que mires, con `?tronco=v1`) que llevan `TODO` o `FIXME`, con el `@N`, el agente y la persona que escribieron cada una, y «Abrir issue» con el enlace a la línea ya puesto. Se puede acotar por carpeta y por marca, y mirar un `@N` anterior. Se calcula al pedirlo: hasta 500 líneas, 40 por página, y cuesta como una búsqueda. Desde la terminal, `jh por-hacer org/proyecto`; un agente, con `code_todos`; por la API, `GET /api/v1/projects/{org}/{project}/todos`. Los de otro tronco salen también con `--tronco v1` en `jh`, o `trunk` en el MCP y la API.
