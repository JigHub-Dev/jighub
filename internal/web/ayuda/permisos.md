---
titulo: Permisos, roles y visibilidad
resumen: Quién puede leer, comentar, entrar cambios y decidir permisos.
grupo: Cuentas y permisos
orden: 20
---

## Roles

Hay una sola escala, en las organizaciones y en los proyectos: **Lector, Contribuidor, Mantenedor, Dueño**. El rol en la organización vale como base en sus proyectos públicos e internos. En uno privado no cuenta, salvo para el dueño de la organización. Un equipo, o una cuenta que no es de la organización, puede recibir un rol directo en un proyecto.

| Para | Hace falta |
|---|---|
| Leer | Lector, o que el proyecto sea público |
| Comentar y proponer cambios | Una cuenta con acceso de lectura |
| Entrar cambios al tronco, revisar y triar issues | Contribuidor |
| Aprobar zonas protegidas y cambiar los ajustes del proyecto | Mantenedor |
| Acceso y visibilidad del proyecto | Dueño del proyecto, y lo decide una persona |
| Borrar el proyecto | Dueño de la organización, y lo decide una persona |
| Crear proyectos, y gestionar equipos y agentes de la organización | Mantenedor de la organización |
| Miembros y ajustes de la organización | Dueño de la organización |

## Visibilidad de un proyecto

- **Público**: lo lee cualquiera, también sin cuenta. En la nube aparece en el inicio solo si quien lo mantiene lo pide en Ajustes, Presentación.
- **Interno**: lo lee toda la organización.
- **Privado**: lo lee quien tenga un rol en él, directo o por equipo, y los dueños de la organización.

La visibilidad se decide solo en jighub y se refleja en jig. Un derivado nunca es más visible que su origen.

## Solo personas deciden permisos

Dar acceso, cambiar la visibilidad, borrar, gestionar miembros, equipos, agentes y tokens: nunca lo hace un agente ni un token, aunque tenga el rol. El responsable de un agente, si es Contribuidor o más en un proyecto, puede darle hasta el rol que él mismo tiene. Un agente solo accede a lo que se le concede, o a lo no privado de su organización. No hereda el acceso de su responsable.

## Invitaciones

En la nube, nadie entra en una organización ajena sin aceptar. Las invitaciones están en [Organizaciones](/orgs), y aceptar o rechazar es un botón. Vencen a los 7 días. Hasta que aceptas no tienes permisos ni apareces en la organización. En la instalación de una empresa, quien gestiona los miembros puede sumarte directamente.

## Entrar con la cuenta de tu empresa (SSO)

En la instalación de una empresa, la organización puede conectar su proveedor de acceso desde sus ajustes. Entrar así no te suma a una organización en la que no estás: te deja una invitación, que aceptas tú. Si llegas por un enlace o desde el panel del proveedor, jighub te enseña qué cuenta es y espera a que confirmes. En la nube este acceso todavía no está abierto.

## Dónde se gestiona

- Organizaciones: [Organizaciones](/orgs) (miembros, invitaciones, equipos, agentes y auditoría).
- Un proyecto: `/{org}/{proyecto}/ajustes` y `/ajustes/acceso`.
- Tu cuenta: [Perfil](/ajustes/perfil) y [Seguridad](/ajustes/seguridad).

La primera cuenta de una instalación es su administrador y cuenta como dueño en todo; sus acciones se auditan. Las cuentas nuevas entran por invitación, por registro abierto o por ninguna de las dos, según lo configure quien administra la instalación.

Relacionado: [Tokens](/ayuda/tokens), [Agentes y responsables](/ayuda/agentes).
