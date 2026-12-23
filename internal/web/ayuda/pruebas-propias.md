---
titulo: Pruebas de tu proyecto
resumen: Por qué este servidor no ejecuta las pruebas de tu proyecto.
grupo: Empezar
orden: 5
solo: nube
---

En GitHub, Actions ejecuta las pruebas por ti. Aquí no: este servidor guarda los proyectos y no ejecuta nada de lo que contienen.

## Por qué

Las pruebas de un proyecto son órdenes que alguien escribió en un archivo (`jig.toml`). Este servidor lo comparten proyectos de personas que no se conocen. Si ejecutara esas órdenes, un proyecto podría leer o cambiar el código de los demás.

Así que tus cambios entran al tronco y quedan **sin probar** mientras no los pruebe una máquina tuya, un *runner*.

## Con una máquina tuya

{{runner}}

## Qué ejecuta tu máquina

Solo lo de los proyectos que marques al registrarla o le añadas después desde su ficha. No sale ninguno marcado y ninguno se añade solo: tampoco los que crees más adelante, los que te traspasen ni aquellos a los que te inviten.

En un proyecto que marcaste corre lo que entra en su tronco, lo hayas escrito tú o cualquiera con permiso para entrar cambios ahí. Marca solo proyectos en cuya gente confíes.

Lo que propone alguien sin ese permiso no llega a tu máquina hasta que tú lo apruebas en la propuesta («Aprobar correr las pruebas», o `jh propuesta aprobar-pruebas org/proyecto 7 --version 2`). Nadie más puede aprobarlo por ti, y mientras tanto la propuesta se ve «sin probar». La aprobación vale para esa versión: si suben otra, hay que darla de nuevo y te llega un aviso. Si al proyecto lo prueban máquinas de dos personas, esas propuestas quedan sin probar. Unir una propuesta mete su código en el tronco, y el tronco sí se prueba.

Un proyecto sin ninguna máquina asignada no usa la de nadie: queda «sin probar».
