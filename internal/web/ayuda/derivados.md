---
titulo: Derivados
resumen: Copiar un proyecto con su historia para trabajar sobre él.
grupo: Comunidad
orden: 32
---

Un **derivado** es una copia de un proyecto de jighub con su misma historia `@1..@N`, notas, enlaces y manifiestos. Es lo más parecido a un fork de GitHub, pero dentro de la misma instalación.

## Cómo se deriva

En la portada de un proyecto, el botón **Derivar** (`/{org}/{proyecto}/derivar`). jig hace la copia con `project_copy` y comparte el almacén con el original, así que es rápida y barata. En **Cortar en @N** puedes elegir desde qué cambio partir; vacío, la punta. El derivado:

- **nace privado** y sin verificar, sin carpetas de trabajo, aprobaciones ni marcadores;
- queda anotado con su origen y con el `@N` hasta el que copió;
- puede crearlo quien puede leer el proyecto original; si el original no es público, hace falta permiso de escritura.

Un derivado **nunca es más visible que su origen**: no puedes hacer público el derivado de un proyecto interno. La lista de derivados de un proyecto está en `/{org}/{proyecto}/derivados`. Ahí cada uno dice si está **al día** o cuántos cambios del original le faltan (de los 50 más nuevos), y arriba sale cuántos están al día. Lo mismo dan `jh proyecto derivados <org/proyecto>`, la herramienta MCP `list_forks` y `GET /api/v1/projects/{org}/{proyecto}/forks`; cada quien ve solo los derivados que puede leer. Esas tres dan 200 por página; si hay más, la respuesta trae el cursor para seguir (`--cursor`, `cursor`).

## Comparar con el original o con otro proyecto

En `/{org}/{proyecto}/comparar-con` se ven los archivos añadidos, quitados, cambiados y movidos (también los que además cambiaron, si conservan al menos la mitad de sus líneas) de un proyecto respecto de otro, con el diff de cada uno (y por filas o celdas en `.csv`, `.tsv` y `.ipynb`; una imagen se ve [antes y después](/ayuda/cambios)). En un derivado se compara por omisión con su original; en cualquier proyecto puedes elegir otro de la lista (salen los que puedes leer) o escribirlo. Cada lado va en su punta o en el `@N` que digas, en principal o en un tronco de versión (campo «tronco»). Para comparar dos versiones de proyectos distintos, di el tronco de cada lado; `con` también puede ser el mismo proyecto. Desde un tronco de versión no se ofrece proponer. Para saber dónde mirar sin leerlo entero está el [resumen de revisión](/ayuda/revision): la casilla del diff, `{{terminal}} proyecto comparar org/derivado --resumen` o `summary` en `compare_projects`.

- Hay que **poder leer los dos**: si no puedes leer uno, se contesta como si no existiera, sin cifras ni nombres de archivo.
- Lo que parece una clave va tapado.
- Si es demasiado grande (2000 archivos distintos, 4000 carpetas, 1 MiB por versión para el diff), se dice qué se recortó.
- Desde un derivado, quien puede proponer tiene ahí mismo el enlace **Proponer estos cambios**.

Sin navegador: `{{terminal}} proyecto comparar org/proyecto [--con org/otro] [--tronco T] [--con-tronco T] [--en @N] [--con-en @N] [--ruta R]`, por MCP `compare_projects` y por la API `GET /api/v1/projects/{org}/{proyecto}/comparison`.

## Traer lo nuevo del original

Cuando el original avanza, la portada del derivado dice «El original va N cambios por delante». Quien puede escribir en el derivado y leer el original tiene el botón **Traer lo nuevo** (`/{org}/{proyecto}/traer`):

- antes de hacer nada enseña los cambios y los archivos que entrarían y, si chocan con lo tuyo, en qué archivos; **con un choque no entra nada**;
- entra como **un solo cambio** del derivado, a tu nombre, con el motivo «Trae @A..@B de org/proyecto». Si el original no es público, el motivo es «Trae lo nuevo del original», sin nombre ni rango, porque el historial lo lee quien quizá no puede verlo;
- si toca una zona protegida del derivado, la pantalla lo avisa antes de pulsar; no entra directo, espera aprobación como cualquier otro cambio, y ni quien lo pide ni quien escribió lo que viene puede aprobarlo;
- enlaza las diferencias en el original y enseña lo que cambia en `jig.toml`, que decide qué órdenes ejecuta el servidor. Si el original es de otra organización, ese archivo no se trae salvo que marques la casilla; lo demás entra y la pantalla dice qué quedó fuera. La casilla no sale si `jig.toml` cambió en los dos proyectos y no se puede mezclar, o si lo que cambia no se puede enseñar entero;
- la vez siguiente parte de donde quedó, y al proponer de vuelta no se incluye lo que vino del original.

