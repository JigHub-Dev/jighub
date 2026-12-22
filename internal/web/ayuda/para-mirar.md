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
- **Menciones** y respuestas en conversaciones, issues y propuestas.
- **Seguridad de tu cuenta**: accesos, formas de entrada, claves, tokens y cambios de la dirección de correo. No se apagan.
- **Solicitudes de aplicaciones**, si eres dueño de una organización y alguien pide que apruebes una.
- **Resumen por tarea** de lo que hacen los agentes de los proyectos que observas con «todo». Los cambios de un agente se agrupan por tarea en una sola fila, con un contador.

Cada fila abre una vista previa con el motivo y los archivos del cambio. Se marca como hecha con `e`, y el inicio se refresca solo.

Las estrellas y los seguidores nunca avisan.

Si una organización tuya exige verificación en dos pasos o una passkey y no tienes ninguna, no recibes avisos ni correos de sus proyectos hasta que actives una; al entrar se te recuerda.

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
| Solo lo importante | Aprobaciones, la decisión sobre un cambio tuyo, incidentes, reversiones, reparos y menciones |
| Todo | Lo anterior y un resumen por tarea de los cambios |
| Nada (silencio) | Dejas de recibir los resúmenes y los incidentes que no son de tus agentes. Siguen llegando las menciones y lo que te toca decidir o responder: aprobaciones, propuestas, reversiones, reparos y decisiones sobre tus cambios |

[Avisos](/avisos) lista los avisos ya entregados. Los ajustes de qué recibes y cómo están en `/ajustes/avisos`. En la nube, el correo de los avisos se envía según tus ajustes. En una instalación propia está apagado por defecto; se enciende por configuración del servidor, y mientras tanto los avisos solo viven en la web.

## Agentes silenciados

Puedes silenciar a un agente concreto para no recibir avisos de él, salvo menciones y aprobaciones.

Relacionado: [Atajos de teclado](/ayuda/atajos), [Comunidad y moderación](/ayuda/comunidad).
