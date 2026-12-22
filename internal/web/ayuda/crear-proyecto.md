---
titulo: Crear o traer un proyecto
resumen: Empieza uno vacío o impórtalo desde GitHub con su historia.
grupo: Empezar
orden: 2
---

Un proyecto vive en una organización, y para crearlo o importarlo tienes que ser mantenedor de ella. Quien lo crea queda como su dueño.

## Uno nuevo

1. Abre [Nuevo proyecto](/nuevo).
2. Elige la organización y escribe un nombre.
3. Deja **Privado** si no quieres que lo lea nadie más.
4. Pulsa **Crear proyecto**.

[![Formulario de proyecto nuevo](/ayuda/img/nuevo-proyecto.jpg)](/ayuda/img/nuevo-proyecto.jpg)

## De quién es la historia

Un proyecto de jighub es para siempre de un solo proyecto de jig: su autoría, sus pruebas, sus revisiones, sus issues y sus `@N` hablan de ese. Si en jig se borra y se crea otro con el mismo nombre, el registro queda privado, deja de escribir en jig, pausa su espejo y avisa. Puedes desligarlo, pero solo se vuelve a enlazar si jig tiene otra vez el proyecto original, y el espejo se reanuda a mano. Para trabajar con otro proyecto de jig, crea un proyecto nuevo.

## Traerlo de GitHub

1. Abre [Importar desde git](/importar).
2. Pega la dirección `https` del repositorio.
3. Si es privado, añade un token de GitHub con permiso de lectura. Se borra al terminar la importación.
4. Pulsa **Importar** y espera a que la página diga que terminó.

Con **Toda la historia** marcada llega un `@N` por commit de la rama, con su autor y su mensaje; cada fusión entra como un solo cambio. Se trae una sola rama (la principal, salvo que escribas otra en **Rama**). Sirve igual para GitLab u otro servidor git, por `https` o por `ssh`.

[![Formulario para importar desde git](/ayuda/img/importar.jpg)](/ayuda/img/importar.jpg)

Para traer además issues, etiquetas y versiones, usa **Migra desde GitHub** en esa misma página. Más en [De GitHub a jighub](/ayuda/de-github-a-jighub).

## Subir archivos desde tu ordenador

En un proyecto ya creado, abre **Código** y pulsa **Subir archivos**. Elige los archivos, revisa la lista y guárdalos: entran juntos como un solo cambio.

No se suben `jig.toml` (el archivo que dice qué órdenes prueban el proyecto), las carpetas que se vuelven a generar (`node_modules`, `target`, `dist`, `.venv`), las de git y jig, ni la basura que deja el sistema. Caben hasta 1000 archivos por vez.
