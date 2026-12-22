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