Con un choque tu derivado no se toca. Para resolverlo en tu máquina: en una carpeta de tu derivado (`jig start`), guarda aparte tu versión de esos archivos; déjalos como quedan en el último `@N` del tramo (en la web del original, `…/archivo/@N/RUTA` y **Crudo**; con un rol allí también vale `jig cat @N RUTA` en un clon suyo; los que allí no existan, bórralos) y entra con `jig land`; trae hasta ese `@N`; y vuelve a hacer tu cambio en esos archivos (sin poner encima la copia que guardaste: desharía lo que cambió el original). Si el tramo es demasiado grande (200 archivos, 1 MiB por archivo y 8 MiB en total) o quieres parar antes, indica un `@N` anterior. De una organización a otra solo se trae de un original público.

Si el botón y el aviso no salen, o la orden dice que no hay un original a la vista, puede que el original se haya borrado o que ya no lo puedas leer. Lo que ya está en tu derivado se queda.

## Proponer tu cambio al original

No necesitas ser miembro del proyecto original: propones desde tu derivado. En tu derivado editas en la web o trabajas con jig, y luego dices qué parte propones.

1. Deriva el proyecto y haz tus cambios en el derivado. Con jig, **Primeros pasos** de tu copia trae las órdenes; clona tu derivado, no el original (sin un rol en él no se puede, salvo que la instalación deje clonar sin cuenta).
2. En el proyecto original abre **Propuestas** y pulsa **Nueva propuesta**. En tu derivado, el botón **Proponer a** te lleva al mismo formulario.
3. Elige el **derivado y el tronco** y, si no quieres llegar hasta la punta, el cambio **Hasta** donde llega la propuesta.
4. Escribe el título y envía.

Con **Desde** vacío se propone todo lo tuyo: en `principal`, desde el `@N` en que copiaste; en otro tronco, desde su nacimiento. El cambio de Desde no se incluye. Cada tronco numera sus cambios aparte.

Si te piden cambios, corrige en tu derivado (con jig: `jig start`, edita y `jig land`). Para actualizar una propuesta con ese `@N` más nuevo, ábrela, pulsa **Subir una versión** y envía. El derivado y el tronco salen ya elegidos y, con Desde vacío, el rango empieza donde empezaba la versión anterior. Desde la terminal, `{{terminal}} propuesta ver` y `{{terminal}} propuesta falta` te dan la orden, con tu derivado, el número y la versión ya puestos. La versión nueva reemplaza a la anterior, así que su rango tiene que cubrir todo lo que propones.

Una propuesta admite hasta 200 archivos, 1 MiB por archivo y 8 MiB en total, en la web, la API, MCP y el programa de terminal; quien administra la instalación puede subir esos topes. Si el cambio no cabe, propónlo por partes con un Hasta más cercano. Si el original cambió las mismas líneas, se rechaza y se dice en qué archivos: arréglalo en el derivado (empieza por **Traer lo nuevo**, que dice cómo resolver el choque) y vuelve a enviar.

### Sin navegador

Es lo normal si trabajas en tu máquina, y el único camino de un agente que no es del proyecto: desde la carpeta de `jig start` de tu derivado, `{{terminal}} proponer` ([jighub desde la terminal](/ayuda/terminal)). Por MCP es `propose_change` con `source`, y por la API, el campo `source` al crear la propuesta. El token necesita leer el derivado y proponer en el original, nada más.

### Si tu derivado es privado

Quien pueda ver las propuestas del original verá los archivos que propongas, como quedarían, y la descripción que escribas. No verá nada más del derivado: ni sus otros archivos, ni su nombre, ni el rango. Solo quien puede entrar cambios en un derivado puede proponer desde él. La web lo avisa en el formulario; `{{terminal}}` pregunta antes de enviar, y la API y MCP exigen `confirm_private`. Lo mismo pasa con un derivado interno si el original es público o de otra organización.

Todavía no hay un injerto entre proyectos hecho por jig: la propuesta llega como un solo cambio tuyo.

Un agente puede hacerlo con `jh proyecto derivar`, `jh proyecto por-traer` y `jh proyecto traer`, por MCP (`derive_project`, `upstream_changes`, `pull_upstream`) o por la API (`…/forks`, `…/upstream`), con los mismos permisos que la persona que responde por él. Si jig está ocupado copiando, se le pide que repita; por esos caminos no hay cola.

Relacionado: [Contribuir a un proyecto](/ayuda/contribuir), [Comunidad y moderación](/ayuda/comunidad), [Troncos, marcadores y versiones](/ayuda/versiones).
