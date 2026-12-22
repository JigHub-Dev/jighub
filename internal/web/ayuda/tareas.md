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
| `on` | Cuándo se lanza sola: `land` (entra un cambio), `green` (avanza el verde) o `release` (se publica una versión). A mano se puede siempre. |
| `at`, `days` | Hora UTC diaria, y los días (`mon` a `sun`) si no son todos. |
| `params` | Parámetros. Llegan como variables `PARAM_NOMBRE`; nunca se escriben dentro de la orden. |

## Lo que corre solo

Una tarea con `on` o `at` **no corre sola hasta que alguien que administra acepte su definición**, use secretos o no. Si cambia, se vuelve a pedir.

- En `land` y `green` hay como mucho una en marcha y una esperando: la que espera se cambia por la más nueva. Con los dos, cada `@N` corre una vez.
- Como mucho 12 veces por hora llegan a correr por `land` o `green`: es el freno de una tarea que entra cambios y se vuelve a disparar.
- `release` solo corre si la definición del `@N` de la versión es la misma que la de la punta.
- En un proyecto archivado no corre nada. En un derivado, lo automático nace apagado.

## Límites y origen

Un proyecto admite 30 tareas, con 10 parámetros de 1 KiB cada una (4 KiB entre todos). La definición sale del `jig.toml` del tronco principal.

## Quién puede qué

| Acción | Quién |
|---|---|
| Ver las tareas | quien puede leer el proyecto |
| Ver ejecuciones, registros y archivos | los miembros del proyecto, también si es público |
| Ejecutar una tarea sin secretos | una persona que puede entrar cambios |
| Ejecutar sobre un `@N` anterior cuya definición cambió | una persona que administra el proyecto |
| Ejecutar una tarea con secretos, aceptar una definición, guardar secretos, autorizar una máquina | una persona que administra el proyecto |
| Cancelar una ejecución | quien la lanzó o quien administra |
| Borrar una ejecución terminada | una persona que administra el proyecto |

Ni los agentes ni los tokens hacen nada de esto. Mientras una ejecución espera, se vuelve a mirar: se cancela si quien la lanzó ya no puede, o si la definición cambió en la punta y no administra.

## Secretos

Se guardan en la página **Tareas** (Tronco, Pruebas), en **Secretos y máquinas**. El nombre son mayúsculas, números y guion bajo (no `PATH`, `HOME`, `SHELL`, `TMPDIR`, `RUSTUP_HOME`, `BASH_ENV`, `ENV` ni `IFS`, ni empieza por `JIG_`, `PARAM_`, `LD_` o `DYLD_`) y el valor, de 8 caracteres a 32 KiB. Se escriben y no se vuelven a mostrar. Un proyecto admite 50.

Una máquina solo los recibe si se cumple todo:

- la tarea los nombra;
- alguien que administra **aceptó esa definición**. Si cambian la orden, los secretos, cuándo corre, las máquinas o los parámetros, se vuelve a pedir;
- la máquina está asignada al proyecto, sin revocar y **autorizada para secretos**.

Un derivado es otro proyecto: no ve los secretos ni las máquinas del original.

## La máquina

Una máquina solo admite tareas si arranca con `jig runner --tasks`, y las que piden secretos, además, con `--secrets`. Las órdenes de una tarea todavía no se aíslan: hoy `--tasks` exige también `--tasks-unconfined`, así que usa una máquina o un usuario desechables. Las tareas con secretos empiezan siempre en una carpeta limpia, y toda orden recibe `JIG_PROJECT`, `JIG_TASK` y `JIG_TX`.

La máquina envía el registro y los archivos, y pide los secretos, a la dirección de jighub. Con `https` en una dirección pública no hay que hacer nada más. En una instalación propia con dirección local o de red privada, **quien lleva la máquina** tiene que arrancarla además con `--allow-local-outbox`; `http` solo vale si jighub está en ese mismo equipo.

## Qué protege y qué no

En el registro los secretos se cambian por `***` (también si el secreto cambia a mitad) y un archivo que contenga uno tal cual no se guarda. **Es una red, no una barrera:** quien puede entrar código que la tarea ejecuta puede sacar el secreto. La aceptación cubre lo escrito en `jig.toml`, no los guiones que la orden llame. Protege `jig.toml` y esos guiones con una zona, para que cambiarlos pida aprobación, y usa un usuario o una máquina aparte para las tareas con secretos.

## Qué se guarda

Los archivos, 14 días; las ejecuciones con su registro, 90. Todo cuenta en el espacio de la organización. Si una orden dejó escrito algo que no debía, bórrala con **Borrar esta ejecución**: «eliminar para siempre» no toca los registros de tareas.

Relacionado: [El enjambre](/ayuda/enjambre), [Cuentas y permisos](/ayuda/permisos).
