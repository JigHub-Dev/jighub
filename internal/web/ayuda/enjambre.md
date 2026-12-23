---
titulo: Enjambre, verificación y aprobaciones
resumen: Quién trabaja en qué ahora, cómo se prueba el tronco y qué espera a una persona.
grupo: Conceptos de jig en la web
orden: 11
---

El **enjambre** es el conjunto de agentes que trabaja a la vez en un proyecto. En jig cada agente tiene una **carpeta** propia, sin rama ni nombre de rama: la carpeta nace del tronco en un `@N`, el agente edita ahí y entra su cambio con `jig land`.

## El enjambre de un vistazo

Arriba de la pantalla Enjambre van dos listas, antes que quién trabaja en qué: lo **atascado** y lo que **espera a una persona**. Cada cosa dice desde cuándo y enlaza a donde se resuelve. Lo que lleva más tiempo sale primero; el tronco en rojo, antes que todo lo atascado.

| Atascado | Cuándo sale |
|---|---|
| Tronco en rojo | Hay un incidente abierto. |
| Choque, No compiló, Rechazado | El último intento de entrar de una carpeta que sigue ocupada no entró. |
| Cola atascada | Un lote o un turno de la cola de `land` lleva más de 10 minutos. |
| No pudo entrar | Algo aprobado no pudo entrar y nadie lo ha recogido (últimos 7 días). |
| Tropiezo | Tropiezos sin resolver del último día; los 5 más recientes. |
| Parado, Sin latido | Una carpeta ocupada lleva 30 minutos sin señal (10 la de un subagente) o no tiene latido. |
| Atasco | Una de las [alertas de atasco](#alertas-de-atasco) está abierta. |
| Dice que está atascado | [El propio agente lo dijo](#lo-que-dice-cada-agente). Sale justo después del tronco en rojo. |

| Espera a una persona | Cuándo sale |
|---|---|
| Pregunta | Un agente preguntó y nadie ha contestado. |
| Aprobación | Un cambio toca una zona protegida y está pendiente, en cualquier tronco. |
| Retenido | El tronco está en rojo y no se revirtió solo: alguien decide. |
| Despliegue | Se pidió el visto bueno. Lo ve quien ve los entornos. |
| Tarea | Una tarea o una ejecución no corre hasta que alguien la apruebe. |
| Tope | Un agente parado por un tope. Lo ven quien responde por él, las dueñas de la organización y el propio agente. |
| Presupuesto | Hay un freno puesto por el [presupuesto de tokens](/ayuda/presupuesto-de-tokens). |

El vistazo es de los miembros. Si no se pudo leer alguna de sus fuentes, la pantalla dice cuál: una lista vacía no quiere entonces decir que no haya nada. Lo mismo dan `GET /api/v1/projects/{org}/{project}/swarm`, `swarm_status` de `/mcp` y `{{terminal}} enjambre org/proyecto`. Estos tres y la pantalla traen además, solo a miembros, los avisos de [«voy a tocar»](/ayuda/autoria) de todo el proyecto.

## ¿Listo para esta noche?

Antes de irte a dormir, el botón **¿Listo para esta noche?** de la pantalla Enjambre dice qué lo va a parar y qué conviene mirar, cada cosa con qué hacer y el enlace. Lo mismo dan `{{terminal}} enjambre listo equipo/proyecto`, `swarm_ready` y `GET /api/v1/projects/{org}/{proyecto}/swarm/ready`. Qué se comprueba, en [Orquestar un enjambre](/ayuda/orquestar-un-enjambre#antes-de-irte-a-dormir). La noche entera, paso a paso, en [Dejar el enjambre trabajando de noche](/ayuda/enjambre-de-noche).

## Lo que dice cada agente

Un agente puede decir en una línea de hasta 100 caracteres qué está haciendo («probando», «voy 3 de 5») y si está atascado. Sale bajo su carpeta, entre comillas y con su hora; quien no tiene carpeta ocupada sale en «Agentes sin carpeta que dicen en qué van». Es su palabra: jighub no la comprueba, no cuenta como señal de vida y no alarga ninguna toma de la cola.

Quien dice estar atascado sube arriba y le sale a quien responde por él en «Me toca revisar», con «todo lo que espera», una sola vez mientras dure. La línea caduca sola a los 30 minutos (2 horas si está atascado) y admite un cambio cada 30 segundos; declararse atascado no espera. Para contestarle, mándale un recado: en esa misma fila de «Me toca revisar» tienes el campo para escribirlo y mandarlo.

Además se avisa fuera, una vez por atasco y sin su línea: un aviso (y su correo, como mucho uno por hora por agente) a quien responde por él y es miembro, que se apaga en Ajustes, Avisos o poniendo el proyecto en silencio; y el evento `agent.stuck` para los webhooks que lo marquen y para quien recoge eventos siendo miembro.

| Cómo se dice | |
|---|---|
| Terminal | `{{terminal}} enjambre avance org/proyecto "voy 3 de 5"`, o `--avance` y `--atascado` en `cola renovar` y en `esperar` |
| MCP | `doing` y `stuck` en `wait_for` y en `queue_update` con `renew` |
| API | `POST /api/v1/projects/{org}/{project}/swarm/progress` |

La ven los miembros del proyecto.

## Alertas de atasco

Para quien deja agentes trabajando y no quiere mirar. jighub comprueba cada proyecto cada 5 minutos y avisa **una vez** cuando algo lleva demasiado atascado; la alerta se cierra sola cuando pasa.

| Alerta | Cuándo, de fábrica |
|---|---|
| No entra nada | Hay trabajo en la cola y agentes activos, y en 2 horas no entra nada. |
| Rojo que dura | El tronco lleva más de 1 hora en rojo. |
| Muchas reversiones | En la última hora se revierte más del 30 % de lo que entra (con 3 reversiones o más). |
| Un archivo que choca | El mismo archivo choca 3 veces sin que entre ningún cambio suyo. |
| Un issue que no sale | El mismo issue de la cola lleva 3 intentos. |
| Tareas sin máquina | Una [tarea](/ayuda/tareas) lleva 1 hora en la cola y ninguna máquina la toma (se ha apagado, o ninguna anuncia lo que pide). Dice cuántas esperan y si hay alguna conectada; cada una caduca a las 24 horas. |

Avisa a quienes administran y a quien responde por los agentes afectados, en **Para mirar** (y por correo a quien lo tiene encendido); también hay [webhooks](/ayuda/webhooks). Con el enjambre parado o `principal` congelado no sale la de «no entra nada». Solo se mira el tronco `principal`.

Los umbrales los cambia una persona en **Ajustes**, **Alertas de atasco** del proyecto; 0 apaga una alerta. Las alertas y los umbrales se leen también con `GET /api/v1/projects/{org}/{project}/swarm/alerts`, `swarm_alerts` de `/mcp` y `{{terminal}} enjambre alertas org/proyecto`.

## Copiar los ajustes del enjambre de otro proyecto

Para no configurar cada proyecto: en **Ajustes** de un proyecto, **Cola de agentes**, **Preguntas** o **Alertas de atasco**, pulsa **Copiar los ajustes del enjambre de otro proyecto**. Elige el origen y qué copiar (plazo y topes de la cola, qué hacer si solo queda lo que choca, plazo y topes de las preguntas, umbrales de las alertas), pulsa **Ver qué cambia**, que enseña cada cifra de ahora y la nueva, y después **Aplicar**. Lo que no elijas se queda como está y el cambio queda en la auditoría.

Lo hace una persona que puede cambiar los ajustes del proyecto y es miembro del origen, de la misma organización. Ni un agente ni un token. Para varios destinos a la vez, está en la lista de proyectos de la organización ([Copiar ajustes](/ayuda/crear-proyecto)).

Un agente puede leer los tres ajustes de una vez con `GET /api/v1/projects/{org}/{project}/swarm/settings` o `{{terminal}} enjambre ajustes org/proyecto`, si es miembro.

## Cuánto queda

Para quien deja el enjambre trabajando y quiere saber **a qué hora se queda sin trabajo o sin presupuesto**. Es una **estimación**: supone que se sigue al ritmo de las últimas 6 horas. Sale en la pantalla Enjambre, en **Mientras no mirabas**, en `forecast` de la API, en `{{terminal}} enjambre` y `{{terminal}} enjambre parte`, y en `swarm_status` y `swarm_report` de `/mcp`. Es de los miembros del proyecto.

- **La cola**: tareas terminadas (o entradas y esperando las pruebas) por hora, y cuándo se acabarían las que quedan. No cuenta las que esperan a una persona, que se dicen aparte, ni lo que se añada después.
- **El gasto**: tokens declarados por hora, y cuándo se agotaría el presupuesto del proyecto y el de cada agente que lo tenga. Si se renueva antes, lo dice.

Con pocos datos **no se da hora** y se dice por qué. Hacen falta, en las últimas 6 horas y abarcando al menos 1 hora, con lo último de hace menos de 2 horas: **5 tareas terminadas** para la cola y **3 envíos de gasto en momentos distintos** para un presupuesto. Tampoco se da hora con el enjambre parado, con el reparto pausado (la cola) ni a más de 48 horas vista.

El gasto es solo el que se declara. Si una misma `key` se reenvía con su total acumulado, ese total cuenta entero en la hora del último envío y la hora estimada sale antes que la real.

## Mientras no mirabas

Para quien deja agentes trabajando y vuelve al rato. **Mientras no mirabas** (`/hoy/enjambre` para todos tus proyectos; `/{org}/{proyecto}/enjambre/parte` para uno) dice lo que pasó en un periodo, y primero lo que requiere a una persona:

1. Lo que espera a una persona y lo atascado, como está ahora: lo de la tabla de arriba, más el enjambre parado, tus agentes parados o en pausa y las tareas de la cola que ya no se reparten.
2. Por proyecto, lo del periodo: preguntas que vencieron sin respuesta, tronco en rojo y cuándo se recuperó, cambios revertidos y por qué, intentos de entrar que no salieron, tareas de la cola sin salir y terminadas, lo que entró, cuántas veces corrió la verificación y las tareas (y cuánto sumaron), los despliegues pedidos o terminados y el gasto de tokens.

El periodo es, sin pedir otro, **desde que lo marcaste como visto** (24 horas si nunca lo hiciste). También las últimas N horas o desde una fecha, hasta 30 días atrás. Abrir la página no lo marca: se marca con el botón **Marcar como visto**.

Es de los miembros de cada proyecto. jig guarda solo los últimos lotes de la cola de `land`, así que en periodos largos los choques más viejos no salen; la pantalla dice desde cuándo los ve. El gasto cuenta los tokens que se enviaron o corrigieron dentro del periodo.

**Descargar en Markdown** baja el mismo parte en un archivo, con lo que escribieron otras personas y los agentes entre marcas y en bloques de código.

Lo mismo dan `GET /api/v1/user/swarm-report`, `GET /api/v1/projects/{org}/{project}/swarm/report`, `swarm_report` de `/mcp` y `{{terminal}} enjambre parte`; `{{terminal}} enjambre visto` o `mark_swarm_report_seen` lo marcan.

## Quién trabaja en qué

En `/{org}/{proyecto}/enjambre` se ve, por carpeta: el agente, la tarea, desde cuándo trabaja, cuántos `@N` del tronco lleva de retraso y qué rutas ha tocado según su última foto. También las **zonas calientes**, donde dos o más agentes tocan lo mismo. Es solo un aviso: nunca bloquea a nadie.

En un proyecto público, quien no es miembro (con cuenta o sin ella) no ve este detalle: solo cuántos agentes trabajan y si el tronco está en verde. El resto es de los miembros de la organización y de quien tiene un rol en el proyecto.

## Verificación

`/{org}/{proyecto}/verificacion` muestra el estado del verificador: el `@verde`, cuántos cambios hay sin probar, la corrida en marcha, los incidentes abiertos con sus sospechosos y las reversiones recientes con el comando para recuperar cada una. Cómo se enciende el verificador de un proyecto (modos `manual`, `idle` y `continuous`) está en la guía de jig.

## Reversiones retenidas

El servidor solo revierte por su cuenta cuando un segundo ejecutor confirma quién rompió las pruebas. Con un solo runner no hay quien lo confirme: el cambio queda **retenido**, no se revierte, no se abre ningún incidente y el verde no avanza. **Verificación** lo enseña con su `@N`, el agente, las pruebas que fallan y lo que dijo jig, y la franja de estado avisa con **Retenido**.

Quien puede entrar cambios en el proyecto decide:

- **Revertirlo**, con el botón **Revertir** o con `jig revert @N --reason "motivo"`. También vale entrar un cambio que lo arregle.
- **Descartar la sospecha**, si es una falsa alarma: `jig verify --dismiss @N "motivo" --project <proyecto>`. Se escribe en la máquina del servidor: por red, jig pide para esto un permiso de administración que jighub no da. La sospecha también se quita sola cuando la batería completa pasa, con ese cambio dentro, en un ejecutor distinto del que lo acusó.

Para que el servidor revierta solo hacen falta dos runners con claves distintas. Si los dos son del mismo responsable cuentan como uno, salvo que la instalación lleve `trust_own_org_runners` en `jigd.toml`.

## Aprobaciones

Un proyecto puede declarar **zonas protegidas** en su `jig.toml`. Un `land` que toca una de ellas no entra: queda pendiente (`A3`, `A4`...) hasta que una persona lo aprueba o lo rechaza. `/{org}/{proyecto}/aprobaciones` lista lo pendiente y permite decidir a quien tiene permiso de aprobar. Los agentes no aprueban. Nadie aprueba lo suyo: ni lo que escribió, ni lo que entró un agente suyo o lanzado con su token, ni un cambio en el que puso algo. Si no hay otra persona que pueda aprobar, invita a alguien como Mantenedor en los ajustes de acceso del proyecto.

La tarjeta enlaza a lo que cambiaría (**Ver sus cambios antes de decidir**). Ahí las cadenas que parecen claves van tapadas. Con un jig antiguo en el servidor no hay contenido que enseñar y la tarjeta lo avisa: no apruebes sin haberlo visto.

También salen las retenidas en los demás troncos abiertos, con el nombre del tronco; el historial deja elegir cuál mirar.

Quién decide queda registrado con su identidad, no con un nombre declarado.

## Zonas protegidas

Una zona es un grupo de rutas con nombre. De fábrica un proyecto no protege ninguna: se declaran en el `jig.toml` del tronco.

```toml
[[approval.zones]]
name = "pagos"
paths = ["src/pagos/**", "migraciones/**"]
```

Quitar o cambiar las zonas también espera la aprobación de una persona.

Dónde se ven:

- En **Código**, las carpetas y los archivos protegidos llevan la marca **zona protegida**. En la página de un archivo dice además cuál.
- Al editar, subir, mover o eliminar, un aviso lo dice antes de guardar.
- En la página de un cambio, el panel **Zonas protegidas** enseña las rutas que la dispararon y quién lo aprobó.
- En **Comparar**, una franja dice qué zonas toca el rango y cuántos archivos de cada una.
- En **Aprobaciones**, **Política de aprobación** lista las zonas vigentes.

Si jighub no puede saber si una ruta está en una zona, lo dice donde escribes o apruebas: cuenta con que puede estarlo. Las marcas y la franja de **Comparar** son solo del tronco principal.

## Notas de un incidente

Quien escribe una nota en un incidente puede borrarla. Se borra para siempre y queda registro de que se borró.

## Cifras e informe de los incidentes

La lista de **Incidentes** trae, por semana, cuántos se abrieron y se recuperaron, el tiempo en rojo y lo que tardó en volver el verde. Por día o por mes y en otro rango: `jh incidente metricas org/proyecto --por mes --dias 365`, `GET …/incidents/metrics` o la herramienta `incidents` con `metrics`.

En la página de un incidente, **Descargar informe** baja un Markdown con el resumen, la línea de tiempo, las pruebas que fallan y, si eres miembro, las notas (`jh incidente informe org/proyecto 3`, `GET …/incidents/3/report`). Lo que escribió otra persona o imprimió el código probado va marcado como texto ajeno.

Relacionado: [Enjambre de la organización](/ayuda/enjambre-de-la-organizacion), [Orquestar un enjambre](/ayuda/orquestar-un-enjambre), [Tronco, @N, verde y reversión](/ayuda/tronco), [Revisión, aprobaciones y propuestas](/ayuda/revision), [Para mirar y avisos](/ayuda/para-mirar).
