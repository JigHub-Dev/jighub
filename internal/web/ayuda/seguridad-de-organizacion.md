---
titulo: Vigilar la seguridad de tu organización
resumen: Auditoría y resumen de cumplimiento, desde la web, la terminal, la API o un agente.
grupo: Cuentas y permisos
orden: 23
---

## Quién la lleva sin ser dueño

Un dueño puede dar un **cargo** a un miembro en la organización, **Quién puede > Avanzado > Cargos** (`/orgs/{organización}/cargos`), confirmando que es él:

- **Seguridad**: lee el resumen de cumplimiento, la auditoría y [quién puede qué](/ayuda/quien-puede). No cambia nada.
- **Facturación**: ve y cambia el plan.

Un cargo no da miembros, accesos ni proyectos, y se va al salir de la organización. Solo lo tienen personas; sus agentes leen lo mismo si la persona marca el permiso en su token. Quién tiene cargo se ve con `jh organizacion cargos <organización>`, la herramienta MCP `org_duties` o `GET /api/v1/orgs/{org}/duties`; darlo y quitarlo es solo desde la web.

## La auditoría

Cada cambio de miembros, roles, tokens, aplicaciones y reglas queda anotado: quién, qué, sobre qué, desde qué dirección y con qué resultado. No se puede editar ni borrar.

La leen los dueños de la organización y quien lleve la seguridad. En la web está en la organización, **Entrar y seguridad > Auditoría**, con búsqueda, filtros y descarga en CSV o JSON Lines. Para mandarla a tu sistema de seguridad según pasa, ver [envío continuo](/ayuda/auditoria-continua). Para ver cuánto hizo cada miembro y cada agente en un periodo, ver [contribuciones](/ayuda/contribuciones-de-la-organizacion).

## Desde la terminal, la API y un agente

- `jh auditoria ver acme`, con `--buscar`, `--accion`, `--actor`, `--resultado`, `--tipo`, `--id`, `--desde` y `--hasta`.
- `jh auditoria exportar acme > auditoria.jsonl` (o con `--csv`).
- API: `GET /api/v1/orgs/{org}/audit-log` y `GET /api/v1/orgs/{org}/audit-log/export`.
- MCP: `audit_log`.

Un token o un agente necesita el permiso **`org.audit.read`**, que la persona marca a propósito. Un agente lo usa mientras quien responde por él sea dueño de la organización. Un token limitado a proyectos no sirve: la auditoría es de toda la organización.

Leer el registro no cambia nada. Crear destinos de envío y cambiar las reglas de seguridad son cosa de una persona, en la web.

## Resumen de cumplimiento

En la organización, **Entrar y seguridad > Seguridad**, **Resumen de seguridad**:

- **Personas sin segundo paso**: miembros y colaboradores externos sin passkey ni verificación en dos pasos. De quien sumaste sin invitación no se sabe.
- **Accesos que escriben en todo**: tokens sin vencer y aplicaciones sin revocar, sin lista de proyectos y con permisos que cambian cosas. Los de cada persona salen contados, sin nombre: son suyos. Los de los agentes de la organización y las aplicaciones instaladas en ella salen con nombre. Las sesiones de `jig` y de la terminal están en [Quién puede qué](/ayuda/quien-puede).
- **Agentes sin responsable activo**: sin responsable, con el responsable desactivado o con un responsable que ya no es de la organización.

Desde la terminal, `jh seguridad resumen acme`; por la API, `GET /api/v1/orgs/{org}/security-summary`; por MCP, `security_summary`. Un token o un agente necesita **`org.security.read`** marcado.

El resumen no cambia nada: exigir dos pasos, quitar un acceso o cambiar un responsable lo hace una persona.

## Miembros solo de tus dominios

En la organización, **Entrar y seguridad > Seguridad**, los dueños pueden limitar quién entra como miembro a las cuentas con un correo demostrado de uno de sus dominios verificados (los que se verifican para el [inicio de sesión único](/ayuda/inicio-de-sesion-unico)). Vale para las invitaciones, los enlaces, el directorio, el inicio de sesión único y las altas a mano.

- Un correo demostrado es el que la persona confirmó en Ajustes, el de su cuenta de GitHub o Google, el del inicio de sesión único de esa organización o el que puso su directorio.
- Quien ya es miembro sigue. En **Entrar y seguridad > Seguridad** y en el resumen se ve quién no tiene correo de esos dominios.
- A un agente se le mira quien responde por él. Los colaboradores externos no son miembros y no les afecta. La administración de la instalación puede sumar a cualquiera.
- El último dominio verificado no se puede quitar con la regla puesta.

`jh organizacion reglas acme` y `jh seguridad resumen acme` la enseñan; encenderla o apagarla lo hace una persona en la web.

## Duración máxima de la sesión

En la organización, **Entrar y seguridad > Seguridad**, una persona dueña puede fijar cuántas horas (de 2 a 720) vale una sesión web para abrir lo de la organización. Se cuenta desde la última vez que la persona demostró quién es: al entrar, en «Confirma que eres tú» o al entrar por el inicio de sesión único de esa organización. Apagado de partida.

- Pasado el plazo, al abrir algo de la organización se pide confirmar quién eres. La sesión sigue abierta y lo demás de jighub no cambia.
- Afecta a miembros y colaboradores externos. Para poner el límite, tu propia sesión tiene que cumplirlo.
- **Los tokens, las aplicaciones autorizadas, las sesiones de `jig` y de la terminal y los agentes no cambian**: no son una sesión web. Su vida se limita con la caducidad máxima de tokens, en **Cambios > Reglas**.
- Lo que dejaste pendiente desde la web (unir cuando pase, publicar una versión programada) se cumple solo si, al llegar el momento, esa sesión sigue abierta y dentro del límite.
- Si el dueño se queda con la sesión pasada, confirma quién es como cualquiera.

## Avisos por correo solo a tus dominios

En la organización, **Entrar y seguridad > Seguridad**, una persona dueña puede hacer que los avisos por correo de la organización salgan solo a direcciones de sus dominios verificados. Apagado de partida.

- Se mira la dirección de avisos de cada persona (o la de su cuenta) al enviar. Lo que no sale por correo se queda en la web.
- A miembros y colaboradores externos se les retiene todo lo de la organización; a los demás, solo lo de sus proyectos que no son públicos.
- En el correo del resumen desaparece solo lo de la organización; lo demás llega. El resumen semanal de las cuentas que sigues no se envía si nombra un proyecto retenido.
- Siguen llegando los avisos de seguridad de cada cuenta, las sanciones y bloqueos, los cambios de acceso y las invitaciones.
- Encenderla exige un dominio verificado y que tu propio correo de avisos sea de uno. Con la regla puesta no se puede quitar el último dominio.

`jh organizacion reglas acme`, la herramienta MCP `org_rules` y `GET /api/v1/orgs/{org}/rules` enseñan las dos; cambiarlas lo hace una persona en la web, confirmando que es ella.

## Avisos de cambios sensibles

A los dueños les llega un aviso de seguridad (no se puede apagar) cuando otra persona, un agente o el servidor:

- hace dueño a alguien, lo propone o le quita la propiedad;
- deja de exigir dos pasos o el inicio de sesión único, o cambia la conexión de inicio de sesión único;
- quita el límite de duración de la sesión o la regla de correo a tus dominios;
- cambia las redes permitidas, las reglas de la organización o la política de aplicaciones de terceros;
- crea un token SCIM o instala una aplicación.

Los [webhooks](/ayuda/webhooks) y el [envío de la auditoría](/ayuda/auditoria-continua) avisan también. Quien hace el cambio no recibe su propio aviso.
