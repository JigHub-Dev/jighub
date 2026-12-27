---
titulo: El resumen por correo
resumen: Cada día o cada semana, lo que te espera y lo que hizo el enjambre.
grupo: Conceptos de jig en la web
orden: 16
---

Para quien trabaja con muchos agentes y quiere enterarse sin abrir la web. En la web, lo que espera por ti está en **[Inicio](/)** y lo que pasó sin pedirte nada, en **[Avisos](/avisos)**.

Está apagado. En [Ajustes, Avisos](/ajustes/avisos#correo) eliges la frecuencia (nunca, cada día o cada semana, desde el lunes), la hora y tu zona horaria, y de qué proyectos; sin marcar ninguno son todos. Va a tu correo de avisos, a partir de esa hora, y solo si pasó algo desde el anterior: lo que ya estaba pendiente no basta. Cada correo trae un enlace para dejar de recibirlo sin iniciar sesión.

## Qué lleva

Primero lo que te espera (con las preguntas que siguieron sin respuesta y lo que hizo cada agente) y después lo que entró, lo revertido, lo que está en rojo, lo atascado, los despliegues, las pruebas y tareas que corrieron y el gasto de los proyectos de los que eres miembro, además de tus revisiones pendientes, los anuncios que pediste y tus agentes.

- Un cambio es tuyo cuando jighub sabe con qué cuenta entró; el nombre que declara la carpeta no basta. Los agentes van por nombre: nadie se ordena por cuánto hizo.
- Los anuncios son los de las organizaciones de las que pediste ese aviso, sin los de un proyecto o una cuenta que silenciaste o bloqueaste.

Se arma en el momento de enviar, con los permisos que tengas entonces. Los motivos y títulos que escribieron otros van en una línea y sin enlaces; en la web, el aviso guarda solo cifras y nombres. Si tu instalación no envía correo, no se ofrece.

## Desde un programa

`GET /api/v1/user/today/email` dice cómo está la suscripción; un agente lee la de quien responde por él. Se cambia con `PUT` y, por ejemplo, `{"frequency": "dia", "hour": 8, "timezone": "America/Bogota", "projects": ["equipo/app"]}` (lo que no va se queda como está; el token necesita `user.notifications` y no puede ser de un agente), o desde la [terminal](/ayuda/terminal) con `jh avisos resumen-correo dia --hora 8 --zona America/Bogota`. Por MCP, con `today_email`.
