# De GitHub a jighub

Guía para equipos que hoy trabajan en GitHub (o GitLab) y quieren pasar a jighub. Cubre qué cambia y cómo pasar tu código y tu equipo.

jighub no es GitHub con otro nombre. El motor, jig, funciona distinto: un solo tronco en línea recta, cambios que entran antes de probarse y un servidor que revierte lo que rompe. Casi todo lo que cambia sale de ahí. Si solo vas a leer una cosa, lee la sección «Qué no existe o es distinto».

## El mapa de conceptos

| En GitHub | En jighub y jig | Lo que cambia |
|---|---|---|
| Repositorio | Proyecto (`/{org}/{proyecto}`) | Vive en `jigd`, el servidor de jig. jighub lo lee y guarda aparte un índice que se puede reconstruir. |
| Rama `main` | El tronco, una línea recta de cambios `@1`, `@2`... | No hay ramas. Los cambios se numeran: `@N`. Ver [Tronco, @N, verde y reversión](/ayuda/tronco). |
| Rama de trabajo | Carpeta de trabajo (`jig start`) | Cada tarea tiene su carpeta propia, que parte de la punta del tronco. No se publica ni se nombra una rama. |
| Commit | Cambio `@N` | Entra con un motivo obligatorio (`jig land "por qué"`) y, si hace falta, una nota larga. |
| Pull request | `jig land`, revisión después y Propuestas | Se une primero y se revisa después. Quien no tiene permiso de escribir usa las [Propuestas](/ayuda/revision). |
| Revisión del PR | Revisión de un `@N` ya entrado | «Ok» o «con reparos»; nunca bloquea. Un reparo abierto avisa al agente autor. |
| Merge commit, squash, rebase | No existen | Un `land` es siempre un cambio con un solo padre. |
| GitHub Actions | `check`, `[verify]` y `@verde` | `check` corre en cada `land` y es barato; `[verify]` corre en el servidor después de entrar. No hay flujos de trabajo en YAML. |
| Estado verde de CI | `@verde` y `@verde-completo` | Marcadores que apuntan al último `@N` que pasó la verificación. Ver [Enjambre, verificación y aprobaciones](/ayuda/enjambre). |
| Branch protection y CODEOWNERS | Zonas protegidas | Un `land` que toca una zona queda pendiente hasta que una persona lo aprueba. Se declaran en `jig.toml`. |
| Releases y tags | Marcadores fijos y Versiones | Un marcador fijo no se mueve (como una etiqueta); una versión se apoya en uno y congela sus notas. Ver [Troncos, marcadores y versiones](/ayuda/versiones). |
| Issues | Issues (`/{org}/{proyecto}/issues`) | Con tablero e hitos. `fixes #12` en el motivo cierra el issue: cuando el cambio queda cubierto por el verde si las pruebas corren solas; si no, al entrar en el tronco. |
| Projects | No hay | El tablero de Issues y la hoja de ruta cubren la planificación; no hay campos ni vistas propias de organización. |
| Discussions | Discusiones | Ver [Discusiones](/ayuda/discusiones). |
| Forks | Derivados | Copia con la misma historia, dentro de la misma instalación. Ver [Derivados](/ayuda/derivados). |
| Stars y watch | Estrellas y Observar | Ver [Descubrir proyectos, estrellas y observar](/ayuda/descubrir). |
| Organizaciones, equipos y roles | Organizaciones, roles y visibilidad | Ver [Permisos, roles y visibilidad](/ayuda/permisos). |
| Tokens personales | Tokens de jighub | Para la API; ver [Tokens](/ayuda/tokens). |
| Webhooks | Webhooks | Para avisar a un CI o a un chat externo cuando entra un cambio. |
| Git blame | `jig blame` y «por qué» de cada línea | Cada línea trae el agente, el `@N` y el motivo con el que entró. Ver [autoría por línea](/ayuda/autoria). |

## Qué no existe o es distinto

