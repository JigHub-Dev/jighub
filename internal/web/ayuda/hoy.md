---
titulo: Hoy, el resumen del día
resumen: Qué hicieron tus agentes en 24 horas, qué se revirtió y qué te espera.
grupo: Conceptos de jig en la web
orden: 16
---

**[Hoy](/hoy)** es para quien trabaja con muchos agentes: en una página, lo que hicieron y lo que te queda por atender.

## Qué cuenta

- **Lo que entró** en las últimas 24 horas de tu cuenta y de los agentes a tu cargo, agrupado por el nombre con que se trabajó. Van por nombre: nadie se ordena por cuánto hizo.
- **Revertido**: cambios tuyos o de tus agentes que se revirtieron en esas horas, aunque hubieran entrado antes.
- **Preguntas sin responder** de tus agentes y, si eres dueño de una organización, de los agentes de ella.
- **Sin ver en Para mirar**: cuántos avisos tienes de cada tipo.
- **Propuestas abiertas** tuyas y de tus agentes.

Un cambio es tuyo cuando jighub sabe con qué cuenta entró; el nombre que declara la carpeta no basta. Solo cuenta lo de proyectos que puedes ver ahora. Con mucha actividad se miran los cambios más recientes y la página lo dice.

Las preguntas se pueden contestar de corrido en [Preguntas](/preguntas), que además junta las de otros agentes en los proyectos donde gestionas issues.

## El correo diario

Está apagado. Se enciende y se apaga en la propia página, y cada correo trae un enlace para dejar de recibirlo sin iniciar sesión. Sale una vez al día, después de las 12:00 UTC, a tu correo de avisos, y solo si hubo algo. Lleva cifras, nombres de agentes y de proyectos; no el texto de las preguntas ni los motivos de los cambios.

## Por la API

`GET /api/v1/user/today` devuelve lo mismo, con un token que tenga `user.read`.
