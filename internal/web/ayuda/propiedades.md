---
titulo: Propiedades de los proyectos
resumen: Datos propios de tu organización, como equipo o criticidad, para clasificar los proyectos y filtrar su lista.
grupo: Cuentas y permisos
orden: 29
---

Una organización puede definir propiedades propias, darles valor en cada proyecto y filtrar por ellas su lista de proyectos.

## Definirlas

Las definen los dueños en la organización, **General > Avanzado > Propiedades**. Cada una es:

- **De texto:** se escribe cualquier valor de una línea, como el nombre del equipo.
- **De lista:** se elige entre los valores que pusiste, como `alta`, `media` y `baja`.

Se admiten 20 propiedades, con nombre de hasta 40 caracteres (sin dos puntos), 50 valores por lista y valores de hasta 100 caracteres.

La clase no se cambia después. Quitar un valor de una lista o borrar una propiedad borra ese dato de los proyectos que lo tenían.

## Valor por omisión y obligatorias

- **Valor por omisión:** con él nacen los proyectos nuevos, se creen como se creen (también desde una plantilla o al
  derivar). No cambia los que ya hay ni los que llegan traspasados. En una lista tiene que ser uno de sus valores.
- **Obligatoria:** al editar un proyecto no se puede dejar vacía. No impide crear proyectos: los que aún no la
  tienen salen en la lista con «Falta:» y el nombre de la propiedad.

## Ponerlas y filtrar

Quien administra un proyecto y es de la organización les da valor en **Ajustes > Quién puede > Avanzado > Propiedades** del proyecto. Un proyecto archivado no se cambia.

En la lista de proyectos de la organización se puede filtrar por una o varias, también por las que no tienen valor («Sin
valor»). Cada cambio queda en la auditoría.

## Quién las ve

Solo quien es de la organización. Quien ve un proyecto porque es público, o porque colabora en él sin ser de la organización, no
las ve. El filtro y sus sugerencias salen únicamente de los proyectos que puedes leer.

Un proyecto que se traspasa a otra organización no se lleva sus valores.

## Por la API

`GET /api/v1/orgs/{org}/properties` las lista; `GET` y `PATCH` en `/api/v1/projects/{org}/{proyecto}/properties` leen y ponen
valores; `GET /api/v1/orgs/{org}/projects?property=equipo:pagos` filtra, y `?property=equipo:` da los que no la tienen. Ver
la [API](/ayuda/api).
