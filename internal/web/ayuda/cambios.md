---
titulo: Cambiar, proponer, unir y deshacer
resumen: Edita un archivo en la web, propón un cambio a otra persona, únelo y deshazlo.
grupo: Empezar
orden: 3
---

## Cambiar un archivo de tu proyecto

1. En **Código**, abre el archivo y pulsa **Editar**. Para uno nuevo, **Crear archivo**.
2. Escribe en **Motivo del cambio** por qué lo haces.
3. Pulsa **Guardar en el tronco**.

El cambio entra como el siguiente `@N`, a tu nombre.

Si mientras escribías alguien cambió lo mismo, no se pisa: la pantalla te lo dice y conserva lo que escribiste. Si se cierra la sesión o falla el envío, lo escrito se guarda en tu navegador; los archivos que ibas a subir hay que elegirlos otra vez.

[![Editor de un archivo con su vista previa](/ayuda/img/editar.jpg)](/ayuda/img/editar.jpg)

En la página de un archivo también tienes **Renombrar o mover** y **Eliminar**. Cada acción es un cambio más en el tronco.

## Dejar un archivo como estaba

En la **Historia** de un archivo, pulsa **Restaurar** en la versión que quieres recuperar. También sirve **Restaurar esta versión** al ver el archivo en un `@N` antiguo. Vale para un archivo que ya borraste.

Se abre el editor con esa versión puesta y las diferencias con la de ahora. Nada cambia hasta que pulsas guardar: entra como un cambio nuevo, o como propuesta si no escribes en el tronco. La historia no se reescribe.

Solo archivos de texto de hasta 1 MiB, uno cada vez. Para deshacer un cambio entero, usa **Revertir** en la página del cambio.

## Comparar dos versiones de un archivo

En la **Historia** del archivo, marca **desde** en una versión y **hasta** en otra, y pulsa **Comparar las elegidas**. Si las dos están en páginas distintas de la historia, escribe sus números al pie de la página del archivo.

## Ver el diff en dos columnas

Donde hay un diff (un cambio, la pestaña **Archivos** de una propuesta y las comparaciones), la barra del archivo ofrece **Unificado** y **Dos columnas**. También se cambia con la tecla `d`, y el navegador recuerda lo que elegiste.

En dos columnas, a la izquierda está como era y a la derecha como queda. Las líneas quitadas y añadidas de un mismo bloque van una frente a otra; donde a un lado no le corresponde ninguna queda un hueco, y las líneas sin cambios salen en los dos lados con su número. Comentas lo quitado en la columna izquierda y lo añadido o sin cambios en la derecha, y cada hilo queda bajo su columna. Si una línea no cabe, desplaza en horizontal: las dos columnas se mueven a la vez.

Un archivo nuevo o eliminado se ve unificado, porque una de las dos columnas iría vacía. En una ventana de menos de 900 píxeles de ancho se ve unificado y no sale el conmutador; tu elección se conserva para cuando vuelvas a una ancha.

## Ocultar los cambios de espacios

Cuando un cambio vuelve a sangrar un bloque, marca **Ocultar espacios** en la barra del archivo: las líneas que solo cambiaron en espacios o sangría se ven como sin cambios, y encima se dice cuántas son. El navegador recuerda la elección.

Solo cambia lo que ves. Los contadores, lo que se une y lo que se descarga siguen siendo el cambio entero. En lenguajes donde la sangría tiene efecto, como Python o YAML, desmárcala antes de dar el cambio por revisado.

## Enlazar una línea

Pulsa el número de una línea del diff y la dirección de la barra pasa a apuntar a ella: quien la abra llega a ese archivo, con la línea elegida. Para un tramo, elige varias (arrastrando o con `Mayús` y las flechas) y pulsa **Copiar enlace** en la barra del archivo, o la tecla `y`. En dos columnas, la columna que pulses dice si es la línea de antes o la de después. En el teléfono, tocar el número abre quién escribió la línea; el botón **Copiar enlace** queda en la barra.

El enlace de un cambio `@N` señala siempre lo mismo. En una propuesta, si suben otra versión, los números pueden haberse movido.

## Comentar una línea o varias

En el diff de un cambio o de una propuesta, para comentar una línea pulsa el botón que sale al pasar sobre ella, o elígela con las flechas y pulsa `c` o `Intro`.

