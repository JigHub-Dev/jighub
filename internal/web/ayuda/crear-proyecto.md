---
titulo: Crear o traer un proyecto
resumen: Empieza un proyecto vacío, desde una plantilla o con el repositorio que ya tienes.
grupo: Empezar
orden: 2
---

Un proyecto vive en una organización, y para crearlo tienes que ser mantenedor de ella. Quien lo crea queda como su dueño.

## Uno nuevo

1. Abre [Nuevo proyecto](/nuevo).
2. Si sale marcada **Voy a subir un repositorio que ya tengo**, desmárcala: es para traer código. Elige la organización y escribe un nombre.
3. Deja **Privado** si no quieres que lo lea nadie más.
4. Pulsa **Crear proyecto**.

Sin abrir la web: `jh proyecto crear organizacion/nombre` lo crea vacío; con `--lenguaje go` (o `rust`, `node`, `python`) nace con código mínimo que compila y se prueba, y `--readme` o `--licencia mit` añaden solo eso. Lo mismo hacen `create_project` en MCP y la API (`language`, `readme`, `license`). Un proyecto que nace con archivos no admite que le subas la historia de otro repositorio.

Para trabajar en él, sus órdenes de jig salen en «Primeros pasos» del proyecto, y en la terminal con `jh proyecto primeros-pasos organizacion/nombre`.

## Con qué empiezan los de tu organización

Quien administra la organización elige en sus **Ajustes > General > Avanzado > Proyectos nuevos** tres cosas para los proyectos que se creen desde entonces:

- **La visibilidad por omisión.** Es la que sale marcada y la que vale si no se dice otra. Nunca abre algo más que su origen: desde una plantilla, como mucho la del origen.
- **Las etiquetas de issue.** Una por línea (nombre, color, descripción). Sustituyen a las de fábrica en los proyectos nuevos. Si una plantilla o una migración trae una con el mismo nombre, gana la suya.
- **Las secciones apagadas** (issues, wiki, discusiones). Los proyectos nacen sin ellas y quien administra cada uno puede encenderlas en **Ajustes > General > Avanzado > Secciones**. Una plantilla puede apagar más, nunca encender.

Los proyectos que ya existen no cambian.

## Si borras el proyecto en jig

Cada proyecto de jighub va unido a un proyecto concreto de jig, no a su nombre. Sus issues, sus revisiones y sus `@N` hablan del código de ese.

Un ejemplo: tienes «tienda», la borras en jig y creas otra «tienda». Se llama igual, pero es otro proyecto, con otra historia. Para no mezclarlas, jighub:

- deja el proyecto en privado, a la vista solo de sus dueños;
- deja de escribir en jig y pausa el envío a git;
- avisa a la administración de la instalación.

No borra nada. Lo que sigue depende de lo que quieras:

- **Trabajar con la «tienda» nueva:** crea un proyecto nuevo en jighub.
- **Volver a la original,** si la recuperas en jig, por ejemplo desde un respaldo: jighub la reconoce sola. El envío a git lo reanudas tú.
- **Guardar solo las conversaciones de la original:** desliga el proyecto de jig. Conserva sus issues y sus accesos, y únicamente se puede volver a enlazar con la original.

## Si ya tienes el código

El servidor no descarga repositorios de otro sitio: el código lo subes tú desde tu computadora, con su historia. Abre [Nuevo proyecto](/nuevo), deja marcada **Voy a subir un repositorio que ya tengo** y al crearlo salen las órdenes.

Para traer además issues, etiquetas, versiones y pull requests, usa [Migrar desde GitHub](/migrar/github) después de subir el código: va a un proyecto que ya existe. También están [GitLab](/migrar/gitlab), [Gitea o Forgejo](/migrar/gitea) (se escribe siempre la dirección de la instalación, solo `https`; si está bajo una subruta, con ella: `https://empresa.com/gitea`) y [Bitbucket Cloud](/migrar/bitbucket), del que solo llegan los pull requests. Con las versiones de GitHub, GitLab, Gitea y Forgejo llegan los archivos adjuntos (de GitLab, los subidos al propio proyecto; los demás enlaces quedan en las notas de la versión), que cuentan en tu espacio (hasta 256 MiB por archivo y 1 GiB por versión); lo que no entra queda dicho en las notas de la migración, y repetirla trae lo que falte. También se copian las imágenes y los archivos subidos allí que enlazan los issues, los pull requests cerrados y las notas de las versiones. Antes de borrar el repositorio viejo, mira en la página de la migración «Lo que sigue apuntando al origen»: dice qué direcciones dejarían de abrir, dónde están y por qué. Más en [De GitHub a jighub](/ayuda/de-github-a-jighub).

