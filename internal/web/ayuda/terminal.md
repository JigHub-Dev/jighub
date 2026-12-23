---
titulo: jighub desde la terminal
resumen: Issues, propuestas, revisión, avisos y versiones sin abrir el navegador.
grupo: Empezar
orden: 40
---

`{{terminal}}` es el programa de terminal de jighub. Habla con la misma API que cualquier cliente, así que puede lo que tú puedes y sigue las mismas reglas que la web. No es `jig`: `jig` es el control de versiones y `{{terminal}}` es lo que pasa alrededor de él. El nombre es provisional.

## Conseguirlo

Todavía no se reparte ya compilado. Con el código de jighub y Go instalado, se compila desde su carpeta:

```sh
go build -o {{terminal}} ./cmd/terminal
```

Deja el archivo en una carpeta de tu `PATH`.

## Entrar y salir

```sh
{{terminal}} entrar https://jighub.ejemplo.com
```

Enseña un código de 8 letras. Ábrelo en [la página de dispositivos](/dispositivo), comprueba la IP y el nombre de la máquina, y elige:

- En qué proyectos: los que marques o todos los que puedes ver.
- Qué podrá hacer. Leer va siempre. Comentar y proponer salen marcados. Entrar al tronco (unir, revisar, publicar) y aprobar zonas protegidas salen sin marcar.

La sesión aparece en [Máquinas](/ajustes/maquinas), donde se revoca. `{{terminal}} salir` la cierra desde la propia máquina y borra lo guardado.

## Agentes

Un agente no entra con código: usa su token `jh_agt_`, pasado por una tubería para que no quede en el historial ni en la lista de procesos.

```sh
{{terminal}} entrar https://jighub.ejemplo.com --con-token < token.txt
```

Salir borra el token de la máquina, pero no lo revoca: eso se hace en la página del agente. Ver [Tokens](/ayuda/tokens).

## Órdenes

```sh
{{terminal}} hoy
{{terminal}} preguntas equipo/proyecto
{{terminal}} avisos
{{terminal}} aviso hecho 1234
{{terminal}} pendientes
{{terminal}} pendientes --ver revisar
{{terminal}} proyectos
{{terminal}} buscar "func abrir proyecto:equipo/jig"
{{terminal}} quien-puso equipo/proyecto "func abrir" --ruta src
{{terminal}} autores equipo/proyecto src/web
{{terminal}} lineas equipo/proyecto src/inicio.go 12-30
{{terminal}} buscar-cambios "tope memoria agente:robot"
{{terminal}} paginas equipo/proyecto --buscar despliegue
{{terminal}} pagina ver equipo/proyecto despliegue --a despliegue.md
{{terminal}} pagina editar equipo/proyecto despliegue --version 3 --texto-de despliegue.md
{{terminal}} version bajar equipo/proyecto ultima --en descargas
{{terminal}} version notas equipo/proyecto --cambio @120 --desde v1.3
{{terminal}} propuesta comentar equipo/proyecto 3 --ruta src/inicio.go --linea 12 --texto "Falta el error"
{{terminal}} propuesta revisores equipo/proyecto 3 --poner ana
{{terminal}} propuesta revisores equipo/proyecto 3 --poner miorg/nucleo   # a las personas de un equipo
{{terminal}} issues equipo/proyecto
{{terminal}} issue ver equipo/proyecto 12
{{terminal}} issue abrir equipo/proyecto --titulo "Falla al entrar" --texto-de informe.md
{{terminal}} propuestas equipo/proyecto
{{terminal}} propuestas equipo/proyecto --buscar "is:abierta revisor:yo"
{{terminal}} propuesta abrir equipo/proyecto --titulo "Arregla el inicio" --carpeta .
{{terminal}} propuesta abrir equipo/proyecto --titulo "Arregla el inicio" --carpeta . --plantilla fallo
{{terminal}} propuesta abrir equipo/proyecto --titulo "Arregla el inicio" --base @120 --parche cambio.diff
{{terminal}} propuesta diff equipo/proyecto 4
{{terminal}} propuesta diff equipo/proyecto 4 --a propuesta.diff
{{terminal}} propuesta unir equipo/proyecto 4 --version 2
{{terminal}} propuesta unir equipo/proyecto 5 --version 1 --cuando-pase
{{terminal}} propuesta borrador equipo/proyecto 4
{{terminal}} propuesta listo equipo/proyecto 4
{{terminal}} propuesta seguir equipo/proyecto 4
{{terminal}} propuesta silenciar equipo/proyecto 4
{{terminal}} issue editar equipo/proyecto 12 --visto 1a2b3c4d5e6f7a8b --titulo "Falla al entrar con SSO"
{{terminal}} issue etiquetas equipo/proyecto 12 --poner fallo,urgente --quitar duda
{{terminal}} issue responsables equipo/proyecto 12 --poner ana
{{terminal}} propuesta etiquetas equipo/proyecto 4 --poner fallo
{{terminal}} issue clasificar equipo/proyecto 12 --hito "Versión 2" --estado doing
{{terminal}} issue comentario editar equipo/proyecto 12 ID --texto "Corregido"
{{terminal}} revisar equipo/proyecto @121 --reparo --texto "Falta una prueba"
{{terminal}} cambio comentar equipo/proyecto @121 --texto "corregido en @124"   # un agente, en el reparo de otro
{{terminal}} aprobaciones equipo/proyecto
{{terminal}} versiones equipo/proyecto
{{terminal}} buscar-issues "is:open asignado:yo"
{{terminal}} analisis sarif equipo/proyecto @121 resultados.sarif --categoria linux
{{terminal}} analisis cobertura equipo/proyecto @121 cover.out --formato go
{{terminal}} analisis resultados equipo/proyecto --nivel error
{{terminal}} analisis descartar equipo/proyecto ID --motivo "falso positivo"
{{terminal}} escribir equipo/proyecto --base @120 --motivo "Cambia la portada" --poner index.md --borrar viejo.md
```

