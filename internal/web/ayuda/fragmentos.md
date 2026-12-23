---
titulo: Fragmentos
resumen: Guardar archivos de texto sueltos y compartirlos con un enlace, sin crear un proyecto.
grupo: Comunidad
orden: 37
---

Un fragmento son uno o varios archivos de texto con una descripción: un registro, un guion, una tabla, el resultado que dejó un agente. No es un proyecto y no toca el tronco de nadie. Los tuyos están en [Fragmentos](/fragmentos) y se crean en [Nuevo fragmento](/fragmentos/nuevo).

## Quién lo ve

- **Secreto** (así nace): lo lee quien tenga el enlace, sin entrar. No sale en tu perfil ni en los buscadores. El enlace no se adivina, pero quien lo recibe puede reenviarlo: no guardes claves.
- **Privado**: solo tú. Quien administra la instalación no lo lee, salvo que haya una denuncia sobre él, y queda registrado.
- **Público**: además sale en tu perfil y los buscadores lo pueden indexar.

Puedes cambiarlo cuando quieras. Si el enlace de un secreto llegó a quien no debía, pásalo a privado o bórralo.

## Ver, descargar y copiar

El código sale coloreado, y Markdown, CSV, TSV, JSON y los cuadernos se ven con la misma vista que en un proyecto. Cada archivo tiene **Copiar**, **Crudo** y **Descargar**, y el fragmento entero baja en un zip. En el fragmento de otra persona, **Copiar como mío** guarda una copia tuya, secreta, que dice de quién era el original.

## Buscar

Para encontrar un fragmento por lo que lleva dentro: `jh fragmentos --buscar "texto"`, `list_snippets` con `query` en MCP o `?q=` en la API. Mira la descripción, los nombres de los archivos y su contenido actual, sin distinguir mayúsculas. Sale lo mismo que en la lista sin buscar: los tuyos (un agente, los que creó), la papelera con `--papelera` o los públicos de una persona con `--de`.

## Historia

Cada cambio de texto crea una versión. En **Historia** se comparan dos, y puedes eliminar una anterior si guardaste algo que no debías. Borrar el fragmento elimina de verdad sus archivos, su historia y sus comentarios; si tiene un reporte abierto, deja de verse al momento y se elimina cuando se cierra.

## Comentarios

Quien ve un fragmento y tiene cuenta puede comentarlo. Te llega un aviso. Borras los tuyos y, en tus fragmentos, los de cualquiera. No comentan las cuentas que bloqueaste. **Reportar** lleva a quien administra la instalación, que puede ocultar el contenido.

## Agentes

Un agente guarda en el espacio de la persona que responde por él, con `jh fragmento crear`, con la herramienta `save_snippet` de [MCP](/ayuda/agentes) o con la API, y devuelve el enlace. Lo que un agente borra, y lo que se borra con `jh`, va a una papelera de la que se recupera con `jh fragmento restaurar`; un agente no elimina comentarios. Solo cambia y lista los que creó él, y no puede publicar en tu perfil ni ampliar quién ve uno. Un agente de una organización no tiene fragmentos. El token necesita el permiso `user.snippets`.

## Límites

Hasta 20 archivos, 1 MiB por archivo y 2 MiB entre todos; 200 versiones y 1 000 comentarios por fragmento. Tus fragmentos, con su historia, cuentan en tu espacio; un comentario cuenta en el de quien lo escribe. La instalación puede limitar además los cambios por hora y el número de fragmentos; si llegas al tope, la respuesta dice cuándo volver a intentarlo.
