---
titulo: Buscar código en todos tus proyectos
resumen: Un texto o una expresión regular en el código de todos los proyectos que puedes ver, también para saber quién usa una función desde otro proyecto.
grupo: Conceptos de jig en la web
orden: 19
---

En **Buscar, Código** (`/buscar/codigo`) se busca texto exacto o una expresión regular en el código de todos los proyectos que puedes ver. Hace falta entrar con tu cuenta. Las expresiones regulares solo valen donde la instalación las tiene encendidas.

Sirve, por ejemplo, para saber quién usa una función desde otro proyecto: escribe su nombre y marca «Palabra completa». Compara texto, no tipos: dos funciones con el mismo nombre salen juntas.

## Qué se puede escribir

Lo mismo que en la búsqueda de un proyecto (texto, «frase exacta», expresión regular RE2, `ruta:`, `-ruta:` y `lenguaje:`) y además:

- `org:acme` busca solo en los proyectos de esa organización.
- `proyecto:acme/web` (o `org:acme proyecto:web`) busca en ese proyecto.

- `agente:ana` deja solo los archivos cuyo último cambio es de ese agente.

Junto a cada archivo sale el último cambio que lo tocó: quién, qué `@N` y su motivo. Si la historia de un proyecto aún no está leída entera, `agente:` no puede comprobarlo todo y la página lo dice («no se miró entero»).

## Qué se mira y hasta dónde

Gasta lo mismo que una búsqueda normal, repartido entre los proyectos, así que no siempre llega a todo. Cuando no llega, la página lo dice.

- En cada proyecto se mira el último `@N` que tiene índice de búsqueda, que puede ir un poco por detrás de la punta. El `@N` sale junto al nombre del proyecto. Un proyecto sin índice aparece en «Sin mirar».
- Se miran hasta 50 proyectos por vez, en orden de organización y nombre. «Seguir en los siguientes proyectos» continúa.
- De cada proyecto salen hasta 5 archivos; «Ver todo en este proyecto» abre la búsqueda completa allí.
- En total, hasta 1 000 líneas, 10 segundos de búsqueda (y 12 contando la lectura de las listas de archivos), dentro de tu cuota de 30 segundos por minuto.
- Como en cada proyecto, quedan fuera los binarios, lo minificado, los archivos de más de 1 MiB y, sin `ruta:`, el código generado y las dependencias.
- Solo el tronco principal.

Un proyecto que no puedes ver no se mira ni se cuenta.

## Por la API

`GET /api/v1/search/code?q=…` con un token. Devuelve solo proyectos que el token puede leer. Ver [API](/ayuda/api).

## Para agentes (MCP)

La herramienta `search_code` de [MCP](/ayuda/agentes) hace la misma búsqueda. Mira solo los proyectos que alcanza el token del agente, aunque quien responde por él vea más, y dice lo que no miró.

Un proyecto que todavía no tiene índice de búsqueda sale entre los que no se miraron y se pide su índice: repite la búsqueda en un momento.