- **No hay pull request antes de unir.** Un `land` entra al tronco en cuanto compila y pasa el `check`. La revisión es posterior. Lo único que espera antes de entrar son las zonas protegidas, y solo si el proyecto las declara.
- **«Unir primero, probar después».** Las pruebas largas no frenan a nadie: las corre el servidor sobre el tronco. Si algo falla, el servidor busca al culpable y revierte su cambio; la reversión queda en la historia con su motivo. Un cambio revertido vuelve a tu carpeta con `jig reapply @N`.
- **Sin fusiones ni grafo.** No hay merge commits ni historia con dos padres. Al subir tu repositorio, las fusiones de git se aplanan en un solo cambio.
- **Sin ramas.** Para trabajo largo y aislado, lo habitual es dividirlo en cambios pequeños que entran seguido. Cuando eso no basta (mantener una versión anterior, por ejemplo), hay troncos adicionales con nombre, que se crean y se cierran en la pantalla Troncos; ver [Troncos, marcadores y versiones](/ayuda/versiones).
- **No se reescribe la historia.** No hay `amend`, ni `push --force`, ni rebase interactivo. Un error se corrige con otro cambio.
- **Sin flujos de trabajo en YAML.** La [wiki](/ayuda/wiki), los [paquetes](/ayuda/paquetes) y los [avisos de dependencias](/ayuda/dependencias) sí están. Para automatizar algo al entrar un cambio, usa webhooks.
- **CODEOWNERS solo sugiere revisores.** No protege rutas: las zonas protegidas se declaran de nuevo en `jig.toml` (abajo).

## Traer el código

El servidor no descarga repositorios de otro sitio: el código lo subes tú desde tu computadora, con su historia. En [Nuevo proyecto](/nuevo) deja marcada **Voy a subir un repositorio que ya tengo**; al crearlo salen las órdenes. Entra un cambio por confirmación de la rama en la que estás, con el autor y el mensaje de git; las fusiones se aplanan.

**Nombres de carril.** Si el proyecto ya trae historia hecha con jig, un dueño de la organización vincula después, en [Ajustes > Tu trabajo > Autoría](/ajustes/autoria), cada nombre de carril con su cuenta: marca los nombres, elige la cuenta y vincula. La historia es anterior a las cuentas y el nombre por sí solo no prueba nada: sin el vínculo no se ve «agente de @…» y quien responde por el agente no puede retirar lo que una zona protegida le retenga.

La pantalla «Primeros pasos» del proyecto te da los comandos exactos y, si falta, un `jig.toml` sugerido según el lenguaje.

**Lo demás** (issues, versiones, pull requests cerrados) se trae después, con la «Migración asistida» de más abajo. Si solo quieres los issues, también hay `/{org}/{proyecto}/issues/importar`.

## Seguir usando git mientras tanto

Desde tu computadora (así se usa jighub.dev, y cualquier jighub que reciba a `jig` por red), sigue en tu repositorio de git, confirma como siempre y usa `jh`, con `jh entrar` y `jig login` hechos:

```sh
jh subir .
jh bajar . --git
```

`jh subir` lleva tus confirmaciones nuevas a jighub y `jh bajar --git` trae a tu rama lo que entró allí. Si los dos lados avanzaron, `jh subir` no fuerza nada: primero `jh bajar . --git` y después `jh subir .`. jighub no es un servidor git: no hagas `git push` ni `git clone` contra su dirección. Lo cuenta entero [Usar jighub sin dejar git](/ayuda/usar-sin-dejar-git).

**Solo en la máquina del servidor.** Si trabajas en la misma máquina donde corre `jigd` (un servidor tuyo), jig además habla con git por el puente `git-remote-jig`, que viene en `~/.jig/bin`. No sirve contra un servidor remoto:

```sh
export PATH=~/.jig/bin:$PATH
git clone jig::mi-proyecto
```

Dentro del clon, `git push origin main` entra **un `land` por cada confirmación**, con su `check` y su verificación posterior:

```sh
git fetch origin
git rebase origin/main
git push origin main
```

