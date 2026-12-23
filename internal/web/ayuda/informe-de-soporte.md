---
titulo: Diagnosticar la instalación y pedir ayuda
resumen: El informe de soporte dice qué está mal y cómo arreglarlo, sin secretos ni datos personales.
grupo: Empezar
orden: 23
---

Para quien administra la instalación. Cuando algo no va, este informe junta en un solo texto lo que hace falta para
arreglarlo o para que otra persona te ayude.

## Qué lleva

- La versión de jighub y la máquina (sistema y procesadores).
- Los ajustes. De los que no son números o interruptores solo dice si están puestos.
- Las comprobaciones, cada una `BIEN`, `AVISO` o `MAL` con lo que hay que hacer: ajustes, clave maestra, carpetas, disco,
  respaldos, versión, base de datos y migraciones, clave de firma, trabajos descartados, jigd, correo y dirección pública
  con su certificado.
- El tamaño de la base, cuántas cuentas, organizaciones y proyectos hay, y el estado de las colas.
- Las comprobaciones de salud que se silenciaron o a las que se les cambiaron los avisos, para saber por qué no llegó uno.
- Qué ocupa sitio: cada carpeta de la carpeta de datos, las tablas más grandes de la base y lo que guarda jig sumando
  todos los proyectos. Es lo que hay que mirar cuando el disco se llena.
- Los avisos y errores que el servidor ha escrito en su registro desde que arrancó: el texto de cada mensaje, cuántas veces
  y cuándo fue la última, sin los datos que lo acompañan. No salen en el informe de la terminal, que corre aparte.

No lleva contraseñas, claves ni tokens, direcciones de correo, nombres de personas o proyectos, código ni el texto de los
errores de los trabajos (ese se lee en el servidor con `jighub admin colas`). Sí lleva la dirección de la instalación y la
de los servidores que usa (correo, por ejemplo). Léelo antes de mandarlo.

## Dónde se saca

- En **Administración**, en «Informe de soporte»: verlo o descargarlo.
- En el servidor: `jighub admin diagnostico > diagnostico.txt`. Sirve aunque jighub no arranque.
- Desde la terminal: `jh instalacion soporte > soporte.txt`.
- Para agentes: la herramienta MCP `instance_support_report` o `GET /api/v1/instance/support`.

Fuera del servidor hace falta ser la persona que administra la instalación, con un token sin recortar. Cada vez que se saca
desde la web o la API queda en la auditoría.

## ¿Está todo?

Después de restaurar un respaldo, mudar la instalación o un problema de disco, comprueba que no falte nada: que jig tenga
el repositorio de cada proyecto y que estén los archivos de versiones y paquetes. En **Administración**, «Comprobar que
están los repositorios y los archivos que dice la base»; desde la terminal, `jh instalacion integridad`. Da identificadores,
no nombres. En el servidor, `jighub admin integridad` dice además de qué proyecto o archivo se trata, y con `--sumas`
compara el contenido de cada archivo. No cambia nada.

Una descarga de código de una versión que falte es solo un aviso: se vuelve a preparar desde la versión.

También avisa de lo que sobra: archivos de versiones o paquetes en disco que la base no nombra y proyectos en jig que jighub
no conoce. No se ha perdido nada ni se borra solo. Sin nombres, de un archivo se da el identificador de su proyecto.

Si la instalación es grande y la comprobación no termina a tiempo, arráncala sin esperar con
`jh instalacion integridad --fondo` y mira el resultado después con `jh instalacion integridad --ultima`.

## ¿Sale el correo?

En **Administración**, «Mandarme un correo de prueba» comprueba el servidor de correo y manda un mensaje a la dirección de
tu cuenta, y dice qué falla y cómo arreglarlo. Desde la terminal, `jh instalacion probar-correo`; en el servidor,
`jighub admin comprobar --correo tu@dirección`.

## Trabajos que se rindieron

Un correo, un webhook u otro trabajo de fondo que agota sus intentos queda descartado. En **Administración**, «Trabajos de
fondo» los cuenta y «Reintentar los trabajos descartados» los vuelve a poner en la cola; hazlo cuando la causa esté
arreglada. Desde la terminal, `jh instalacion trabajos` y `jh instalacion reintentar-trabajos [--tipo T]`. El error de cada
uno se lee en el servidor con `jighub admin colas`.

## Quién puede entrar

Para una revisión de accesos, la pestaña **Accesos** de Administración enseña con qué entra cada cuenta y filtra por segundo paso o días sin actividad. En **Administración**, Cuentas, «Lista de accesos (CSV)»: cada cuenta, si administra, su
segundo paso, sesiones, tokens y última actividad, sin correos ni nombres completos. Admite `?sin-segundo-paso=1`,
`?administran=1` y `?sin-actividad=90`. Desde la terminal, `jh instalacion cuentas`; en el servidor,
`jighub admin cuentas`.

## Solo lo que está mal

Para revisar solo lo que está mal desde el servidor, `jighub admin comprobar`; termina con error si algo está `MAL`. Lo que
jighub vigila solo está en [Comprobaciones y avisos de la instalación](/ayuda/avisos-de-la-instalacion).
