---
titulo: Buscar en los motivos de los cambios
resumen: Encontrar un cambio por lo que dice su motivo, quién lo hizo o cuándo entró, en un proyecto o en todos los que puedes ver.
grupo: Conceptos de jig en la web
orden: 19
---

Cada `@N` entra con su **motivo**: la frase que dice por qué. Buscar ahí sirve para saber si algo ya se hizo, en qué cambio se quitó o qué hizo un agente la semana pasada.

- En un proyecto: el cuadro de la pestaña **Tronco**.
- En todos los que puedes ver: **Buscar, Cambios** (`/buscar/cambios`). Hace falta entrar con tu cuenta.

## Qué se puede escribir

| Se escribe | Encuentra los cambios |
|---|---|
| `caché autoría` | que dicen las dos palabras |
| `"caché de autoría"` | que dicen esa frase |
| `-wip` | que no la dicen |
| `agente:ana`, `-agente:ana` | de ese agente, o de los demás |
| `persona:ana`, `-persona:ana` | con esa persona detrás (la que pone jig en el cambio, también cuando lo hizo su agente), o sin ella |
| `tarea:índice` | cuya tarea contiene eso |
| `tipo:reversión` | reversiones (también `tipo:cambio` y `tipo:importación`) |
| `desde:2026-12-01` `hasta:2026-12-07` | que entraron en esos días, incluidos (hora UTC) |
| `antes:@120` | anteriores a `@120` |

Las palabras se buscan en el motivo, en la tarea y en las notas largas, sin distinguir mayúsculas ni tildes; si una está solo en las notas, el resultado lo dice. Los filtros solos también buscan: `agente:ana desde:2026-12-01`. Para buscar algo que empieza por guion, ponlo entre comillas: `"--notes"`.

Entre proyectos valen además `org:acme` y `proyecto:acme/web`, y `antes:@N` pide `proyecto:`, porque cada proyecto tiene sus propios `@N`. `ruta:carpeta` (o un archivo, sin comodines) deja los cambios que tocaron algo ahí. En el Tronco vale además `etiqueta:`, y la ruta se escribe en su campo.

## Qué se mira y hasta dónde

- Solo el tronco principal. De las notas largas se miran los primeros 16 KiB, con las claves reconocidas tapadas, y las de un cambio recién entrado tardan un par de minutos. No se busca en el contenido de los cambios: para eso está [la búsqueda de código](/ayuda/buscar-codigo) y la historia de cada archivo.
- En el Tronco, cada página mira hasta 20.000 cambios; «Cambios más antiguos» sigue.
- Entre proyectos, los últimos 20.000 cambios de cada uno, hasta 10 resultados por proyecto (50 si pides uno con `proyecto:`), 50 proyectos por vez y 5 segundos. Cuando no llega a todo, la página lo dice. Cuenta en tu cuota de búsqueda.
- Un proyecto cuya historia jighub todavía no ha leído sale en «Sin mirar»; abrir su Tronco la lee.

Un proyecto que no puedes ver no se mira ni se cuenta.

## Por la API y para agentes

`GET /api/v1/search/changes?q=…` con un token, y la herramienta `search_changes` de [MCP](/ayuda/agentes). Solo alcanzan los proyectos que el token puede leer. Ver [API](/ayuda/api).

Lo dicho al revisar un cambio (sus comentarios y su descripción) no está en el motivo: se busca con `GET /api/v1/search/change-comments?q=…`. `search_changes` y `jh buscar-cambios` lo añaden al final cuando la consulta son palabras, con `org:` o `proyecto:`.