- Solo existe la rama `main`. El servidor mantiene un espejo git con una confirmación por cada `@N`, con el motivo y los datos de jig como trailers (`Jig-Tx`, `Jig-Agent`...).
- Un `push` solo avanza sobre el último `@N` que viste: si el tronco avanzó, haz `git fetch` y `git rebase origin/main` antes.
- Un rechazo (el `check` falla, hay un choque o la zona pide aprobación) vuelve como `remote rejected` con el mensaje de jig.
- Una carpeta de trabajo de jig no es un repositorio git: dentro de ella no uses `git`.

## Migrar un equipo con agentes, paso a paso

1. **Una persona prepara la máquina.** Instala `jig` y `jigd` y comprueba que `jigd` está en marcha con `jig health`.
2. **Sube el proyecto**: en [Nuevo proyecto](/nuevo), deja marcada **Voy a subir un repositorio que ya tengo**, súbelo con su historia y abre su «Primeros pasos».
3. **Crea la organización y los roles.** Quien lidera es mantenedor o dueño; quien entra cambios, contribuidor; el resto, lector. Ver [Permisos, roles y visibilidad](/ayuda/permisos).
4. **Da de alta a los agentes.** En [Ajustes, Agentes](/ajustes/agentes) crea una cuenta por agente: siempre cuelga de un responsable. El nombre de la cuenta es el valor de `JIG_AGENT` con el que ese agente entra cambios, y así sus cambios cuentan para él. Ver [Agentes y responsables](/ayuda/agentes).
5. **Instala el kit de agentes** una vez por máquina (lo hace una persona, no un agente):

   ```sh
   jig agent-kit install --global
   ```

   Además, `jig start` instala en cada carpeta de trabajo, fuera del tronco, las instrucciones y los hooks para Claude Code.
6. **Escribe `jig.toml`.** Pon en `check` lo barato (compilar, un linter) y en `[verify]` la batería completa. Es el reemplazo de tus flujos de GitHub Actions. Si el proyecto no tiene uno, «Primeros pasos» sugiere el suyo.
7. **Declara las zonas protegidas** donde tenías CODEOWNERS o reglas de rama: migraciones, dinero, seguridad. Un `land` que las toca queda pendiente hasta que una persona lo aprueba:

   ```toml
   [approval]
   commands = ["check", "test"]

   [[approval.zones]]
   name = "migraciones"
   paths = ["migrations/**"]
   ```

   Comprueba una ruta con `jig zones <ruta>`.
8. **Haz que cada agente use este ciclo.** Todo agente exporta su nombre, pide una carpeta, trabaja solo en ella y entra su cambio:

   ```sh
   export JIG_AGENT=nombre-del-agente
   jig start "describe la tarea" --project mi-proyecto
   jig land "por qué lo haces"
   jig release
   ```

9. **Convive un tiempo.** Quien siga con git usa `jh subir` y `jh bajar --git` (arriba). Cuando todos estén en jig, archiva el repositorio de GitHub para que nadie empuje allí por costumbre.
10. **Revisa el flujo nuevo.** Mira el [Tronco](/ayuda/tronco) y el [Enjambre](/ayuda/enjambre) del proyecto: quién trabaja, qué entró, qué está en verde y qué se revirtió.

## De git a jig: tabla de comandos

Todos están en la CLI de jig (`jig help` los lista). Los que preguntan por el historial piden `--project <proyecto>` si fuera de una carpeta de trabajo hay varios proyectos.