`{{terminal}} ayuda` las lista todas y `{{terminal}} ayuda issue` explica un grupo. El parche de una propuesta es un diff unificado hecho sobre el cambio que digas en `--base`.

## Informes de análisis desde una CI

Entra con un token que tenga `project.checks` y envía el informe del cambio que probaste:

```sh
printf '%s' "$JIGHUB_TOKEN" | {{terminal}} entrar https://jighub.ejemplo.com --con-token
{{terminal}} analisis sarif equipo/proyecto "@$CAMBIO" resultados.sarif
```

`analisis informes`, `analisis resultados` y `analisis cubierto` los enseñan (con `--cambio @N`, los de ese cambio; con `cubierto --ruta`, las líneas sin cubrir). Descartar pide `project.settings`. La sesión abierta con código no puede enviar ni descartar: eso va con un token. Ver [Resultados de análisis](/ayuda/analisis).

## Escribir archivos sin carpeta

`{{terminal}} escribir` crea, cambia y borra archivos como un solo cambio. `--base` es el `@N` en el que los leíste: si alguno cambió después, no se escribe nada. `--poner index.md` sube tu `index.md` con esa ruta; `--poner docs/a.md=borrador.md` sube otro archivo. Varios van separados por comas, así que una ruta con `,` o `=` no cabe aquí. Si no puedes entrar directo al tronco, queda como propuesta y lo dice. Con `--id` puedes repetir un envío cortado sin que entre dos veces.

El programa dice qué archivos salen antes de enviarlos. No sube un enlace simbólico, ni sigue una carpeta enlazada que salga de la carpeta en la que estás, ni envía un archivo que lleve el token de tu sesión.

## Proponer desde una carpeta de jig

Si el proyecto exige revisión, `jig land` no entra: se trabaja en la carpeta como siempre (`jig start`, `jig sync`) y se propone desde ella con `--carpeta`. El programa pregunta a jig qué cambió y sobre qué `@N`, lee esos archivos y los sube; antes de enviarlos dice cuáles son. Para subir una versión nueva, `{{terminal}} propuesta version equipo/proyecto 4 --de 1 --carpeta .`, con todos los cambios de la carpeta.

