---
titulo: Tareas
resumen: Órdenes del proyecto que corren en tus máquinas, como publicar o desplegar.
grupo: Conceptos de jig en la web
orden: 17
---

Una **tarea** es una orden con nombre que declaras en `jig.toml` y que corre en **las máquinas de tu proyecto**, nunca en el servidor. Sirve para publicar, desplegar, una revisión nocturna o un informe. Probar cada cambio ya lo hace jig; las tareas automáticas corren sobre la punta, no una vez por cambio.

**Todavía no se ejecuta nada** mientras el jig de la instalación no sepa correr tareas: la página **Tareas** (Tronco, Pruebas) lo dice.

## Declarar una tarea

```toml
[tasks.publicar]
run = "bash scripts/publicar.sh"
runs_on = ["linux"]
timeout_s = 900
files = ["dist/*.tar.gz"]
secrets = ["TOKEN_PUBLICAR"]
on = ["release"]
at = "03:00"
days = ["mon"]
params = { entorno = { default = "pruebas", options = ["pruebas", "produccion"] } }
```

| Clave | Qué dice |
|---|---|
| `run` | La orden. Obligatoria. |
| `runs_on` | Etiquetas que debe tener la máquina. |
| `timeout_s` | Tiempo máximo en segundos: 900 si no lo pones, hasta 6 horas. |
| `files` | Archivos que se guardan al terminar. |
| `secrets` | Nombres de los secretos que necesita. |
| `paths` | Las rutas cuyo código hay que volver a aprobar si cambia (hasta 20). Sin ella, todo el árbol. |
| `on` | Cuándo se lanza sola: `land` (entra un cambio), `green` (avanza el verde) o `release` (se publica una versión). A mano se puede siempre. |
| `at`, `days` | Hora UTC diaria, y los días (`mon` a `sun`) si no son todos. |
| `params` | Parámetros. Llegan como variables `PARAM_NOMBRE`; nunca se escriben dentro de la orden. |
| `environment` | El entorno en el que despliega. |
| `concurrency` | Grupo de concurrencia: solo una del grupo corre a la vez. Si no lo pones y hay `environment`, el grupo es el entorno. |
| `replace_waiting` | `true`: la nueva sustituye a la que esperaba turno en el grupo, en vez de ponerse detrás. |
| `needs` | Otras tareas que tienen que haber salido bien en el mismo `@N` antes de que corra esta. |

## No correr dos a la vez

Con un grupo, la segunda ejecución espera en jighub hasta que la primera termina (una que ya está en la cola de jig, aunque todavía espere máquina, tiene el turno). Las que esperan salen por orden de llegada. Con `replace_waiting` la nueva cancela a las que esperaban, pero solo a las que quien la pide podría cancelar a mano; una automática solo sustituye a otras automáticas. Esperar turno cuenta en las 24 horas de caducidad y en el tope de 20 esperando.

## Orden entre tareas

```toml
[tasks.publicar]
run = "bash scripts/publicar.sh"
needs = ["construir", "probar-paquete"]
```

`publicar` sale en un `@N` solo cuando `construir` y `probar-paquete` salieron bien **en ese mismo `@N`**.

- A mano: si alguna no ha salido bien ni está en marcha, se dice cuál y no se crea nada. Si está en marcha, la ejecución espera; si acaba mal, se cancela.
- Por `land` y `green`: no se crea hasta que todo salió bien, y sale sobre el `@N` más nuevo en el que se cumple.
- Por horario o versión: espera, y caduca a las 24 horas si nadie lanza lo que pide.

No puede haber ciclos. `needs` es orden, no un permiso: cuenta cualquier ejecución buena de ese `@N`, con los parámetros que fuera.

## Lo que corre solo

Una tarea con `on` o `at` **no corre sola hasta que alguien que administra acepte su definición**, use secretos o no. Si cambia, se vuelve a pedir.

- En `land` y `green` hay como mucho una en marcha y una esperando: la que espera se cambia por la más nueva. Con los dos, cada `@N` corre una vez.
- Como mucho 12 veces por hora llegan a correr por `land` o `green`: es el freno de una tarea que entra cambios y se vuelve a disparar.
- `release` solo corre si la definición del `@N` de la versión es la misma que la de la punta.
- En un proyecto archivado no corre nada. En un derivado, lo automático nace apagado.
- Sin ninguna máquina registrada tampoco se lanza nada: **Tareas** lo dice, y `jh tareas` en cada tarea que corre sola.

## Límites y origen

Un proyecto admite 30 tareas, con 10 parámetros de 1 KiB cada una (4 KiB entre todos). La definición sale del `jig.toml` del tronco principal.

## Quién puede qué

| Acción | Quién |
|---|---|
| Ver las tareas | quien puede leer el proyecto |
| Ver ejecuciones, registros y archivos | los miembros del proyecto, también si es público |
| Ejecutar una tarea sin secretos | una persona que puede entrar cambios; un agente, además, solo si la definición está aceptada |
| Ejecutar sobre un `@N` anterior cuya definición cambió | una persona que administra el proyecto |
| Ejecutar una tarea con secretos, aceptar una definición, guardar secretos, autorizar una máquina | una persona que administra el proyecto |
| Cancelar una ejecución | quien la lanzó o quien administra (con un token, solo quien la lanzó) |
| Borrar una ejecución terminada | una persona que administra el proyecto |

