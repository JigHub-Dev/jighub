---
titulo: Aviso de la instalación
resumen: El texto corto que quien administra pone arriba de todas las páginas, con inicio y fin.
grupo: Empezar
orden: 21
---

Quien administra la instalación puede poner un aviso arriba de todas las páginas: un mantenimiento, un corte, una novedad. Lo ve cualquiera, también sin entrar, aunque la instalación sea privada.

Puedes cerrarlo con el botón de la derecha. Queda cerrado en ese navegador; si se publica otro, o el mismo de nuevo, vuelve a salir.

## Si administras la instalación

En **Administración, Aviso** escribes el texto, cuándo termina y, si quieres, cuándo empieza y de qué incidente habla. Las horas son UTC.

- Hay un aviso como mucho: publicar otro lo sustituye.
- El texto es plano, en una línea y de 300 caracteres como mucho.
- El incidente solo añade un enlace a la [página de estado](/ayuda/estado-del-servicio), y solo mientras esa página esté publicada.
- Cada cambio queda en la auditoría.

- Desde la terminal: `jh instalacion aviso` lo enseña, `jh instalacion aviso --texto "El viernes habrá obras" --horas 48` lo
  publica (24 horas si no dices cuántas; con `--desde` y `--hasta` lo programas) y `jh instalacion aviso --quitar` lo retira.
- Para agentes: las herramientas MCP `instance_announcement` y `set_instance_announcement`; en la API, `GET`, `PUT` y
  `DELETE /api/v1/instance/announcement`.

Publicar y quitar por la terminal, MCP o la API solo puede la persona que administra la instalación, con un token sin límite
de proyectos ni de organizaciones y con `instance.manage`. Leer el aviso que está a la vista puede cualquiera que haya
entrado.

Con la instalación en solo lectura no se puede cambiar desde la web, la terminal ni la API. Desde el servidor, `jighub admin aviso poner --horas 2 "…"` lo publica desde ese momento (24 horas si no dices cuántas) y `jighub admin aviso quitar` lo retira.

## Mantenimiento (solo lectura)

Para actualizar o restaurar, quien administra puede dejar toda la instalación en solo lectura. Se sigue viendo todo y entrar
funciona, pero nada de lo que escribe se atiende: la web, la API, `jh`, MCP, SCIM y los registros de paquetes contestan con
el aviso que pusiste, y jig no recibe permiso para entrar cambios (los tokens ya emitidos valen como mucho 5 minutos más).
Los trabajos de fondo siguen.

- En el servidor: `jighub admin mantenimiento activar "Volvemos a las 9"`, `jighub admin mantenimiento quitar` y, sin más,
  cómo está.
- Desde la terminal: `jh instalacion mantenimiento`, `jh instalacion mantenimiento activar --aviso "Volvemos a las 9"` y
  `jh instalacion mantenimiento quitar`.
- Para agentes: las herramientas MCP `instance_maintenance` y `set_instance_maintenance`; en la API,
  `GET`, `PUT` y `DELETE /api/v1/instance/maintenance`.

Por la terminal, MCP y la API solo puede la persona que administra la instalación, con un token sin límite de proyectos ni de
organizaciones, con `instance.manage`.
