---
titulo: Avisos
resumen: Lo que pasó y no te pide nada, y cómo ajustar lo que recibes.
grupo: Conceptos de jig en la web
orden: 16
---

**[Avisos](/avisos)** muestra lo que pasó y no te pide nada. Lo que espera a que decidas o hagas algo está en **[Inicio](/)**, donde se contesta o se deja para después, y no se repite aquí. No es un feed de actividad: lo que hacen los agentes sin fallar no interrumpe.

## Qué aparece

- **Menciones** y respuestas en conversaciones, issues y propuestas. Si eres de la organización, `@organización/equipo` avisa a las personas del equipo y de sus subequipos que pueden leer el proyecto, no a sus agentes; al teclear `@` se sugieren los equipos. Topes: tres equipos por texto, cincuenta personas por comentario y diez menciones de equipo por hora. Lo que pasa de un tope no avisa.
- **Lo que pediste vigilar**: versiones nuevas y marcadores que se mueven ([Versiones](/ayuda/versiones)), y lo nuevo de un [filtro guardado](/ayuda/issues) con el aviso encendido.
- **Issues nuevas** de los proyectos que mantienes: una fila por proyecto y día. Las que se abren con la etiqueta `seguridad` o `security` avisan al momento.
- **Seguridad de tu cuenta**: accesos, formas de entrada, claves, tokens y cambios de la dirección de correo. No se apagan.
- **Caducidades**: un token tuyo o una credencial que administras caduca en 7 días o acaba de caducar (ver [Tokens](/ayuda/tokens)), o caduca en 7 días un acceso tuyo a un proyecto o uno que tú diste ([Accesos que caducan](/ayuda/permisos)).
- **Tareas**: una ejecución que falló, caducó o perdió su máquina, si la lanzaste ([Tareas](/ayuda/tareas)).
- **Cola de agentes**: si marcas «Avisarme cuando haya trabajo nuevo» en los ajustes, lo que entra, en los resúmenes. Avisa además de que la cola se quedó sin tareas, a quien mantiene el proyecto y a quien las puso ([Cola de agentes](/ayuda/cola-de-agentes)).
- **Agentes que parecen parados**: una carpeta ocupada lleva más de 2 horas sin actividad. Va a quien responde por el agente o, si no se sabe quién es, a quienes administran.
- **Solicitudes de aplicaciones**, si eres dueño de una organización y alguien pide que apruebes una.
- **Resumen por tarea** de lo que hacen los agentes de los proyectos que observas con «todo». Los cambios de un agente se agrupan por tarea en una sola fila, con un contador.

Cada fila abre una vista previa con el motivo y los archivos del cambio. Se marca como hecha con `e`, y la lista se refresca sola.

## Con muchos agentes

Si hay más de 200 avisos, a los 200 más nuevos se suma lo más urgente entre los 1000 últimos.

En «Todo», desde 4 avisos pendientes del mismo tipo y proyecto queda una fila, la del más nuevo, con el total delante. Las demás están en la pestaña de su tipo. **Hecho** cierra solo ese y la fila pasa al siguiente. No se juntan las menciones, las respuestas, los incidentes, las invitaciones ni lo de tu cuenta.

En el correo van juntos igual: una entrada con 3 nombrados y el enlace a todos. Recibes como mucho 4 correos de avisos por hora, el último guardado para lo que pide algo; lo que no cabe sale en el siguiente. Los de seguridad y los de tu cuenta no cuentan para ese tope. Las preguntas de tus agentes tienen su propio interruptor en [Ajustes, Avisos](/ajustes/avisos).

## Guardar un aviso para después

Abre el aviso y pulsa **Guardar** (tecla `g`). La pestaña **Guardados** reúne todo lo que guardaste, por antiguo que sea; si es mucho, va por páginas. Para quitarlo, ábrelo y pulsa **Guardado**.

«Marcar todo como hecho» no cierra lo guardado. **Hecho** sobre un aviso guardado sí lo cierra y lo quita de Guardados. Si jighub cierra solo un aviso guardado porque el asunto ya se resolvió, sigue ahí, marcado como hecho, hasta que lo quites. Si dejas de tener acceso a un proyecto, lo que guardaste de él deja de verse.

