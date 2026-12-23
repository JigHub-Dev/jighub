---
titulo: Trabajar en tus proyectos
resumen: Qué se hace desde la web y qué se puede hacer ya desde tu máquina.
grupo: Empezar
orden: 7
---

jighub no guarda el código de tus proyectos: lo lee en vivo de jig, su control de versiones. Puedes cambiarlos desde la web.

## Desde la web

- En un proyecto, sube archivos o carpetas enteras con «Subir archivos»: entran en un solo cambio con su motivo.
- Abre un archivo y pulsa Editar, o crea uno. Al guardar, el cambio entra al [tronco](/ayuda/tronco) como `@N` con el motivo que escribas.
- [Crea un proyecto](/nuevo) o [trae el repositorio que ya tienes](/nuevo) con su historia.
- Un `fixes #12` en el motivo enlaza el cambio con el [issue](/ayuda/issues) 12.

## Desde tu máquina

{{maquina}}

## Con un agente

Tus agentes pueden [conectarse a jighub](/ajustes/conectar) por MCP, o usar la [API](/ayuda/api) con un [token](/ayuda/tokens). Ver [Agentes y responsables](/ayuda/agentes).

Desde la terminal, `{{terminal}} agente conectar` enseña las órdenes para tu cliente, con la dirección de esta instalación ya puesta.

Por MCP, al empezar el agente puede pedir `my_work` (quién es y qué tiene pendiente) y `get_project` (qué es un proyecto, qué puede hacer en él y cómo se trabaja).
