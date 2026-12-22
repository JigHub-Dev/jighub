---
titulo: Troncos, marcadores y versiones
resumen: Nombres para puntos del tronco, publicar versiones y los troncos de un proyecto.
grupo: Conceptos de jig en la web
orden: 15
---

## Marcadores

Un **marcador** es un nombre que apunta a un `@N`. jig pone dos: `@verde` y `@verde-completo`. Un proyecto puede crear los suyos, por ejemplo `@produccion`. Hay dos tipos: **fijos**, que no se mueven (como una etiqueta de git), y **móviles**, que se mueven a mano. En la web se ven en el tronco, en cada cambio y en los rangos (`@produccion..@verde`). Se crean y se mueven desde la pestaña Troncos de cada proyecto, con permiso de land. Para ver el código en un marcador, escribe su nombre en «Ir a otro cambio» o ponlo donde va el número en la dirección (`/arbol/@produccion`); `/descargar/produccion.zip` baja ese código.

## Versiones

Una **versión** (`/{org}/{proyecto}/versiones`) se apoya en un marcador fijo con la etiqueta de la versión (`v1.4`). Al publicarla se congela su resumen de cambios: por tarea y por etiqueta, con los agentes y las personas que participaron. Las notas escritas se pueden editar; el `@N` y la etiqueta, no. Cada versión ofrece archivos `tar.gz` y `zip` reproducibles con su suma SHA-256. Los borradores solo los ven quienes pueden hacer land.

No confundir con `jig release`: ese comando solo libera la carpeta de un agente y no tiene relación con las versiones.

## Troncos

Un proyecto tiene un tronco `principal`. Además puedes crear otros, con nombre y propósito, por ejemplo para mantener una versión anterior o aislar una obra grande. Se crean y se cierran en la pantalla Troncos (`/{org}/{proyecto}/troncos`), con permiso de land; uno cerrado no se vuelve a abrir. Para trabajar en uno desde tu máquina: `jig start "tarea" --trunk v1`.

Relacionado: [Tronco, @N, verde y reversión](/ayuda/tronco), [Revisión, aprobaciones y propuestas](/ayuda/revision), [API](/ayuda/api).