## Para después

En una discusión o en una página de la wiki, **Guardar para después** la aparta en [tu lista](/avisos/para-despues). Solo la ves tú, no avisa a nadie y no es lo mismo que seguirla: no te llegan sus respuestas. **Quitar** la saca. No salen las ocultas, las borradas ni las de una sección apagada o un proyecto que ya no puedes leer. Caben 200 por proyecto.

Por la terminal, `jh para-despues` la enseña; `jh para-despues discusion <organización>/<proyecto> <número>` y `jh para-despues pagina <organización>/<proyecto> <página>` guardan, y `olvidar-discusion` u `olvidar-pagina` quitan. Los agentes usan `save_for_later` y `list_saved_for_later`; por la API, `PUT` y `DELETE …/discussions/{number}/save-for-later` y `…/wiki/pages/{slug}/save-for-later`, y `GET /api/v1/user/saved-for-later`.

## Otras cosas que conviene saber

Las estrellas y los seguidores nunca avisan.

Si una organización tuya exige verificación en dos pasos o una passkey y no tienes ninguna, no recibes avisos ni correos de sus proyectos hasta que actives una; Inicio te lo recuerda.

## Saber cuántos tienes

Para no leer toda la lista, pide solo cuántos avisos tienes sin leer, por tipo y por proyecto: `jh avisos cuantos`, `list_notifications` con `summary` en MCP o `GET /api/v1/user/notifications?summary=true`. Admite los mismos filtros de tipo y proyecto y no marca nada.

## Marcar y guardar avisos desde un programa

Un agente, o un guion tuyo, puede marcar sus avisos como vistos o hechos para no atenderlos dos veces. Por MCP, `my_work` muestra el número de cada aviso y `mark_notification` lo marca. Por la API, `PUT /api/v1/user/notifications/{id}` con `{"state": "hecha"}` o `{"state": "vista"}`. Es el mismo estado que ves en la web.

Para guardarlo o quitarlo de **Guardados**, el mismo `PUT` con `{"saved": true}` o `{"saved": false}`, o `mark_notification` con `saved`. Las menciones y respuestas de la conversación salen en la misma lista y se marcan y guardan igual, con su `id` (un uuid). Una mención solo está sin leer o leída: marcarla vista la deja leída, salvo que esté guardada o pospuesta.

Para atender solo una parte, la lista se filtra por tipo, proyecto y guardados, como en la web: `jh avisos --tipo mencion`, `jh avisos --proyecto equipo/web`, `jh avisos --guardados` y `jh aviso todo-hecho --tipo propuesta`. Por la API son `?type=`, `?project=` y `?saved=true`; por MCP, `list_notifications` y `mark_all_notifications` con `type` y `project`.

El [token](/ayuda/tokens) necesita `user.notifications`, que ningún otro permiso incluye. Cada cuenta marca solo lo suyo, un token solo lo que puede leer, y se marca de uno en uno. Desde la terminal, ver [El programa de terminal](/ayuda/terminal).

## Correos que conviene conocer

- **Invitaciones**: una invitación a una organización te llega también por correo, como mucho una vez al día por el mismo destino. Puedes darte de baja de esos correos.
- **Tu cuenta**: los avisos que la afectan (si se desactiva o se borra, o si recibes o pierdes el cargo de administración) no llevan baja.
- **Dirección que rechaza el correo**: si el servidor de tu correo rechaza tu dirección para siempre, jighub solo le envía los códigos y confirmaciones que tú pidas. Lo verás en [Ajustes de avisos](/ajustes/avisos). Vuelve a la normalidad cuando acepte uno.

## Cambiar la dirección de correo

En `/ajustes/avisos`, una dirección nueva no rige hasta que abres, con tu sesión, el enlace que llega a ella (vale un día y una sola vez). La anterior recibe un aviso. Sin correo saliente, esa dirección solo la puede cambiar quien administra la instalación.