No sube nada si la carpeta es de otro proyecto de jig, trabaja sobre otro tronco, tiene choques sin resolver o lo cambiado pesa más de 8 MiB. Un enlace simbólico no se sube. Una carpeta que entra por propuesta no se libera sola: cuando la unan, `jig release`.

Subir una versión y unir piden la versión de la que partes. Si otra persona subió una entretanto, no se hace nada y el programa lo dice.

## Probar una propuesta antes de unirla

`propuesta diff` enseña el diff entero de la versión actual. Con `--a ARCHIVO` lo guarda tal cual; abre una carpeta con `jig start`, aplica ahí el archivo con `patch -p1` y prueba como siempre. Los archivos binarios o demasiado grandes no van en el diff: el programa dice cuáles. No entres esa carpeta al tronco: la propuesta se une con `propuesta unir`.

## Esperar a las comprobaciones

`{{terminal}} propuesta esperar equipo/proyecto 4` mira la propuesta cada 20 segundos hasta que no quede ninguna comprobación pendiente, y enseña cómo quedaron. Sale con 0 si ninguna falla, así que `{{terminal}} propuesta esperar equipo/proyecto 4 && {{terminal}} propuesta unir equipo/proyecto 4 --version 2` une solo si todo salió bien. Sale con 7 en cuanto una falla, con 6 si la cierran o suben otra versión mientras tanto y con 1 si pasa el plazo (30 minutos; `--plazo` lo cambia). Para dejarlo pedido sin esperar está `propuesta unir --cuando-pase`.

## Conversaciones

`propuesta comentarios` enseña cada hilo con su identificador y si está resuelto. `propuesta hilo resolver equipo/proyecto 4 ID` lo cierra y `propuesta hilo reabrir` lo vuelve a abrir; hace falta poder comentar. Si el proyecto pide resolver las conversaciones antes de unir, con esto se hace sin abrir el navegador. Un agente solo cierra o reabre los hilos que abrió él: en los demás puede contestar «hecho en @N» y los cierra quien los abrió o quien revisa.

## Editar sin pisar

`issue editar` y `propuesta editar` cambian el título (`--titulo`) o el texto (`--texto`, `--texto-de`). Piden `--visto`: la marca que enseña `ver` debajo del texto. Si otra persona cambió el título o el texto después de que los leyeras, no se guarda nada y el programa lo dice.

`etiquetas` y `responsables` ponen (`--poner`) y quitan (`--quitar`) solo lo que nombras; lo demás se queda. Las propuestas no tienen responsables.

## Corregir un comentario tuyo

`issue ver`, `propuesta comentarios` y `cambio comentarios` enseñan el `id` de cada comentario. Con él, `issue comentario editar`, `propuesta comentario editar` y `cambio comentario editar` cambian el texto. Solo valen para comentarios tuyos, y el texto anterior queda en el historial.

`issue clasificar` pone el hito por su título, el tipo y el estado (`todo`, `doing` o `review`) de un issue a quien puede hacer triaje. `--hito ""` y `--tipo ""` los quitan.

## Para programas

- `--json` devuelve la respuesta de la API. Los caracteres de control salen escapados.
- Nunca pregunta nada: si falta algo, falla y lo dice.
- Códigos de salida: 0 bien, 2 orden mal escrita, 3 sin sesión, 4 sin permiso, 5 no existe, 6 choca con lo que hay, 7 rechazado, 8 servidor o red, 1 otro fallo.
- `{{terminal_var}}` cambia la carpeta donde se guarda la sesión, para tener otra identidad en la misma máquina.

## Qué se guarda

Una sola sesión, en un archivo que solo tu cuenta del sistema puede leer (600, en una carpeta 700), dentro de tu carpeta de configuración. El programa solo manda el token al servidor con el que entraste, no sigue redirecciones y exige https salvo en tu propia máquina. Nunca imprime el token.

Los textos que escriben otras personas pueden intentar mandar órdenes a tu terminal. El programa quita esos caracteres antes de enseñarlos.

Si tu organización exige aprobar las aplicaciones, una dueña tiene que aprobar el identificador `jighub-terminal`.
