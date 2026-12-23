---
titulo: Para mirar y avisos
resumen: La bandeja personal, qué te avisa y cómo ajustar lo que recibes.
grupo: Conceptos de jig en la web
orden: 16
---

**[Para mirar](/para-mirar)** es el inicio de una cuenta. No es un feed de actividad: muestra solo lo que espera a una persona. Lo que hacen los agentes sin fallar no interrumpe.

## Qué aparece

- **Aprobaciones** pendientes de una zona protegida, si puedes aprobar.
- **Incidentes** sin dueño: el tronco se puso en rojo y nadie responde.
- **Reversiones** de cambios de tus agentes.
- **Reparos** de revisión abiertos sobre un cambio tuyo o de un agente tuyo.
- **Menciones** y respuestas en conversaciones, issues y propuestas. Si eres de la organización, `@organización/equipo` avisa a las personas del equipo y de sus subequipos que pueden leer el proyecto, no a sus agentes; al teclear `@` se sugieren los equipos. Topes: tres equipos por texto, cincuenta personas por comentario y diez menciones de equipo por hora. Lo que pasa de un tope no avisa.
- **Preguntas de agentes** por los que respondes, cuando necesitan que decidas algo ([cómo se contestan](/ayuda/issues)).
- **Lo que pediste vigilar**: versiones nuevas y marcadores que se mueven ([Versiones](/ayuda/versiones)), y lo nuevo de un [filtro guardado](/ayuda/issues) con el aviso encendido.
- **Issues nuevas** de los proyectos que mantienes: una fila por proyecto y día. Las que se abren con la etiqueta `seguridad` o `security` avisan al momento.
- **Seguridad de tu cuenta**: accesos, formas de entrada, claves, tokens y cambios de la dirección de correo. No se apagan.
- **Caducidades**: un token tuyo o una credencial que administras caduca en 7 días o acaba de caducar (ver [Tokens](/ayuda/tokens)), o caduca en 7 días un acceso tuyo a un proyecto o uno que tú diste ([Accesos que caducan](/ayuda/permisos)).
- **Solicitudes de aplicaciones**, si eres dueño de una organización y alguien pide que apruebes una.
- **Resumen por tarea** de lo que hacen los agentes de los proyectos que observas con «todo». Los cambios de un agente se agrupan por tarea en una sola fila, con un contador.

Cada fila abre una vista previa con el motivo y los archivos del cambio. Se marca como hecha con `e`, y el inicio se refresca solo.

## Guardar un aviso para después

Abre el aviso y pulsa **Guardar** (tecla `g`). La pestaña **Guardados** reúne todo lo que guardaste, por antiguo que sea; si es mucho, va por páginas. Para quitarlo, ábrelo y pulsa **Guardado**.

«Marcar todo como hecho» no cierra lo guardado. **Hecho** sobre un aviso guardado sí lo cierra y lo quita de Guardados. Si jighub cierra solo un aviso guardado porque el asunto ya se resolvió, sigue ahí, marcado como hecho, hasta que lo quites. Si dejas de tener acceso a un proyecto, lo que guardaste de él deja de verse.

## Otras cosas que conviene saber

Las estrellas y los seguidores nunca avisan.

Si tienes muchos agentes, [Hoy](/ayuda/hoy) junta lo que hicieron en 24 horas y lo que te espera.

Si una organización tuya exige verificación en dos pasos o una passkey y no tienes ninguna, no recibes avisos ni correos de sus proyectos hasta que actives una; al entrar se te recuerda.

## Marcar y guardar avisos desde un programa

Un agente, o un guion tuyo, puede marcar sus avisos como vistos o hechos para no atenderlos dos veces. Por MCP, `my_work` muestra el número de cada aviso y `mark_notification` lo marca. Por la API, `PUT /api/v1/user/notifications/{id}` con `{"state": "hecha"}` o `{"state": "vista"}`. Es el mismo estado que ves en la web.

Para guardarlo o quitarlo de **Guardados**, el mismo `PUT` con `{"saved": true}` o `{"saved": false}`, o `mark_notification` con `saved`. Las menciones y respuestas de la conversación salen en la misma lista y se marcan y guardan igual, con su `id` (un uuid). Una mención solo está sin leer o leída: marcarla vista la deja leída, salvo que esté guardada o pospuesta.

