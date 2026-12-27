---
titulo: Traer un repositorio de tu computadora
resumen: Sube con jig push un proyecto de jig, con su historia, a un proyecto recién creado. También si vienes de Git.
grupo: Empezar
orden: 5
solo: remoto
---

Sube con `jig push` un proyecto de jig que tienes en tu computadora, con su historia. Si tu código está en Git, mira «¿Vienes de Git?», al final.

## Antes: un proyecto sin archivos

1. Abre [Nuevo proyecto](/nuevo).
2. Deja marcada **Voy a subir un repositorio que ya tengo** (la primera casilla). El proyecto nace sin plantilla, README, `.gitignore`, `jig.toml` ni licencia.
3. Al crearlo salen las órdenes con su nombre.

Súbelo antes de crear o subir nada desde la web: en cuanto el proyecto tiene un archivo o un cambio, ya no se puede.

Hace falta ser contribuidor o más en el proyecto. No se ofrece si está archivado, si exige revisión o si ahora mismo tiene los cambios frenados.

## Las órdenes

Las tres primeras se hacen una vez por computadora. Las de subida se ejecutan desde tu proyecto de jig.

{{subir}}

Cambia `mi-organizacion.mi-proyecto` por el nombre que salga en tu proyecto y `ID` por el del informe. `jig login` te da un código que apruebas en [Conectar una máquina](/dispositivo); si allí eliges solo algunos proyectos, incluye este.

- `--dry-run` no sube nada: dice qué va a salir.
- Se sube todo, con su historia. Los archivos de claves (`.env` y parecidos) **pueden entrar**: solo se quedan fuera los que frenen las reglas `[scan]` del proyecto. Si no deben entrar, sácalos antes; si ya entraron, cambia esas claves.
- Para subir cambios nuevos, la misma orden sin `--confirm`.
- ¿Tu carpeta no usa ningún control de versiones? Dentro de ella, `jig init --project NOMBRE`, con el nombre que salga en las órdenes de tu proyecto, y sigue con las órdenes de subida. Si `jig` avisa de claves (`.env` y parecidos), anótalas antes en `.gitignore`.
- El proyecto de jighub queda enlazado: solo recibe lo que subas con `jig push`. Para pasar a trabajar en jighub, quien es dueño lo desenlaza en Ajustes > Espacio y borrado > Archivar, traspasar o borrar (desde jig 308). No tiene vuelta atrás.

## ¿Vienes de Git?

Si tu código está en un repositorio de git, puedes subirlo con su historia sin publicarlo antes en otro sitio. Hacen falta `git` y `jig`.

### La orden

Con `jig` instalado y dentro (las tres primeras órdenes de arriba), ejecuta esto dentro de la carpeta de tu repositorio:

{{subir_git}}

Cambia `mi-organizacion.mi-proyecto` por el nombre que salga en tu proyecto. Se sube la rama en la que estás; para otra, añade `--branch nombre`.

### Con una sola orden

Con `jh` (la terminal de jighub), `jh subir .` crea el proyecto en tu espacio personal, privado, y sube la carpeta. Antes mira los topes: si algo no cabe, no crea nada y dice qué hacer. `--dueno`, `--nombre`, `--visibilidad` y `--rama` cambian lo de por omisión. Necesita `git`, `jig` y haber hecho `jig login`.

Qué sube y qué no, y lo que te va a decir si algo no encaja:

- **Una rama**, con su historia: la principal (`main` o `master`). Si estás en otra, pide que la nombres con `--rama`. Con HEAD suelto, o con un rebase a medias, no adivina. Las demás ramas con trabajo propio y las etiquetas se quedan; te las nombra.
- **Solo lo confirmado.** Avisa de lo que tienes sin confirmar.
- **Submódulos:** jighub no recibe su contenido; te dice cuáles son y cómo subir cada uno aparte.
- **Git LFS:** llega el puntero, no el archivo. Te da las órdenes para meter el contenido en una confirmación nueva, sin reescribir historia; lo que pase del tamaño máximo por archivo no cabe y se queda como puntero.
- **Nombres:** dos rutas que solo cambian en mayúsculas o en la forma Unicode (NFC y NFD), las que no son UTF-8 y las que pasan por `.git` o `.jig` no entran. Las nombra y te da las órdenes para subir una rama nueva ya arreglada, sin tocar la tuya.
- **Repositorio vacío, o una carpeta que no es repositorio:** te dice cómo hacer la primera confirmación. Dentro de un repositorio que está más arriba, no lo sube sin que lo nombres.
- **Copias de trabajo** (`git worktree`): se sube su rama, al proyecto con el nombre del repositorio.
- **Archivos de claves** (`.env` y parecidos) confirmados en git: **pueden entrar**, y `jig git upload` no los nombra. Solo se quedan fuera los que frenen las reglas `[scan]` del proyecto.

### Muchos repositorios de una vez

`jh subir-varios ~/code` mira los repositorios de git que hay en las subcarpetas directas de esa carpeta (también vale dar varias rutas) y **enseña un plan sin crear nada**: cuáles se crearían y con qué nombre, cuáles se completan, cuáles ya están al día y cuáles no caben, y por qué. Cada uno pasa por las mismas comprobaciones que `jh subir`, y antes de empezar dice el cupo de tu plan. Con `--si` crea y sube:

```sh
jh subir-varios ~/code
jh subir-varios ~/code --si
```