**Un agente** (o `jh`, la API o `/mcp`) puede ver las tareas y las ejecuciones, y lanzar, repetir y cancelar las suyas si puede entrar cambios: solo tareas **sin secretos** cuya definición aceptó quien administra, sobre la punta y con los parámetros que declara. Los secretos, aceptar definiciones, autorizar máquinas y borrar ejecuciones son de personas. Mientras una ejecución espera, se vuelve a mirar: se cancela si quien la lanzó ya no puede, o si la definición cambió en la punta y no administra.

## Tareas que despliegan

Una tarea con `environment` cuenta como despliegue en ese entorno, y dos reglas de [Entornos](/ayuda/despliegues) la frenan:

- **Bloqueado**: no sale, ni sola ni a mano, salvo la vuelta atrás (un `@N` anterior a lo puesto, con su visto bueno de siempre). Las que esperaban máquina se cancelan; la que ya corre sigue.
- **Solo las personas elegidas**: un agente, o quien no esté elegido, no la lanza ni la repite. Tampoco un token limitado a otros entornos. Las automáticas salen como las aceptó quien administra.

El visto bueno, las esperas, las ventanas y «solo verificados» son de los despliegues apuntados en Entornos: **no** frenan a una tarea.

## Secretos

Se guardan en la página **Tareas** (Tronco, Pruebas), en **Secretos y máquinas**. El nombre son mayúsculas, números y guion bajo (no `PATH`, `HOME`, `SHELL`, `TMPDIR`, `RUSTUP_HOME`, `BASH_ENV`, `ENV` ni `IFS`, ni empieza por `JIG_`, `PARAM_`, `LD_` o `DYLD_`) y el valor, de 8 caracteres a 32 KiB. Se escriben y no se vuelven a mostrar. Un proyecto admite 50.

Una máquina solo los recibe si se cumple todo:

- la tarea los nombra;
- alguien que administra **aceptó esa definición**. Si cambian la orden, los secretos, cuándo corre, las máquinas o los parámetros, se vuelve a pedir;
- la máquina está asignada al proyecto, sin revocar y **autorizada para secretos**.

Un derivado es otro proyecto: no ve los secretos ni las máquinas del original.

## La máquina

Una máquina solo admite tareas si arranca con `jig runner --tasks`, y las que piden secretos, además, con `--secrets`. Las órdenes de una tarea no se aíslan: corren con todos los permisos del usuario del runner (por eso `--tasks` exige también `--tasks-unconfined`), así que usa una máquina dedicada. Las tareas con secretos empiezan siempre en una carpeta limpia, y toda orden recibe `JIG_PROJECT`, `JIG_TASK` y `JIG_TX`.

La máquina envía el registro y los archivos, y pide los secretos, a la dirección de jighub. Con `https` en una dirección pública no hay que hacer nada más. En una instalación propia con dirección local o de red privada, **quien lleva la máquina** tiene que arrancarla además con `--allow-local-outbox`; `http` solo vale si jighub está en ese mismo equipo.

## Por qué no arranca

Mientras una ejecución espera, su página dice el motivo: otra tarea que pide no ha salido bien, va detrás en su grupo, el proyecto no tiene máquina, ninguna está conectada, ninguna anuncia las etiquetas que pide, o están ocupadas. Lo mismo dan `waiting` en `GET …/task-runs/{id}`, `jh tarea ver` y la herramienta `task_runs` de MCP.

Las máquinas del proyecto (conectadas o no, última señal, etiquetas y ocupación) las ve cualquier miembro con `jh maquinas org/proyecto`, `project_machines` o `GET …/machines`. Registrarlas y autorizarlas para secretos sigue siendo cosa de personas, en la web.

## Por qué falló

En una que **falló** o perdió la máquina después de empezar, la página, `jh tarea ver`, la herramienta `task_runs` de MCP y `diagnosis` en la API dicen por dónde empezar, y el aviso lo lleva también:

- sobre qué `@N` salió bien por última vez la misma tarea con los mismos parámetros, con el enlace a **lo que cambió desde entonces** (`jh comparar org/proyecto @M @N`);
- si ese mismo `@N` ya había salido bien: entonces no es el código;
- si la máquina llevaba tres o más ejecuciones seguidas sin una buena, de tareas distintas: mira su disco y sus herramientas antes que el código. Solo se cuentan las de este proyecto.

Son pistas, no un veredicto: el motivo exacto está en el registro (`jh tarea registro … --buscar "error|FAIL|panic"`).

## Qué protege y qué no

La página enseña el final del registro con los colores de terminal (una barra de progreso deja solo su último estado; si cabe entero, cada línea lleva su número, que es un enlace a ella) y **Descargar el registro** lo trae entero, tal como llegó. Si la ejecución dejó varios archivos, **Descargar todos en un zip** los trae juntos. `jh` y la herramienta `task_runs` lo enseñan sin colores; `jh tarea registro --a` guarda lo que llegó.

