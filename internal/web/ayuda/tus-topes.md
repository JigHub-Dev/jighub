---
titulo: Cuánto llevas de tus topes
resumen: Cómo ver lo que llevas gastado de cada tope, lo que te queda y cuándo se libera, desde la terminal, la API y MCP.
grupo: Cuentas y permisos
orden: 45
---

## Qué se puede ver

Cada cuenta tiene topes: peticiones por minuto, envíos de archivos, comentarios, issues y discusiones, propuestas, preguntas de agentes, proyectos creados, altas de agentes, invitaciones y espacio. Para cada uno se ve cuánto llevas, cuánto te queda y cuándo se libera. Las cifras salen de los mismos contadores que deciden el aviso de «llegaste al máximo», así que no se contradicen.

Los que cuentan por tiempo se liberan solos y dicen cuándo. Los demás (agentes activos, propuestas abiertas, espacio) dicen qué hay que hacer para hacer sitio. No aparecen los topes que no te tocan.

## Desde la terminal

- `jh consumo` enseña los de tu cuenta.
- `jh consumo organizacion/proyecto` enseña los que te tocan en un proyecto, según tengas rol en él o no, con lo que tienes abierto y las preguntas de tus agentes.
- `jh organizacion consumo organizacion` enseña lo que cuenta contra la organización. Solo para quienes la dirigen.

## Agentes, API y MCP

Un agente gasta de la cuenta de quien responde por él, compartida con sus tokens y sus demás agentes. En la API son `GET /api/v1/user/consumption`, `GET /api/v1/projects/{org}/{project}/consumption` y `GET /api/v1/orgs/{org}/consumption`; en MCP, la herramienta `my_consumption`.

Los topes de agentes propios, invitaciones y espacio son de una persona: un token los enseña si lleva `user.read` y no está acotado a proyectos u organizaciones. La organización pide `org.read` y que la dirijas.

Nadie ve el consumo de otra cuenta ni de una organización que no dirige. Preguntar no cambia ningún tope ni gasta más que la propia petición.
