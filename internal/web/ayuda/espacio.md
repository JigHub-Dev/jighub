---
titulo: Espacio
resumen: Qué ocupa sitio, cómo verlo por proyecto y cómo liberarlo.
grupo: Conceptos de jig en la web
orden: 20
---

## Dónde se ve

- **Tu cuenta**: [Ajustes > Tu trabajo > Espacio](/ajustes/espacio) lista lo que ocupa cada proyecto y cada versión, de mayor a menor, y dónde liberarlo.
- **Un proyecto**: en Ajustes > Espacio y borrado > Espacio (`/{org}/{proyecto}/ajustes/espacio`), desglosado por clase. Es para quien lo administra. Lo mismo dan `{{terminal}} espacio ver org/proyecto`, la herramienta `project_space` de `/mcp` y `GET /api/v1/projects/{org}/{proyecto}/space`.

## Qué cuenta

| Clase | Qué es |
|---|---|
| Código e historial | Incluye lo borrado: la historia lo conserva. |
| Subidas que todavía no entraron | Un cambio rechazado puede ocuparlo hasta la siguiente limpieza. |
| Versiones | Adjuntos, descargables y notas. |
| Paquetes | Archivos, README y metadatos. |
| Archivos y registros de ejecuciones | Lo que dejaron las [tareas](/ayuda/tareas). |
| Contenido de propuestas | Lo de fuera lo paga quien lo propuso. |
| Imágenes y archivos en issues | Las paga quien las sube o importa. |
| Portada y wiki | La imagen de portada y las de la wiki. |
| Comprobaciones de CI y análisis | Los estados recibidos, su historial y los [informes de análisis](/ayuda/analisis) guardados. |
| Conversación | Comentarios, issues, notas de incidente y [lo que dejaron los agentes](/ayuda/lo-que-te-dejo) en los pedidos. |

## El tope

Si la instalación pone tope, es por dueño y no por proyecto. En los planes base, tu espacio personal y las organizaciones que creaste suman contra el mismo. Una organización de pago, o con un límite puesto a mano, tiene el suyo. Si no hay tope, la página lo dice.

Al 80 % y al 95 % llega un aviso al dueño.

## Liberar

Borrar archivos del código no libera sitio. Sí lo liberan:

- quitar adjuntos de versiones y retirar versiones de paquetes;
- borrar la copia de tus propuestas cerradas o unidas, en [Ajustes > Tu trabajo > Espacio](/ajustes/espacio) (la conversación y la historia se quedan);
- borrar ejecuciones de tareas antiguas, en los ajustes del proyecto.

Para las ejecuciones se elige la antigüedad (30 días si no dices otra, de 0 a 365) y si se borran enteras o solo sus archivos. Entran las terminadas, hasta 500 de una vez, las más viejas primero. Lo hace una persona que administra el proyecto y no se puede deshacer.

Antes puedes ver cuánto saldría: `{{terminal}} espacio proponer org/proyecto --dias 60` (con `--solo-archivos` si quieres conservar los registros), `project_space_cleanup` o `GET …/space/cleanup`. No borran nada.

## Si administras la instalación

El tope propio de una cuenta se sube en `/admin/cuentas`. Verlo, y devolverla al de la instalación, se puede también con
`jh instalacion cuentas topes <usuario>` (quitar el propio: `jh instalacion cuentas topes quitar <usuario> espacio|agentes`) o las herramientas MCP `instance_account_limits` y
`reset_instance_account_limit`. Subirlo no se puede por ahí: es aflojar un tope.

Relacionado: [Tareas](/ayuda/tareas), [Versiones](/ayuda/versiones), [Paquetes](/ayuda/paquetes).