En el registro los secretos se cambian por `***` (también si el secreto cambia a mitad) y un archivo que contenga uno tal cual no se guarda. **Es una red, no una barrera:** quien puede entrar código que la tarea ejecuta puede sacar el secreto. Por eso se [aprueba también el código](#aprobar-el-código). Usa además un usuario o una máquina aparte para las tareas con secretos.

## Aprobar el código

Aceptar la definición no basta cuando hay secretos cerca: la orden llama guiones que quien entra cambios puede modificar. En una tarea con secretos, y en **cualquier** tarea de un proyecto que tenga una máquina que los recibe, lo aprobado son la definición y el código tal como estaban en un `@N`.

```toml
[tasks.publicar]
run = "bash scripts/publicar.sh"
secrets = ["TOKEN_PUBLICAR"]
paths = ["scripts/"]
```

- Si cambia la definición, o algo de lo vigilado (todo el árbol, o las rutas de `paths`), la tarea no corre. La página **Tareas** dice qué cambió y enlaza a los cambios.
- La aprueba una persona que administra el proyecto, en la web, con «Aceptar esta definición». Aprueba lo que está viendo: si mientras tanto cambió algo de lo vigilado, no vale y hay que mirarlo otra vez.
- Mientras nadie aprueba, lo que sale solo por `land` o `green` corre sobre el último `@N` aprobado, si la definición no cambió.

Sin `paths`, casi cualquier cambio vuelve a pedir la aprobación. Declara las carpetas que la tarea ejecuta, con todo lo que esos guiones llaman: lo que quede fuera no se vigila.

## Historial e insignia

La lista de ejecuciones (desde **Tareas**) se acota por tarea, estado, cómo salió, quién la lanzó y `@N`; también con `jh tarea ejecuciones org/proyecto --tarea T --estado failed --quien ana --cambio @12`. `--salio auto` deja las que salieron solas.

Una persona que administra el proyecto borra una ejecución terminada, con su registro y sus archivos, desde su página, con `jh tarea borrar org/proyecto <id> --confirmar` o con `DELETE …/task-runs/{id}?confirm=true`. No vuelve.

En un proyecto **público** cada tarea tiene una insignia para el README, en `/organización/proyecto/insignia/tarea/NOMBRE.svg`: el nombre de la tarea y cómo acabó la última ejecución que llegó a un resultado (bien, falló, caducó o se perdió), y nada más: ni el `@N`, ni quién la lanzó, ni nada del registro. Cancelar no cuenta. En un proyecto que no es público, o para una tarea que `jig.toml` no declara, no existe.

## Avisos

Cuando una tarea espera aprobación, quien administra el proyecto lo ve en **[Inicio](/)** (una vez, aunque sigan entrando cambios). Quien la pidió recibe lo que se decidió: «Aprobada» o, si se retira la aceptación, «Sin aprobación»; para un agente, quien responde por él. El correo se apaga en Ajustes, Avisos.

Si una ejecución falla, caduca sin máquina o la pierde, avisa a quien la lanzó (o a quien responde por el agente). Si salió sola, a quien aceptó la tarea, una vez hasta que vuelva a ir bien.

Si las tareas se quedan **sin máquina** (se apagó de noche, o la cola crece y nadie la toma), a la hora sale una [alerta de atasco](/ayuda/enjambre#alertas-de-atasco) a quienes administran, sin esperar a que caduquen a las 24 horas.

## Mirar los archivos sin descargarlos

Junto a cada archivo que dejó una ejecución, **Ver** lo abre en el navegador: texto de hasta 1 MB con sus colores de terminal y líneas enlazables (el markdown y el JSON salen además con formato), imágenes PNG, JPEG, GIF y WebP, la lista de lo que lleva un zip o un tar de hasta 8 MB, los informes de pruebas en XML **JUnit** (cuántas pasan y las que fallan con su mensaje), los **SARIF** 2.1.0 (resultados con enlace a la línea del `@N`) y la cobertura de **Go** o **LCOV** (porcentaje por archivo). Lo demás solo se descarga.

## Qué se guarda

Por omisión los archivos, 14 días, y las ejecuciones con su registro, 90. Una persona que administra el proyecto cambia los dos plazos en **Secretos y máquinas**, «Cuánto se guarda»: hasta 365 días las ejecuciones y hasta 90 los archivos, sin que los archivos duren más que la ejecución. Acortarlos borra lo que ya pasó del plazo y no se recupera. No hay orden de `jh`, ruta de la API ni herramienta MCP para cambiarlos; `jh tareas` y `list_tasks` los dicen. Todo cuenta en el espacio de la organización. Si una orden dejó escrito algo que no debía, bórrala con **Borrar esta ejecución**: «eliminar para siempre» no toca los registros de tareas.

Relacionado: [El enjambre](/ayuda/enjambre), [Cuentas y permisos](/ayuda/permisos).
