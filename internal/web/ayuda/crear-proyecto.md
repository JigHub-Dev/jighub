---
titulo: Crear o traer un proyecto
resumen: Empieza uno vacío o impórtalo desde GitHub con su historia.
grupo: Empezar
orden: 2
---

Un proyecto vive en una organización, y para crearlo o importarlo tienes que ser mantenedor de ella. Quien lo crea queda como su dueño.

## Uno nuevo

1. Abre [Nuevo proyecto](/nuevo).
2. Si sale marcada **Voy a subir un repositorio que ya tengo**, desmárcala: es para traer código. Elige la organización y escribe un nombre.
3. Deja **Privado** si no quieres que lo lea nadie más.
4. Pulsa **Crear proyecto**.

[![Formulario de proyecto nuevo](/ayuda/img/nuevo-proyecto.jpg)](/ayuda/img/nuevo-proyecto.jpg)

## Con qué empiezan los de tu organización

Quien administra la organización elige en **Organización, Proyectos nuevos** tres cosas para los proyectos que se creen desde entonces:

- **La visibilidad por omisión.** Es la que sale marcada y la que vale si no se dice otra. Nunca abre algo más que su origen: desde una plantilla o al traer una cuenta, como mucho la del origen; al importar o migrar se sigue proponiendo **Privado**.
- **Las etiquetas de issue.** Una por línea (nombre, color, descripción). Sustituyen a las de fábrica en los proyectos nuevos. Si una plantilla o una migración trae una con el mismo nombre, gana la suya.
- **Las secciones apagadas** (issues, wiki, discusiones). Los proyectos nacen sin ellas y quien administra cada uno puede encenderlas en **Ajustes, Secciones**. Una plantilla puede apagar más, nunca encender. Si una migración a un proyecto nuevo trae contenido para una de ellas, en ese proyecto se deja encendida y la migración lo dice.

Los proyectos que ya existen no cambian.

## Si borras el proyecto en jig

Cada proyecto de jighub va unido a un proyecto concreto de jig, no a su nombre. Sus issues, sus revisiones y sus `@N` hablan del código de ese.

Un ejemplo: tienes «tienda», la borras en jig y creas otra «tienda». Se llama igual, pero es otro proyecto, con otra historia. Para no mezclarlas, jighub:

- deja el proyecto en privado, a la vista solo de sus dueños;
- deja de escribir en jig y pausa el espejo;
- avisa a la administración de la instalación.

No borra nada. Lo que sigue depende de lo que quieras:

- **Trabajar con la «tienda» nueva:** crea un proyecto nuevo en jighub.
- **Volver a la original,** si la recuperas en jig, por ejemplo desde un respaldo: jighub la reconoce sola. El espejo lo reanudas tú.
- **Guardar solo las conversaciones de la original:** desliga el proyecto de jig. Conserva sus issues y sus accesos, y únicamente se puede volver a enlazar con la original.

## Traerlo de GitHub

1. Abre [Importar desde git](/importar).
2. Pega la dirección `https` del repositorio.
3. Si es privado, añade un token de GitHub con permiso de lectura. Se borra al terminar la importación. Con un token, jighub lo entrega solo a la dirección exacta que escribiste y no sigue redirecciones: si el repositorio cambió de sitio, te dice la dirección nueva para que la pongas tú.
4. Pulsa **Importar** y espera a que la página diga que terminó.

Con **Toda la historia** marcada llega un `@N` por commit de la rama, con su autor y su mensaje; cada fusión entra como un solo cambio. Se trae una sola rama (la principal, salvo que escribas otra en **Rama**). Sirve igual para GitLab u otro servidor git, por `https` o por `ssh`.

[![Formulario para importar desde git](/ayuda/img/importar.jpg)](/ayuda/img/importar.jpg)

Para traer además issues, etiquetas y versiones, usa **Migra desde GitHub** en esa misma página. Más en [De GitHub a jighub](/ayuda/de-github-a-jighub).

Para traer de una vez **todos los repositorios de una cuenta u organización** de GitHub, GitLab, Gitea, Forgejo o Bitbucket Cloud (un workspace), usa [Traer una cuenta](/traer). Elige el origen, escribe la cuenta, organización o grupo y la organización de destino. Sin token solo salen los públicos; con un token de lectura salen también los privados. Marca los repositorios (se listan hasta 500), qué traer de cada uno (entre ello los issues, las versiones, la wiki y, de GitHub, las discusiones, que piden token) y lo más visible que puede quedar: ninguno queda más visible que en el origen. Antes de empezar se te dice cuánto ocupa. Entran uno detrás de otro y cada uno tiene su estado. Si uno falla, los demás siguen; puedes cancelar lo que falte, y reanudar después los fallidos o cancelados dando otra vez el token. Para traer un solo repositorio de Gitea, Forgejo o Codeberg con sus issues y versiones está [Migrar desde Gitea o Forgejo](/migrar/gitea); con Gitea y Forgejo se escribe siempre la dirección de la instalación (solo `https`; si está bajo una subruta, con ella: `https://empresa.com/gitea`). Con sus versiones de GitHub, GitLab, Gitea y Forgejo llegan los archivos adjuntos (de GitLab, los subidos al propio proyecto; los demás enlaces quedan en las notas de la versión), que cuentan en tu espacio (hasta 256 MiB por archivo y 1 GiB por versión); lo que no entra queda dicho en las notas de la migración, y repetirla hacia el mismo proyecto trae lo que falte. Para un solo repositorio de Bitbucket Cloud está [Migrar desde Bitbucket](/migrar/bitbucket). De Bitbucket se traen el código y los pull requests cerrados: no tiene etiquetas ni versiones, y Atlassian retiró sus issues y sus wikis en agosto de 2026. Usa un API token de Atlassian o un token de acceso de solo lectura de repositorios y pull requests (las app passwords ya no sirven).

## Copiar ajustes a otros proyectos

Después de traer varios proyectos, se pueden poner todos como uno. En la lista de proyectos de la organización, **Copiar los ajustes de un proyecto a otros**:

1. Elige el proyecto de origen.
2. Marca qué copiar: etiquetas de issue, secciones encendidas y apagadas, referencias automáticas y valores de propiedades.
3. Marca los proyectos de destino (hasta 30 a la vez) y pulsa **Ver qué cambia**.
4. Revisa la lista y pulsa **Aplicar**. Si se va a encender una sección que un destino tenía apagada, se avisa aparte y el botón lo dice.

No se quita nada del destino: se añade lo que falta y se pone como en el origen lo que se llama igual (color de una etiqueta, dirección de una referencia, valor de una propiedad). Las secciones quedan como en el origen; apagar una no borra lo escrito. No se copian secretos, tokens, webhooks, miembros, permisos, visibilidad ni zonas protegidas.

Hace falta administrar cada proyecto de destino y poder leer el de origen (administrarlo, para copiar sus referencias). Un proyecto archivado no se cambia. Si uno falla, los demás siguen.

## Subir archivos desde tu ordenador

En un proyecto ya creado, abre **Código** y pulsa **Subir archivos**. Elige los archivos, revisa la lista y guárdalos: entran juntos como un solo cambio.

No se suben `jig.toml` (el archivo que dice qué órdenes prueban el proyecto), las carpetas que se vuelven a generar (`node_modules`, `target`, `dist`, `.venv`), las de git y jig, ni la basura que deja el sistema. Caben hasta 1000 archivos por vez.
