---
titulo: Borrar un proyecto
resumen: Borrarlo en el momento o programarlo para dentro de 7 días, y cómo cancelarlo.
grupo: Cuentas y permisos
orden: 43
---

Borrar un proyecto lo decide un dueño de la organización, y tiene que ser una persona. Está en **Ajustes > Espacio y borrado > Archivar, traspasar o borrar**, **Borrar**.

## Antes: llevártelo

En **Ajustes > Espacio y borrado > Archivar, traspasar o borrar**, **Exportar el proyecto**, se arma un zip con el proyecto entero. Descárgalo antes de borrar: las exportaciones guardadas se van con el proyecto. Un proyecto archivado, también el que está esperando su borrado, se puede exportar. Los archivos de los paquetes se bajan aparte con `jh paquete bajar org/proyecto`.

## Exigir el margen en una organización

Un dueño puede encenderlo en la organización, **Plan y borrado > Avanzado > Margen al borrar**, «Margen obligatorio al borrar proyectos». Desde entonces sus proyectos no se borran en el momento, solo programados.

## En el momento

Se pierde el código con su historia y todo lo que jighub guarda del proyecto. No se puede deshacer desde jighub.

## Programado, con 7 días para arrepentirse

En **Borrado programado**, escribe el nombre del proyecto. El proyecto queda archivado (solo lectura), la cabecera dice cuándo se borra y los dueños de la organización reciben un correo. Se borra pasados 7 días.

Se cancela así, y el proyecto queda como estaba:

- **En la web:** «Cancelar el borrado» en la misma página. Reabrirlo o traspasarlo también lo cancela.
- **Con jh:** `jh proyecto borrado org/proyecto` dice si hay uno; `jh proyecto cancelar-borrado org/proyecto` lo cancela.
- **API:** `GET` y `DELETE /api/v1/projects/{org}/{project}/deletion`.
- **Agentes:** la herramienta `scheduled_deletion`.

Cancelar pide lo mismo que archivar (`project.archive`). Programar solo se puede en la web.

En la lista de **Proyectos** sale marcado «Se borra el…». Los dueños reciben otro correo cuando se borra (con hasta cuándo hay respaldo) o si al final no se borra. Al vencer el plazo se vuelve a comprobar que quien lo pidió siga pudiendo borrar; si ya no, no se borra. Si el servidor estuvo parado o se restauró un respaldo, el plazo vuelve a empezar.