Para comentar varias líneas seguidas:

- **Con el ratón:** arrastra por los números. O pulsa el número de la primera y haz `Mayús` + clic en la última.
- **Con el teclado:** ponte en la primera con las flechas, elige con `Mayús` + flecha arriba o abajo y pulsa `c` o `Intro`. `Esc` suelta lo elegido.
- **En el teléfono** no se arrastra: abre el comentario en la última línea y escribe en **Desde la línea** el número de la primera.

El comentario se escribe bajo la última línea, el hilo dice «Líneas 10–14» y esas líneas quedan marcadas con una barra. Un rango es de un solo archivo, un solo bloque del diff y un solo lado (antes o después del cambio), de 200 líneas como máximo.

**Sugerir un cambio** sobre un rango sustituye el rango entero. Al aplicarlo, esas líneas tienen que seguir iguales y seguidas: si alguna cambió, la sugerencia caducó, se te dice y no se toca nada.

**Aplicar varias de una vez:** junto a «Aplicar sugerencia» está **Aplicar varias**. Abre la lista de las sugerencias sin resolver; marca las que quieras y entran juntas en una sola versión de la propuesta o un solo cambio del tronco, hasta 30. Si una ya no vale o dos cambian las mismas líneas, no se aplica ninguna. Si las escribieron varias personas, el cambio del tronco consta a nombre de quien las aplica y su motivo las nombra: ninguna puede aprobarlo.

En **Archivos**, de un cambio o de una propuesta, **Empezar revisión** (en vez de Comentar) deja el comentario pendiente: solo lo ves tú. Cuando termines, **Enviar revisión** los publica todos juntos con un solo aviso, o **Descartar** los borra.

## Citar, enlazar y abrir un issue desde un comentario

El menú **⋯** de un comentario o de una descripción (en issues, cambios, propuestas y discusiones) tiene:

- **Copiar enlace**: lleva justo a ese texto.
- **Citar en la respuesta**: pone en tu cuadro lo que tengas seleccionado o, sin selección, el texto entero. Con texto seleccionado vale también la tecla `r`. Lo que solo va citado no vuelve a avisar a quien se menciona ahí.
- **Abrir un issue con la cita**: empieza un issue con ese texto y el enlace al original.

## Escribir un comentario

Como en GitHub: `⌘B`/`Ctrl+B` negrita, `I` cursiva, `E` código y `K` enlace sobre lo seleccionado. Pegar una dirección encima de un texto seleccionado lo enlaza, e `Intro` continúa una lista, una tarea o una cita. **Vista previa** enseña cómo quedará antes de enviarlo.

## Buscar propuestas

En la lista de **Propuestas**, la caja de búsqueda admite filtros además de texto: `is:abierta`, `is:unida`, `etiqueta:bug`, `-etiqueta:bug` (sin ella), `autor:ana`, `revisor:ana` (se le pidió y aún no ha comentado), `comenta:ana` y `participa:ana` (la subió, se le pidió revisar, comentó o la mencionaron). `is:esperando` deja las que se unirán solas cuando pasen. `yo` es quien mira, y la vista **Me piden revisión** es `revisor:yo`. También valen los nombres en inglés: `-label:`, `review-requested:`, `commenter:` e `involves:`.

## Descargar una propuesta

Si una versión nueva quita la línea que alguien comentó, su hilo no se pierde: sale plegado sobre el diff del archivo como «de una versión anterior», con el código que comentaba, y se puede responder y resolver.

En la pestaña **Archivos** de una propuesta, sobre el diff, puedes bajarla como `.patch` o como `.diff`. También vale añadir esa terminación a la dirección de la propuesta, por ejemplo `/equipo/proyecto/propuestas/12.patch`. La descarga quien puede ver la propuesta, y siempre es la versión actual.

El `.diff` trae solo los cambios: `git apply propuesta.diff` los pone en tu carpeta. El `.patch` lleva además el título y el nombre de quien propone, para `git am propuesta.patch`. La dirección de correo que aparece es inventada.

De un archivo binario, o de uno demasiado grande para compararlo línea a línea, solo se dice que cambió: `git apply` rechaza entonces el parche entero en lugar de aplicar una parte. Si se borró la copia de los archivos para liberar espacio, la propuesta ya no se puede descargar.

## Comparar una imagen