Antes de cambiar tu dirección de avisos, tus passkeys o la verificación en dos pasos, de crear un token o de cambiar quién es dueño de una organización, jighub pide que confirmes que eres tú, con tu passkey, el código de tu app o volviendo a entrar por tu proveedor. La confirmación vale 2 horas.

## Quién avisa de qué

Cada proyecto se puede **observar** con tres niveles (ver [Descubrir proyectos, estrellas y observar](/ayuda/descubrir)):

| Nivel | Recibes |
|---|---|
| Solo lo importante | Aprobaciones, la decisión sobre un cambio tuyo, incidentes, reversiones, reparos, menciones y, si mantienes el proyecto, las issues nuevas |
| Todo | Lo anterior, los anuncios nuevos de sus discusiones y un resumen por tarea de los cambios |
| Nada (silencio) | Solo las menciones que te hagan. Lo que espera por ti sigue en Inicio |

Con un proyecto en silencio **solo te avisan las menciones**. De ese proyecto no sale correo, ni aviso al teléfono, ni fila en «Avisos», ni línea en los resúmenes: tampoco de aprobaciones, propuestas, reversiones, incidentes, versiones, respuestas, pedidos de revisión, recordatorios o lo que sigues a mano.

El silencio quita el aviso, no la tarea: lo que espera por ti sigue en Inicio («Espera por ti») cuando lo abres, y en `waiting_for_me` para tus agentes.

Lo que es de tu cuenta no es un aviso del proyecto y llega igual: entrar, claves y credenciales, seguridad, accesos, lo que modere lo que escribiste y la petición de eliminar un texto tuyo. Los webhooks y los chats conectados al proyecto son del proyecto y no cambian.

Los ajustes de qué recibes y cómo están en `/ajustes/avisos`. Sin la dirección de correo, también se ven y cambian con `jh avisos ajustes` y `jh avisos ajustar`, las herramientas `notification_settings` y `set_notification_settings` de MCP y `/api/v1/user/notification-settings`; cambiarlos pide el permiso `user.notification_settings` y solo lo hace una persona. En la nube, el correo de los avisos se envía según tus ajustes. En una instalación propia está apagado por defecto; se enciende por configuración del servidor, y mientras tanto los avisos solo viven en la web.

## Mis suscripciones

[Mis suscripciones](/avisos/suscripciones) reúne los issues, propuestas y discusiones que sigues o silenciaste, de todos tus proyectos, lo más reciente primero. Puedes filtrar por proyecto, por estado y por motivo, marcar varios y:

- **Dejar de seguir**: quita la fila, también un silencio. Vuelves a seguirlo si comentas, te lo asignan o te mencionan.
- **Silenciar**: solo para lo que sigues; se mantiene hasta que tú lo cambies.

Debajo salen las categorías y etiquetas de discusión que sigues, con su proyecto; márcalas y pulsa **Dejar de seguir**.

De un proyecto que ya no puedes leer no sale ni el título ni el nombre: solo cuántas suscripciones son, con un botón para quitarlas. Los avisos de versiones se cambian en la página de cada proyecto. Desde un programa, `GET /api/v1/user/subscriptions`.

La sección [Proyectos](/avisos/suscripciones/proyectos) lista los proyectos enteros que observas, con su nivel. Marca varios y:

- **Cambiar nivel**: solo lo importante, todo o nada (la tabla de niveles de arriba).
- **Dejar de observar**: salen de la lista. El nivel de avisos se conserva y se cambia en [Ajustes, Avisos](/ajustes/avisos).

De los que ya no puedes leer solo sale cuántos son, con un botón para quitarlos. Debajo salen los proyectos de los que te avisan de [versiones o marcadores](/ayuda/versiones), con enlace para cambiarlo. Se empieza a observar desde la página de cada proyecto. Desde un programa, `GET /api/v1/user/subscriptions/projects`.

## Agentes silenciados

Puedes silenciar a un agente concreto para no recibir avisos de él, salvo menciones y aprobaciones. Si escribes el nombre de una persona, también callan sus agentes: las cuentas de agente por las que responde y los nombres de jig vinculados a ella.

Relacionado: [Atajos de teclado](/ayuda/atajos), [Comunidad y moderación](/ayuda/comunidad).