| Con git | Con jig | Notas |
|---|---|---|
| `git clone` | `jig start "tarea" --project p` | Te da una carpeta de trabajo; la primera línea de la salida es su ruta. Para solo leer: `jig export --project p carpeta`. |
| `git checkout -b rama` | `jig start "tarea" --project p` | No hay ramas: la carpeta es tu espacio de trabajo. |
| `git status` | `jig status` | Dentro de tu carpeta: qué llevas, choques y distancia al tronco. |
| `git diff` | `jig diff` | Tu borrador contra su base. `jig diff @N` es un cambio; `jig diff @A..@B`, la diferencia neta entre dos puntos. |
| `git add`, `git commit` y `git push` | `jig land "por qué"` | Une con el tronco y entra como `@N`. Una nota larga: `--notes -` por la entrada estándar. |
| `git pull --rebase` | `jig sync` | Trae lo nuevo del tronco a tu carpeta. |
| Resolver un conflicto y `git add` | `jig resolve <ruta>` | Después de editar los tramos marcados con `<<<<<<<`. |
| `git log` | `jig log --project p` | Filtros: `--path <ruta>`, `--agent <a>`, `--since 2h`. |
| `git show` | `jig show @N` | Con `--diff` trae el diff por archivo. |
| `git blame` | `jig blame <ruta>` | Con `--follow` sigue los renombres. |
| (no existe) | `jig why <ruta>:<línea>` | El motivo con el que entró esa línea. |
| `git grep` | `jig search "pregunta" --code` | Búsqueda por significado, local. Para texto exacto sigue sirviendo `rg`. |
| `git tag v1.0` | `jig mark create v1.0 @N --fixed "motivo"` | Marcador fijo. Con `--moving` es uno que se mueve a mano. |
| `git archive` | `jig export @N carpeta` | `jig export --green carpeta` exporta el último verde. |
| `git stash` y `git reset` | `jig photos` y `jig undo <foto>` | jig toma fotos de tu carpeta; `undo` vuelve a una. |
| `git revert` | Lo hace el servidor | Si un cambio rompe el verde, el servidor lo revierte. `jig reapply @N` lo trae de vuelta a tu carpeta. |
| `git branch -d` | `jig release` | Libera tu carpeta cuando terminas. `jig land` no la libera. |
| `git remote add` y `git clone url` | `jh subir .` y `jh bajar . --git` | Tu repositorio de git sigue como está. `git clone jig::p` solo en la máquina del servidor; ver arriba. |
| Esperar la aprobación de un revisor obligatorio | `jig approvals` | Solo para zonas protegidas: el `land` sale pendiente (código 6) y `jig approvals` dice cuándo hubo decisión. |

## Migración asistida

Si el origen es GitHub, usa [Migrar desde GitHub](/migrar/github) (también enlazado desde [Nuevo proyecto](/nuevo)). Va a un proyecto que ya existe. Sube antes el código, para que las versiones y los pull requests cuelguen de su `@N`. Una sola pantalla trae, en este orden:

1. Las etiquetas y los hitos.
2. Los issues, con sus comentarios, etiquetas e hito.
3. Las versiones (releases), ligadas al `@N` de su etiqueta.
4. Los pull requests cerrados. Uno unido cuelga del `@N` donde entró su código, con su descripción y su conversación; uno cerrado sin unir (o cuyo commit no se encuentra en el tronco) queda como issue cerrado con la etiqueta «pull request».
5. Pull requests abiertos (y merge requests abiertos de GitLab), de todos los orígenes: entran como propuestas, con su descripción, sus comentarios y el enlace al original. Las firma quien las escribió allí, sin cuenta aquí: nada se une ni se ejecuta solo, sus reseñas entran como comentarios (no como aprobación) y no se avisa a nadie. Si eres su autor en el origen, o se migró sin token (o con un token de proyecto, de grupo o de acceso, que no es de una persona), tu aprobación no cuenta como la de otra persona. La que no se puede traer (apunta a otra rama, su punto de partida no está en el tronco, cambia demasiado, trae enlaces o submódulos, o la detiene el freno de claves del proyecto) queda como issue abierto y dice por qué.

Hace falta una dirección `organizacion/repositorio` y, para repositorios privados o para no toparse con el límite de la API, un token de GitHub con permiso de lectura (se guarda cifrado y se borra al terminar). Si se interrumpe, se reanuda desde donde quedó; repetirla no duplica nada.

