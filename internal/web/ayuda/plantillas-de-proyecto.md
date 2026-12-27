---
titulo: Plantillas de proyecto
resumen: Empezar un proyecto con los archivos, etiquetas y ajustes de otro.
grupo: Empezar
orden: 3
---

Una **plantilla** es un proyecto marcado para que otros empiecen a partir de él: con su estructura, su `jig.toml` y sus etiquetas, sin su historia.

## Marcar un proyecto

Quien lo mantiene entra en **Ajustes > Espacio y borrado > Archivar, traspasar o borrar** y pulsa **Usar como plantilla**. La marca no da acceso a nadie. Una plantilla pública la usa cualquiera; una que no es pública, solo quien ya puede escribir en ella, igual que para derivar.

## Crear a partir de una

1. Abre [Nuevo proyecto desde una plantilla](/nuevo/plantilla).
2. Elige la plantilla y la organización, y escribe un nombre.
3. Pulsa **Crear proyecto**.

Para crear hace falta lo de siempre: ser mantenedor de la organización. El proyecto nuevo cuenta en sus topes, como cualquier otro.

## Qué se copia

- los archivos de la punta del tronco `principal`, con su marca de ejecutable, en un solo `@1`;
- las etiquetas y los temas;
- los ajustes de interacción, propuestas, troncos, claves filtradas y quién edita la wiki;
- qué secciones están apagadas (issues, wiki y discusiones);
- la imagen del proyecto, si subieron una. Es una copia propia, que cuenta en el espacio del proyecto nuevo.

Si la plantilla es de **la misma organización** en la que creas, además:

- los valores de sus propiedades;
- sus referencias automáticas, solo si administras la plantilla.

Un agente copia la imagen solo si su token lleva **Poner la imagen de un proyecto** (`project.image`), trabaja en el proyecto nuevo y quien responde por él puede. Las propiedades y las referencias piden poder ajustar los dos proyectos. Si algo de esto no se puede poner, el proyecto queda creado y se te dice qué falta.

No se copian la historia, los issues, las propuestas, las conversaciones, las páginas de la wiki, las versiones, los miembros ni sus roles, los tokens, los secretos de las tareas, los webhooks, el espejo, las automatizaciones, los issues que se repiten ni los entornos.

Tampoco los archivos `.env`, `.env.*` (salvo los de ejemplo), `.envrc` y `.netrc`: al crear se dice cuáles se dejaron fuera.

## Visibilidad

- El proyecto nuevo **nace como mucho igual de visible que la plantilla**. Después lo decide su dueño.
- Una plantilla que no es pública solo sirve para crear proyectos de **su misma organización**.

## Cuando no deja crear

- **Parece que hay una clave** en un archivo: quítala de la plantilla. Si no es una clave, márcala como falso positivo en las claves filtradas de la plantilla.
- **Hay enlaces simbólicos**: no se pueden copiar.
- **Es demasiado grande**: se copian como mucho 2000 archivos y unos 2,8 MB de contenido.

Si algo falla a mitad, no queda un proyecto a medias: lo que se hubiera escrito en jig se borra.

## Por la API

`GET /api/v1/orgs/{org}/templates`, `POST /api/v1/orgs/{org}/projects/from-template` y, para marcar, `PUT` y `DELETE` en `/api/v1/projects/{org}/{proyecto}/template`. Ver la [API](/ayuda/api).

## Desde la terminal

`jh proyecto plantillas organizacion` las lista y `jh proyecto crear organizacion/nombre --plantilla organizacion/base` crea a partir de una.

## Desde un agente

Con MCP, `list_project_templates` da las que se pueden usar en una organización y `create_project_from_template` crea el proyecto. El token necesita el permiso de crear proyectos.
