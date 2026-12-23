---
titulo: Estado del servicio
resumen: La página que dice si jighub funciona y los incidentes que escribe quien lo administra.
grupo: Empezar
orden: 20
---

La página `/estado-del-servicio` se ve sin entrar. Dice si responden la web, el motor de código y los trabajos en segundo plano, los incidentes abiertos y los cerrados en los últimos 90 días. La comprobación se repite como mucho cada 30 segundos.

No enseña versiones, direcciones, mensajes de error, cuentas ni proyectos, ni quién escribió cada incidente.

## Seguirlo

- **Canal Atom**: `/estado-del-servicio/incidentes.atom` tiene una entrada por cada texto que se publica de un incidente. Si la página está retirada, no existe.
- **Por correo**, si la instalación puede enviarlo: escribe tu dirección en la página de estado y abre el enlace de confirmación que llega, que vale un día. Hasta que confirmes no quedas apuntado. La respuesta es la misma esté o no apuntada la dirección, y las peticiones tienen tope.
- **Baja**: cada correo trae un enlace que borra tu dirección, sin entrar. De ti solo se guarda la dirección que confirmaste.

Quien administra la instalación ve cuántas direcciones hay, no cuáles.

## Si administras la instalación

En **Administración, Estado**:

- **Publicar o retirar la página.** En una instalación propia empieza apagada; en la nube, publicada. Apagada, la dirección responde como si no existiera.
- **Abrir un incidente** con un título, la parte afectada y qué está pasando.
- **Publicar novedades** y **cerrarlo** cuando termine.

Cada cambio queda en la auditoría. Los textos son planos y los puede leer cualquiera: no pongas direcciones, nombres de máquinas ni datos de nadie. Con la instalación en solo lectura no se pueden escribir incidentes.

## Sin entrar en la web

- Desde la terminal: `jh instalacion estado` (con `publicar` o `retirar`) y `jh instalacion incidente abrir "Título" --texto "…" --parte web`,
  `jh instalacion incidente nota <id> --texto "…"` y `jh instalacion incidente cerrar <id>`.
- Para agentes: las herramientas MCP `instance_status_page`, `set_instance_status_page`, `open_service_incident` y
  `update_service_incident`.
- En la API: `GET` y `PUT /api/v1/instance/status-page`, y `POST …/incidents` y `…/incidents/{id}`.

Pide la cuenta de quien administra la instalación, con un token sin límite de proyectos ni de organizaciones que
lleve `instance.manage`.
