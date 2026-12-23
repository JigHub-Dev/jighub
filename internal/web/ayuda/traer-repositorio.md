---
titulo: Traer un repositorio de tu computadora
resumen: Sube con una orden un repositorio de git, con su historia, a un proyecto recién creado.
grupo: Empezar
orden: 5
solo: remoto
---

Si tu código está en un repositorio de git en tu computadora, puedes subirlo con su historia sin publicarlo antes en otro sitio. Hacen falta `git` y `jig`.

## Antes: un proyecto sin archivos

1. Abre [Nuevo proyecto](/nuevo).
2. Deja marcada **Voy a subir un repositorio que ya tengo** (la primera casilla). El proyecto nace sin plantilla, README, `.gitignore`, `jig.toml` ni licencia.
3. Al crearlo salen las órdenes con su nombre.

Sube el repositorio antes de crear o subir nada desde la web: en cuanto el proyecto tiene un archivo o un cambio, ya no se puede.

Hace falta ser contribuidor o más en el proyecto. No se ofrece si está archivado, si exige revisión o si ahora mismo tiene los cambios frenados.

## Las órdenes

Las tres primeras se hacen una vez por computadora. La última se ejecuta dentro de la carpeta de tu repositorio.

{{subir}}

Cambia `mi-organizacion.mi-proyecto` por el nombre que salga en tu proyecto. `jig login` te da un código que apruebas en [Conectar una máquina](/dispositivo); si allí eliges solo algunos proyectos, incluye este. Se sube la rama en la que estás; para otra, añade `--branch nombre`.

## Qué queda

La historia queda desde `@2`, porque `@1` es el proyecto vacío. Entra un cambio por confirmación, con el autor y el mensaje de git; las fusiones se aplanan. Los `fixes #12` de los mensajes antiguos no cierran issues: quedan como mención.

La historia subida no manda avisos ni webhooks por cada confirmación, ni cierra issues: llega un solo aviso por subida a quien administra el proyecto.

## Límites

- {{topes}}
- Todo se comprueba antes de que entre nada. Si un solo cambio toca algo que pide la aprobación de una persona, o una ruta bloqueada como `.env`, se rechaza la subida entera.
- No vale un clon superficial: trae antes su historia con `git fetch --unshallow`.

Si la subida se corta cuando ya están entrando cambios, repite la misma orden: sigue desde donde quedó.

## Si sale un error

- **`non_fast_forward`**: el proyecto ya tiene algo (un README, un `jig.toml`, una licencia o algún cambio) y tu repositorio no parte de ahí. Si nació con archivos, crea otro proyecto marcando **Voy a subir un repositorio que ya tengo** y súbelo a ese.
- **`el token no tiene el alcance project:…:read`** (error 403), si acabas de crear el proyecto: ejecuta `jig login` otra vez y repite la subida. El permiso que tu computadora tenía guardado es de antes del proyecto y tarda hasta unos 5 minutos en renovarse solo.
- **El mismo error con un proyecto que no es nuevo**: ese nombre no existe en jighub o no tienes permiso en él. [Créalo primero en jighub](/nuevo) o copia la orden de sus primeros pasos. `jig git upload` no crea proyectos.
- **`needs_approval`**: algún cambio pide la aprobación de una persona. Sácalo de la historia y entra ese cambio después.
- **`too_many_commits`**: hay más de 10 000 confirmaciones. Súbelas por partes.
- **`too_many_entries`** o **`files_per_project`**: hay más archivos de los que admite un proyecto. Cuenta cualquier confirmación de la historia, no solo la última. El mensaje dice el tope, pero no cuántos traes: cuéntalos con `git ls-files | wc -l`.