En la pestaña **Archivos** de un cambio, y en **Comparar**, una imagen (png, jpg, gif, webp, avif, bmp, ico o svg) se ve como imagen: antes y después, con sus medidas y su tamaño.

- **Al lado** pone las dos versiones juntas.
- **Superpuestas** las pone una encima de otra; el control pasa de la vieja a la nueva.
- **Cortina** enseña la vieja a la izquierda de una línea y la nueva a la derecha; mueve la línea con el dedo, el ratón o las flechas.

En un SVG, **Código** enseña las líneas que cambiaron, como en cualquier archivo. Una imagen nueva o eliminada se ve sola. No se cargan las de más de 10 MB ni las de más de 40 millones de píxeles: se ofrecen para descargar. En una propuesta todavía no se comparan imágenes.

## Proponer un cambio a otra persona

Si el proyecto no es tuyo, no escribes en su tronco: le propones el cambio.

1. En el proyecto, abre **Propuestas** y pulsa **Nueva propuesta**.
2. Ponle un título y di qué cambia.
3. Escribe hasta tres archivos enteros (de 1 MiB como mucho cada uno), o pega un parche (la salida de `git diff`).
4. Pulsa **Proponer el cambio**.

[![Formulario de una propuesta nueva](/ayuda/img/proponer.jpg)](/ayuda/img/proponer.jpg)

Para un cambio grande, [deriva el proyecto](/ayuda/derivados): trabajas en tu copia y propones desde ella.

## Pedir revisión a un equipo

En **Revisores**, además de un usuario puedes escribir `organización/equipo`. La petición llega a cada persona del equipo (y de sus subequipos) que pueda unir en el proyecto, como si las nombraras una a una, hasta completar el máximo de peticiones de la propuesta. Cada quien la atiende o se quita por su cuenta. A los agentes del equipo no se les pide: se les nombra uno a uno. Solo puede nombrar equipos quien es de la organización. Un agente solo retira las peticiones que hizo él o que le hicieron a él, y volver a pedir una ajena no la convierte en suya.

## Ver lo que cambió desde tu revisión

Si comentaste una línea de una propuesta y después subieron otra versión, al entrar verás **Cambió desde tu revisión (versión 2)**, con el número de la versión que comentaste. Pulsa **Ver solo lo que cambió** para leer la diferencia entre aquella versión y la actual. La lista de propuestas también lo marca.

Si no comentaste ninguna línea pero sí miraste **Archivos**, el aviso dice **Cambió desde la versión que viste**. Eso solo se recuerda en ese navegador, 30 días, y no sale en la lista.

- En la comparación no se comenta. Para comentar, pulsa **Ver la propuesta entera**.
- Mirar la comparación no cuenta como haber visto la versión nueva: para unir hay que abrir la propuesta entera.
- Si las dos versiones parten de puntos distintos del tronco, los archivos que el tronco también cambió llevan un aviso: ahí salen mezclados cambios de otras personas.
- Si quien subió la versión anterior borró su copia para liberar espacio, no se puede comparar y la página lo dice.

## Unir una propuesta

Quien puede escribir en el proyecto (contribuidor o más; un lector no) abre la propuesta y mira **Archivos**, donde puede comentar por línea. Después pulsa **Unir al tronco**. El botón está apagado mientras no hayas visto los cambios de la última versión o si la propuesta es un borrador. El cambio queda a nombre de quien lo propuso. Si toca una zona protegida, espera la aprobación de quien corresponda.

[![Propuesta abierta, lista para unir](/ayuda/img/propuesta.jpg)](/ayuda/img/propuesta.jpg)

### Unir cuando pase

Si la propuesta todavía se está probando, pulsa **Unir cuando pase** y no tienes que volver: se une sola, igual que si pulsaras tú, cuando la verificación previa de esa versión quede en verde. El botón solo sale donde las pruebas corren antes de unir.

En la lista de **Propuestas**, cada abierta que no es borrador dice además cómo van sus comprobaciones: **Choca con el tronco**, **Pruebas fallan**, **Pruebas pendientes** o **Pruebas en verde**. Es lo último que se comprobó; al pulsar la marca se ve el detalle al día. La página **Propuestas** de todos tus proyectos las enseña igual.

