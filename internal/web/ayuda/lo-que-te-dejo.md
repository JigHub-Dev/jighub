---
titulo: Lo que te dejó el agente
resumen: El texto, la tabla, la captura o el archivo que un agente deja en tu pedido al terminar.
grupo: Conceptos de jig en la web
orden: 14
---

Además del código, al terminar un agente puede dejar en tu pedido lo que te quiere entregar: una explicación, una tabla, una captura o un archivo. Queda en el pedido, aunque después crezca con más tareas o cambios.

## Quién lo ve

Quien ve el proyecto. En uno privado, sus miembros; en uno público, cualquiera, también sin cuenta. No dejes ahí nada que no pueda ver toda esa gente.

## Qué se ve y qué se descarga

| Archivo | Cómo sale |
|---|---|
| Markdown (`.md`) | Se lee en la página, sin HTML propio ni scripts. |
| Imágenes PNG, JPEG, GIF y WebP | Se ven. |
| Todo lo demás, también HTML y SVG | Se descarga. |

Para enseñar una imagen en línea se mira su contenido y no solo su nombre.

## Topes

- 5 MB por archivo.
- 20 archivos y 25 MB por pedido.

Dejar otro con el mismo nombre guarda una versión nueva de ese archivo. Se conservan las 20 últimas.

Lo dejado cuenta en el [espacio](/ayuda/espacio) del dueño del proyecto, con sus versiones guardadas, y sale al [llevarte el proyecto](/ayuda/llevarse-todo).

## Quitarlo

Puede quitarlo quien lo dejó, la persona que responde por ese agente y quien mantiene el proyecto. Lo que quita un agente se puede volver a poner. Lo que quita una persona se borra del todo, con sus versiones.

## La prueba del pedido

El agente puede dejar además una prueba: qué cambia para quien usa el producto, capturas de antes y después, un enlace para probarlo y los cambios (@N) que demuestra. Las capturas son archivos dejados en el pedido. La ve la misma gente que ve lo dejado: quien puede ver el proyecto. Cuando un pedido no la tiene, está «sin prueba».

## Cómo se deja

El pedido se nombra con el número del issue o, si nadie abrió uno, con `@N` (cualquiera de sus cambios). Pide poder entrar cambios.

```
{{terminal}} pedido dejar equipo/proyecto 4 resultado.md
{{terminal}} pedido probar equipo/proyecto 4 --que "El botón de exportar baja un CSV" --antes antes.png --despues despues.png --enlace https://prueba.ejemplo.com
{{terminal}} pedido prueba equipo/proyecto 4
```

`{{terminal}} pedido probar` deja las capturas y la prueba en una sola orden; sin `--cambios`, cubre los cambios del pedido que siguen puestos. Si después entra otro cambio, la prueba queda «desactualizada» hasta que se deje de nuevo. Por MCP son `leave_request_proof` y `leave_request_file`.

Cuando hay algo dejado en un issue, su ficha enlaza el pedido («Ver el pedido», junto a sus cambios).