- Los proyectos nacen privados, en tu espacio personal. `--dueno` y `--visibilidad` cambian eso para todos.
- Uno que falla o no cabe no frena a los demás. Al final sale un resumen; `--json` lo da como datos.
- Si se corta, o después de arreglar lo que no cabía, repite la misma orden: lo ya subido no se repite ni se duplica, y lo que tenga confirmaciones nuevas las manda.
- Dos carpetas cuyo nombre solo cambia en mayúsculas son el mismo proyecto para jighub: no sube ninguna hasta que les des nombres distintos. `--lista repos.txt` lee una ruta por línea y, si quieres otro nombre, un tabulador y el nombre.
- Las copias de trabajo (`git worktree`) del mismo repositorio cuentan una vez.
- Para los que clonaste de GitHub, GitLab, Bitbucket, Gitea o Codeberg, dice la orden `jh migrar` que trae sus issues, etiquetas, versiones y pull requests (repositorios públicos; uno privado se migra en la web).

### Si tienes su dirección

Puedes pegarla en **Dirección del repositorio**, en [Nuevo proyecto](/nuevo): las órdenes salen con el `git clone` delante. Tiene que ser https, sin usuario ni clave. El servidor no se conecta a ella ni la guarda.

### Qué queda

La historia queda desde `@2`, porque `@1` es el proyecto vacío. Entra un cambio por confirmación, con el autor y el mensaje de git; las fusiones se aplanan. Los `fixes #12` de los mensajes antiguos no cierran issues: quedan como mención.

La historia subida no manda avisos ni webhooks por cada confirmación, ni cierra issues: llega un solo aviso por subida a quien administra el proyecto.

### Límites

- {{topes}}
- Todo se comprueba antes de que entre nada, y una subida entra entera o no entra. Si un solo cambio toca algo que pide la aprobación de una persona, se rechaza la subida entera.
- Los archivos de claves (`.env` y sus variantes, `*.pem`, `*.key`, `id_rsa`, `.npmrc` y parecidos) se quedan fuera, sin parar la subida, cuando las reglas `[scan]` del proyecto o tu versión de jig no los admiten, y la orden los nombra. Si no, **entran**: un proyecto no frena nada mientras su `jig.toml` no tenga `[scan]`. `.env.example` entra siempre. Si alguna clave estuvo en git, cámbiala: dejarla fuera de jighub no la vuelve secreta.
- No vale un clon superficial: trae antes su historia con `git fetch --unshallow`.

Si la subida se corta, repite la misma orden: lo que ya enviaste se guarda 24 horas y solo va lo que falta.

### Si sale un error

jighub no se entera de una subida rechazada: no entra nada y el motivo sale en tu terminal. Los [primeros pasos](/nuevo) de cada proyecto vacío listan estos casos con los topes de esta instalación.

- **«quedaron fuera»** (no es un fallo): al subir a un proyecto vacío, los archivos grandes, los binarios compilados y `node_modules`, `target` y `.venv` no hacen fallar la subida: se quedan fuera y la orden los nombra.
- **«el tope es»** o **«tope por archivo»**: un archivo demasiado grande. Quítalo de toda la historia (`git filter-repo --strip-blobs-bigger-than 10M`, con el tamaño que diga el mensaje; `git filter-repo` se instala aparte).
- **«el máximo por subida es»** (o, con `{{terminal}}`, «se manda en un solo paquete»): solo pasa al subir sobre cambios hechos en jighub. Súbelo por partes: `git branch parte` en una confirmación de en medio, sube `parte` y después tu rama. Una primera subida no tiene tope por el total.
- **«un proyecto no admite más»**: demasiados archivos. Cuenta cualquier confirmación de la historia, no solo la última; los de ahora se cuentan con `git ls-files | wc -l`. Quita carpetas (`git filter-repo --invert-paths --path CARPETA`) o repártelo en varios proyectos.
- **«entran como mucho»**: demasiadas confirmaciones de una vez. Sube primero una rama que apunte a una confirmación antigua y después la tuya, que manda solo lo que falta.
- **«es un clon superficial»**: `git fetch --unshallow` y repite.
- **Archivos de claves que «quedaron fuera»** (no es un fallo): la subida entra sin ellos. Cambia las claves que hayan estado en git. Para sacarlos también de tu historia de git: `git filter-repo --invert-paths --path ARCHIVO`.
- **«no es un avance directo del tronco»**: el proyecto ya tiene algo (un README, un `jig.toml`, una licencia o algún cambio) y tu repositorio no parte de ahí. Si nació con archivos, crea otro marcando **Voy a subir un repositorio que ya tengo** y súbelo a ese. Si es tu repositorio, ya subido, y en jighub entraron cambios después, no repitas `jig git upload`: ejecuta `{{terminal}} bajar . --git` y luego `{{terminal}} subir .` ([Usar jighub sin dejar git](/ayuda/usar-sin-dejar-git)).
- **«el token no tiene el alcance»** (error 403), si acabas de crear el proyecto: ejecuta `jig login` otra vez y repite la subida. El permiso que tu computadora tenía guardado es de antes del proyecto y tarda hasta unos 5 minutos en renovarse solo.
- **El mismo error con un proyecto que no es nuevo**: ese nombre no existe en jighub o no tienes permiso en él. [Créalo primero en jighub](/nuevo) o copia la orden de sus primeros pasos. `jig git upload` no crea proyectos.
- **«pide la aprobación de una persona»**: sácalo de la historia y entra ese cambio después con `jig land`.
- **«el contenido descomprimido pasa de»**: no cabe en el espacio que queda. Haz sitio en Ajustes > Tu trabajo > Espacio, o quita lo grande de la historia.
- **«ya se rechazó hace poco»**: repetiste la misma subida sin cambiarla. Cambia lo que subes.