Lo mismo se puede pedir sin abrir la web, para un repositorio público: `jh migrar org/proyecto github dueño/repo`, la herramienta `migrate_project` de MCP o `POST /api/v1/projects/{org}/{proyecto}/migrations`, y seguirlo con `jh migracion ver org/proyecto ultima`. Lo pide una persona que pueda cambiar los ajustes del proyecto. Las discusiones y los repositorios privados, que piden un token del origen, se migran desde la web.

## Copiar ajustes a otros proyectos

Con varios proyectos, se pueden poner todos como uno. En la lista de proyectos de la organización, **Copiar los ajustes de un proyecto a otros**:

1. Elige el proyecto de origen.
2. Marca qué copiar: etiquetas de issue, secciones encendidas y apagadas, referencias automáticas, valores de propiedades, topes de abiertos y apartar tareas, categorías de discusión, hitos abiertos, reglas de revisión de propuestas, automatizaciones y los ajustes del enjambre (cola de agentes, preguntas y alertas de atasco). Los topes, apartar tareas y lo del enjambre solo los copia una persona.
3. Marca los proyectos de destino (hasta 30 a la vez) y pulsa **Ver qué cambia**.
4. Revisa la lista y pulsa **Aplicar**. Si se va a encender una sección que un destino tenía apagada, se avisa aparte y el botón lo dice.

No se quita nada del destino: se añade lo que falta y se pone como en el origen lo que se llama igual (color de una etiqueta, dirección de una referencia, valor de una propiedad). Las secciones quedan como en el origen; apagar una no borra lo escrito.

Lo demás solo añade:

- Categorías de discusión e hitos abiertos: los que falten por nombre. Los hitos llegan sin sus issues y sin la fecha si ya pasó.
- Reglas de revisión: solo endurecen (pedir visto bueno, más vistos buenos, conversaciones resueltas) y ponen lo que el destino no tenga configurado. A un agente no se le copia lo que solo cambia una persona.
- Automatizaciones: las encendidas que no asignan personas, a nombre de quien copia y con sus permisos.

Los tipos de issue son de la organización: ya valen en todos sus proyectos. No se copian secretos, tokens, webhooks, miembros, permisos, visibilidad ni zonas protegidas.

Hace falta administrar cada proyecto de destino y poder leer el de origen (administrarlo, para copiar sus referencias, reglas de revisión y automatizaciones; ser miembro, para lo del enjambre). Para los hitos hace falta además poder unir cambios en el destino. Un proyecto archivado no se cambia. Si uno falla, los demás siguen.

## Subir archivos desde tu ordenador

En un proyecto ya creado, abre **Código** y pulsa **Subir archivos**. Elige los archivos, revisa la lista y guárdalos: entran juntos como un solo cambio.

No se suben `jig.toml` (el archivo que dice qué órdenes prueban el proyecto), las carpetas que se vuelven a generar (`node_modules`, `target`, `dist`, `.venv`), las de git y jig, ni la basura que deja el sistema. La página dice cuántos archivos caben y cuánto puede pesar cada uno.

Si no deja subir, no entra nada y la página nombra cada archivo:

- **Claves y contraseñas**, solo si el `jig.toml` del proyecto tiene reglas `[scan]` que las frenen (`.env` y sus variantes, `*.pem`, `*.key`, `*.p12`, `*.pfx`, `*.keystore`, `id_rsa`, `id_ed25519`, `id_ecdsa`, `.npmrc`, `.netrc`, `.pgpass`, `.aws/credentials`): no entran. Quítalas; para decir qué variables hacen falta, sube un `.env.example` sin valores.
- **Parece un secreto**, también con reglas `[scan]` (por el nombre, o porque trae una clave con forma conocida: la página dice en qué línea, nunca el valor): quítalo, o marca que quieres subirlo si de verdad no lo es. Lo que entra en la historia no se borra.
- **Pesa demasiado** o **son demasiados**: súbelos en varias veces. Un binario grande va mejor como [adjunto de una versión](/ayuda/versiones).
- **Ya existe**: marca que quieres reemplazarlo.
- **Alguien lo cambió** mientras preparabas la subida: la lista se vuelve a revisar; mira qué cambió y sube otra vez.