Si vienes de GitLab, usa [Migrar desde GitLab](/migrar/gitlab): trae lo mismo, con los merge requests (`!N`) en lugar de los pull requests. Sirve para `gitlab.com` y para una instalación propia (su dirección https en «Servidor de GitLab»). El proyecto se escribe como `grupo/proyecto` o `grupo/subgrupo/proyecto`, y el token, de solo lectura, con permiso `read_api`. Quedan fuera los issues confidenciales y las aprobaciones de los merge requests.

### Qué token crear

Sin token solo se ven los repositorios públicos, y el origen frena las peticiones. El token se pega en el formulario de la web: `jh migrar` y el MCP no llevan tokens. Con lo mínimo basta:

| Origen | Qué token | Permisos |
|---|---|---|
| GitHub | De permisos finos (Settings, Developer settings), solo para ese repositorio | Read-only en Issues, Pull requests, Contents (versiones y sus archivos) y Discussions. Metadata viene solo. Para el estado de cada issue en Projects, además Projects de la organización |
| GitHub | Si prefieres uno clásico | `repo` (ojo: también puede escribir) y `read:project` para Projects |
| GitLab | De acceso personal o del proyecto (con rol Reporter o más) | `read_api` |
| Gitea o Forgejo | De solo lectura | Repositorios, issues, organizaciones y usuarios |
| Bitbucket Cloud | API token de Atlassian o token de acceso | Leer repositorios y pull requests |

Si al token le falta un permiso, la migración se para y lo dice; añádelo y pulsa **Reanudar** con el token: lo ya traído no se repite. Cuando termine, revoca el token en el origen.

### Qué no se trae

- **Otras ramas.** Sube la principal. Las etiquetas de git quedan como marcadores en su `@N` (`jh subir` y `jh migrar … github`), y las que no tengan un `@N` con justo su contenido se nombran al terminar.
- **Enlaces simbólicos que salen del proyecto.** jig no los guarda: `jh subir` los nombra antes de subir y, si la subida se rechaza por ellos, dice cómo quitarlos de la historia.
- **El contenido de Git LFS y de los submódulos.** `jh subir` dice cómo traer cada uno.
- **Lo que configura el repositorio:** flujos de Actions (los archivos llegan, pero no se ejecutan), secretos y variables, protección de ramas, webhooks, claves de despliegue y aplicaciones.
- **Personas:** miembros, equipos y permisos. Invítalas antes de migrar: un responsable de issue solo se asigna si aquí hay una cuenta con el mismo nombre de usuario y acceso al proyecto; si no, queda anotado en el texto.
- **GitHub Projects:** de cada issue abierto, la columna, la fecha límite y la estimación; los demás campos quedan escritos al pie de la descripción. Sus vistas y automatizaciones no vienen.
- **La wiki de GitHub** va aparte: es otro repositorio. Clónala con `git clone https://github.com/dueño/repo.wiki.git` y súbela con `jh pagina importar org/proyecto repo.wiki`.

### Antes de borrar el repositorio viejo

1. Comprueba que la migración terminó y lee sus notas, en «Lo que quedó sin enlazar».
2. Mira en la misma página «Lo que sigue apuntando al origen» (o `jh migracion ver org/proyecto ultima`): son las direcciones que dejan de abrir al borrar.
3. Ese informe no mira el código. Búscalo tú: `jh buscar "github.com/dueño/repo" --proyecto org/proyecto`.
4. Guarda una copia entera, con todas sus ramas y etiquetas: `git clone --mirror https://github.com/dueño/repo.git`.
5. Mejor archiva el repositorio viejo en lugar de borrarlo: deja de admitir cambios y sus direcciones siguen abriendo.

## Por dónde seguir

- [Qué es jighub](/ayuda/empezar) y [Conectar jig con esta instalación](/ayuda/conectar-jig).
- [Tronco, @N, verde y reversión](/ayuda/tronco): el modelo que reemplaza a las ramas.
- [Revisión, aprobaciones y propuestas](/ayuda/revision): cómo se revisa sin pull request.
