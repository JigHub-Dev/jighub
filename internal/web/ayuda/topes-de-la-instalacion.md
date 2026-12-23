---
titulo: Topes de la instalación
resumen: Visibilidad máxima, modo privado y caducidad máxima de tokens para toda la instalación.
grupo: Empezar
orden: 22
---

Quien administra la instalación puede poner topes que rigen sobre todas las organizaciones. Ninguna puede saltárselos con sus
reglas ni con sus ajustes.

- **Visibilidad máxima** (`internal` o `private`): nada es más visible que eso. Al ponerla, los proyectos, tableros y
  fragmentos que se veían más se cierran; quitar el tope después no los vuelve a abrir. Los fragmentos públicos pasan a
  secretos, y sin sesión no se lee ninguno ni con su dirección. Las páginas de las personas y de las organizaciones piden
  sesión.
- **Modo privado**: sin sesión ni token no se ve nada: ni la web, ni la API, ni los feeds, ni los sitios, ni los paquetes (un
  sitio se abre entrando en jighub, que da un pase a su dirección; hace falta HTTPS); y en jig ningún proyecto queda público. Entrar, registrarse con invitación y las comprobaciones de salud siguen. Las páginas de la
  organización siguen diciendo que es pública, pero nadie las ve sin cuenta. Al quitarlo, lo que era público vuelve a serlo.
- **Caducidad máxima de tokens** (1 a 90 días): como el tope de días de una organización. Un token nuevo no puede durar más;
  los ya emitidos con fecha valen hasta vencer y los permisos que se renuevan solos (`jig login`, aplicaciones) se cortan al
  pasar esos días desde que se puso.

## Cómo se cambian

Por la terminal, MCP y la API **solo se endurecen**. Aflojar o quitar un tope se hace en el servidor.

- En el servidor: `jighub admin topes` los enseña; `jighub admin topes visibilidad internal --cerrar`,
  `jighub admin topes privado si` (o `no`) y `jighub admin topes dias-token 30` (`0` quita el tope).
- Desde la terminal: `jh instalacion topes` y
  `jh instalacion topes poner --visibilidad internal --cerrar --privado --dias-token 30`.
- Para agentes: las herramientas MCP `instance_caps` y `set_instance_caps`; en la API, `GET` y `PUT
  /api/v1/instance/caps`.

Por la terminal, MCP y la API solo puede la persona que administra la instalación, con un token sin límite de proyectos ni de
organizaciones, con `instance.manage`. Cada cambio queda en la auditoría.
