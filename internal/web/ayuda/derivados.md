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

Un derivado **nunca es más visible que su origen**: no puedes hacer público el derivado de un proyecto interno. La lista de derivados de un proyecto está en `/{org}/{proyecto}/derivados`.

## Traer lo nuevo del original

Cuando el original avanza, la portada del derivado dice «El original va N cambios por delante». Quien puede escribir en el derivado y leer el original tiene el botón **Traer lo nuevo** (`/{org}/{proyecto}/traer`):

- antes de hacer nada enseña los cambios y los archivos que entrarían y, si chocan con lo tuyo, en qué archivos; **con un choque no entra nada**;
- entra como **un solo cambio** del derivado, a tu nombre, con el motivo «Trae @A..@B de org/proyecto». Si el original no es público, el motivo es «Trae lo nuevo del original», sin nombre ni rango, porque el historial lo lee quien quizá no puede verlo;
- si toca una zona protegida del derivado, la pantalla lo avisa antes de pulsar; no entra directo, espera aprobación como cualquier otro cambio, y ni quien lo pide ni quien escribió lo que viene puede aprobarlo;
- enlaza las diferencias en el original y enseña lo que cambia en `jig.toml`, que decide qué órdenes ejecuta el servidor. Si el original es de otra organización, ese archivo no se trae salvo que marques la casilla; lo demás entra y la pantalla dice qué quedó fuera. La casilla no sale si `jig.toml` cambió en los dos proyectos y no se puede mezclar, o si lo que cambia no se puede enseñar entero;
- la vez siguiente parte de donde quedó, y al proponer de vuelta no se incluye lo que vino del original.

Para resolver un choque, deja esos archivos como estaban en el primer `@N` del tramo o como quedan en el último, trae, y vuelve a aplicar lo tuyo. Si el tramo es demasiado grande (200 archivos, 1 MiB por archivo y 8 MiB en total) o quieres parar antes, indica un `@N` anterior. De una organización a otra solo se trae de un original público.

## Qué falta

- Contribuir de vuelta funciona como una [propuesta](/ayuda/revision) desde el derivado, aplicando el rango de cambios como parche sobre el original. Aún no hay un injerto entre proyectos hecho por jig.
- Solo se copia el tronco principal.

Para devolver tus cambios: en el proyecto original, abre **Propuestas**, pulsa **Nueva propuesta** y elige **Desde un derivado**.

Relacionado: [Comunidad y moderación](/ayuda/comunidad), [Troncos, marcadores y versiones](/ayuda/versiones).