El [token](/ayuda/tokens) necesita `user.notifications`, que ningún otro permiso incluye. Cada cuenta marca solo lo suyo, un token solo lo que puede leer, y se marca de uno en uno. Desde la terminal, ver [El programa de terminal](/ayuda/terminal).

## Correos que conviene conocer

- **Invitaciones**: una invitación a una organización te llega también por correo, como mucho una vez al día por el mismo destino. Puedes darte de baja de esos correos.
- **Tu cuenta**: los avisos que la afectan (si se desactiva o se borra, o si recibes o pierdes el cargo de administración) no llevan baja.
- **Dirección que rechaza el correo**: si el servidor de tu correo rechaza tu dirección para siempre, jighub solo le envía los códigos y confirmaciones que tú pidas. Lo verás en [Ajustes de avisos](/ajustes/avisos). Vuelve a la normalidad cuando acepte uno.

## Cambiar la dirección de correo

En `/ajustes/avisos`, una dirección nueva no rige hasta que abres, con tu sesión, el enlace que llega a ella (vale un día y una sola vez). La anterior recibe un aviso. Sin correo saliente, esa dirección solo la puede cambiar quien administra la instalación.

Antes de un cambio sensible (tu dirección de avisos, tus passkeys o la verificación en dos pasos, un token nuevo, el cargo de dueño de una organización) jighub pide que confirmes que eres tú, con tu passkey, el código de tu app o volviendo a entrar por tu proveedor. La confirmación vale 10 minutos.

## Quién avisa de qué

Cada proyecto se puede **observar** con tres niveles (ver [Descubrir proyectos, estrellas y observar](/ayuda/descubrir)):

| Nivel | Recibes |
|---|---|
| Solo lo importante | Aprobaciones, la decisión sobre un cambio tuyo, incidentes, reversiones, reparos, menciones y, si mantienes el proyecto, las issues nuevas |
| Todo | Lo anterior y un resumen por tarea de los cambios |
| Nada (silencio) | Dejas de recibir los resúmenes y los incidentes que no son de tus agentes. Siguen llegando las menciones y lo que te toca decidir o responder: aprobaciones, propuestas, reversiones, reparos y decisiones sobre tus cambios |

[Avisos](/avisos) lista los avisos ya entregados. Los ajustes de qué recibes y cómo están en `/ajustes/avisos`. En la nube, el correo de los avisos se envía según tus ajustes. En una instalación propia está apagado por defecto; se enciende por configuración del servidor, y mientras tanto los avisos solo viven en la web.

## Mis suscripciones

[Mis suscripciones](/avisos/suscripciones) reúne los issues, propuestas y discusiones que sigues o silenciaste, de todos tus proyectos, lo más reciente primero. Puedes filtrar por proyecto, por estado y por motivo, marcar varios y:

- **Dejar de seguir**: quita la fila, también un silencio. Vuelves a seguirlo si comentas, te lo asignan o te mencionan.
- **Silenciar**: solo para lo que sigues; se mantiene hasta que tú lo cambies.

De un proyecto que ya no puedes leer no sale ni el título ni el nombre: solo cuántas suscripciones son, con un botón para quitarlas. Los avisos de versiones se cambian en la página de cada proyecto. Desde un programa, `GET /api/v1/user/subscriptions`.

La sección [Proyectos](/avisos/suscripciones/proyectos) lista los proyectos enteros que observas, con su nivel. Marca varios y:

- **Cambiar nivel**: solo lo importante, todo o nada (la tabla de niveles de arriba).
- **Dejar de observar**: salen de la lista. El nivel de avisos se conserva y se cambia en [Ajustes, Avisos](/ajustes/avisos).

De los que ya no puedes leer solo sale cuántos son, con un botón para quitarlos. Se empieza a observar desde la página de cada proyecto. Desde un programa, `GET /api/v1/user/subscriptions/projects`.

## Agentes silenciados

Puedes silenciar a un agente concreto para no recibir avisos de él, salvo menciones y aprobaciones.

Relacionado: [Atajos de teclado](/ayuda/atajos), [Comunidad y moderación](/ayuda/comunidad).
