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
- Cada cambio pide confirmar que eres tú y queda en la auditoría.

Con la instalación en solo lectura no se puede cambiar desde la web. Desde el servidor, `jighub admin aviso poner --horas 2 "…"` lo publica desde ese momento (24 horas si no dices cuántas) y `jighub admin aviso quitar` lo retira.
