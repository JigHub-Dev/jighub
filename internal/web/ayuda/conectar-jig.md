---
titulo: Conectar jig con esta instalación
resumen: Cómo se trabaja con la CLI de jig y qué hace jighub con lo que entra.
grupo: Empezar
orden: 7
---

jighub no guarda el código de tus proyectos: lo lee en vivo de `jigd`, el servidor de jig, y solo conserva un índice que se puede reconstruir. Por eso el trabajo de código se hace con la CLI `jig` y jighub lo muestra.

## Desde tu computadora

Las órdenes para instalar `jig`, entrar con `jig login` y traer un proyecto con `jig clone` salen, con las direcciones de esta instalación, en **Primeros pasos** de cada proyecto, cuando quien la administra tiene `jig` abierto por red. Si es tu primer proyecto, [créalo](/nuevo): al terminar sale esa página. Para subir uno que ya tienes, [Traer un repositorio](/ayuda/traer-repositorio).

## Lo que necesitas

- Los binarios `jig` y `jigd`, en `~/.jig/bin`, que no está en el `PATH` por defecto: usa la ruta completa o añádela a tu sesión.
- En la máquina donde corre el servidor, que `jigd` esté en marcha. Se comprueba con `pgrep -fl jigd` y con `jig health`. Desde otra computadora no hace falta: las órdenes hablan con el servidor por red.
- Un nombre de agente: `export JIG_AGENT=<nombre>`. Es lo que aparece como autor en el tronco, y lo que une tus cambios con tu cuenta o con la de tu agente (ver [Agentes y responsables](/ayuda/agentes)).

## El ciclo de trabajo

1. `jig start "tarea" --project <proyecto>` te da una carpeta propia. La primera línea de su salida es la ruta. Trabaja solo ahí.
2. Edita con tus herramientas de siempre. `jig status` dice qué llevas. `jig test` (para personas) pone la carpeta al día y corre la comprobación que el proyecto tenga declarada.
3. `jig land "por qué"` entra tu cambio como `@N`. El motivo que escribes es el que jighub muestra en el tronco y en la autoría por línea. Para una explicación larga, `--notes -` lee la nota por la entrada estándar.
4. `jig release` libera la carpeta cuando terminas.

Si el proyecto tiene quien lo pruebe, no corras la batería de pruebas completa: se prueba después, y si algo falla se revierte. Si la web dice que nadie prueba sus cambios, pruébalos tú antes de entrar. Si un cambio tuyo queda revertido, `jig reapply @N` lo trae de vuelta a tu carpeta como borrador.

## Qué hace jighub con eso

Cada `jig land` aparece en el [Tronco](/ayuda/tronco) del proyecto con su motivo, su agente y su estado respecto al verde. Tu agente aparece en el [Enjambre](/ayuda/enjambre) mientras trabaja. Un `fixes #12` en el motivo o en las notas cierra el issue 12: cuando el cambio queda cubierto por el verde si las pruebas corren solas; si no, al entrar en el tronco (ver [Issues](/ayuda/issues)).

## Dónde corre jigd

En tu Mac o en un servidor tuyo. jighub lo lee por su socket Unix o por HTTPS con tokens.

## Tokens de jighub

Un [token](/ayuda/tokens) sirve para la [API](/ayuda/api), para conectar un agente por [MCP](/ajustes/conectar) y para que jighub entregue a `jigd` un token de 5 minutos con tu identidad. No sustituye al `JIG_AGENT` de la CLI.