En las listas de propuestas, las que esperan llevan la marca **Unir cuando pase**, y **Para mirar** reúne las que dejaste pedidas tú o un agente tuyo en el apartado «Se unirán solas» (se ve sin filtro de tipo). En el programa de terminal, `propuesta lista` y `pendientes` dicen cuáles se unen solas. Se desactiva sola, con un aviso a quien la pidió y a quien propuso, si suben otra versión, pasa a borrador, se cierra, las pruebas fallan, hay un choque, cambia el título o pierdes el permiso para unir. La cancelas con **Cancelar la unión automática**; también pueden hacerlo quien propuso y quien puede unir. Si la pides con un token, al revocarlo o vencer ya no se une.

Si el proyecto exige **conversaciones resueltas** (en la lista de Propuestas, «Antes de unir»), una propuesta con hilos abiertos en el diff no se une hasta que se resuelvan. Encenderlo o apagarlo queda en la auditoría.

Un agente solo resuelve o reabre los hilos que abrió él. En los demás puede contestar «hecho en @N», y los cierra quien los abrió o quien revisa.

## Deshacer un cambio

Un cambio no se borra: se revierte, y queda otro cambio que lo deshace.

El botón **Revertir** solo sale a quien puede escribir en el proyecto (contribuidor o más), en el tronco principal y con el proyecto sin archivar. El primer cambio (`@1`) no se revierte.

1. En **Tronco**, abre el cambio que quieres deshacer. Si entró con una propuesta, también puedes partir de ella: la propuesta unida tiene su botón **Revertir**.
2. Pulsa **Revertir**. Antes de hacer nada, la página te enseña qué archivos van a volver a como estaban.
3. Escribe el motivo y pulsa **Revertir**.

Si un cambio posterior tocó las mismas líneas, la página señala los choques archivo por archivo.

## Llevar un cambio a una versión

Un arreglo que entró en `principal` se puede llevar al tronco de una versión sin arrastrar lo demás. Es lo mismo que `jig graft`.

El botón **Llevar a una versión** sale a quien tiene permiso de land, en los cambios posteriores a `@1`, cuando el proyecto tiene otro tronco o alguna versión publicada.

1. Abre el cambio en **Tronco** y pulsa **Llevar a una versión**.
2. Elige el tronco con **Comprobar**. La lista dice qué versiones salen de cada uno y en cuáles ya está el cambio.
3. Si entra sin chocar, escribe por qué se lleva y pulsa **Llevar a …**.

El cambio queda con el número que le toque en ese tronco, y su página dice **También en**. Llevarlo dos veces no lo aplica otra vez.

- **Si choca**, desde la web no entra nada. La página lista los archivos y las órdenes para resolverlo en tu máquina: `jig start "tarea" --trunk v1`, `jig graft principal@N "motivo"`, `jig resolve` y `jig land`.
- **Si toca una zona protegida**, queda esperando una aprobación en ese tronco. Aparece en **Aprobaciones** con el nombre del tronco y la decide una persona con permiso que no haya puesto nada en el cambio, ni al escribirlo ni al llevarlo.
- **Si la versión no tiene tronco**, créalo en [Troncos](/ayuda/versiones) a partir del `@N` en que se cortó.

## Seguir el tronco con un lector de feeds

`/organización/proyecto/tronco.atom` trae los últimos 30 cambios de principal, con su motivo y su autor. Con `?agente=nombre`, solo los de ese agente. Con `?ruta=carpeta` (o un archivo), solo los que la tocaron: así un lector de feeds te avisa de lo que entra en tu módulo; el botón **Seguir con un lector** está en la historia de cada carpeta y archivo. En un proyecto privado el lector manda un token con permiso de lectura en `Authorization: Bearer`.

## Que te avise cuando cambie una carpeta o un archivo

En la historia de una carpeta o de un archivo, **Avisarme si cambia**. Cuando entra en el tronco un cambio que lo toca, te llega a «Para mirar», y a tu correo según tus ajustes; los cambios que haces tú no avisan. La lista de lo que sigues en un proyecto, y añadir una ruta a mano, está en `/organización/proyecto/avisos-de-ruta`.

El aviso llega cuando jighub lee el cambio, normalmente en un par de minutos. Renombrar o borrar lo que sigues también avisa; el nombre nuevo no se sigue solo. Hasta 20 rutas por proyecto y 200 en total. Solo el tronco principal. Por la API: `GET` y `PUT …/path-watch`.
