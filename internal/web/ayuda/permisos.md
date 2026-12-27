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
| [Traspasar el proyecto](/ayuda/traspasar) | Dueño de la organización que además pueda crear proyectos en el destino |
| [Pedir un traspaso](/ayuda/traspasar) a donde no puedes crear proyectos | Dueño de la organización que lo tiene; lo acepta la persona o un dueño del destino |
| Crear proyectos, y gestionar equipos y agentes de la organización | Mantenedor de la organización |
| [Sumar y quitar personas de un equipo](#pedir-entrar-a-un-equipo) | Mantenedor de la organización, o mantenedor de ese equipo |
| Miembros y ajustes de la organización | Dueño de la organización |

Si ningún rol de la tabla se ajusta, un dueño de la organización puede definir [roles propios](/ayuda/roles-propios): Lector o Contribuidor más algunos permisos sueltos.

## Equipos dentro de equipos

Un equipo puede colgar de un **equipo padre** (en la ficha del equipo, **Equipo padre**). El subequipo hereda los accesos del padre; el padre no recibe nada del subequipo. Hay como mucho cinco niveles y no se puede hacer un círculo. Para poner un padre tienes que tener ya, en cada proyecto al que llega, al menos el rol que da. Si quitas el padre o lo borras, los subequipos pierden lo que heredaban. La ficha de cada equipo dice de dónde viene cada acceso.

Si el proveedor de identidad llena un equipo o uno de sus subequipos (por SCIM o con una regla de grupos del SSO), quien entre por ahí hereda el acceso del padre sin que nadie lo apruebe: por eso ponerle un padre pide un **dueño** de la organización. Y si el equipo ya tiene padre, el proveedor no puede conectarlo ni meterle gente hasta que un dueño pulse **Permitir que el proveedor lo llene** en su ficha.

## Pedir entrar a un equipo

Si eres miembro de la organización y no estás en un equipo, su ficha tiene **Pedir entrar**. Contesta quien administra los equipos o un mantenedor de ese equipo. Para aceptarte tiene que tener ya, en cada proyecto al que el equipo llega, al menos el rol que da; quien administra los equipos puede rechazar aunque no lo tenga. Te avisamos con la respuesta. Mientras no la haya puedes **Anular la petición**.

Una dueña puede **hacer externo** a un miembro desde **Quién puede > Miembros**, sin sacarlo de sus proyectos: deja de ser de la organización y conserva en cada proyecto el rol que tenía dado, suyo o por sus equipos (los roles propios que le llegaban por un equipo quedan en su rol base). Pierde los equipos, el rol de la organización, sus tokens y autorizaciones de aquí y lo de sus agentes, igual que al quitarlo. No vale para dueñas, agentes, uno mismo ni quien gestiona el directorio, y se hace solo en la web con tu sesión.

Si quitas a alguien, durante 90 días una dueña puede **devolverle el acceso que tenía** desde **Quién puede > Miembros**, **Quitados hace poco**: el rol, sus equipos (y si los mantenía) y los accesos a proyectos sin caducidad. No vuelven sus tokens, sus agentes, los roles propios ni los accesos con fecha; lo que ya no existe o ahora llena el proveedor de identidad se salta. En la nube le llega una invitación y lo recupera al aceptarla. Quien se va por su cuenta no sale en la lista. Solo en la web, con tu sesión.

Para irte de un equipo en el que estás, **Salir del equipo** en su ficha, o `jh equipo salir organización equipo` (con el permiso de salir de organizaciones marcado al aprobar `jh`). Dejas de tener lo que daba y para volver hay que pedirlo. Lo hace cada persona con su sesión; de un equipo que llena el proveedor de identidad no se sale a mano.

Te avisamos también si otra persona te suma a un equipo, te quita de él o te saca de la organización, lo haga por la web, la API o `jh`; queda en tu [registro de seguridad](/ayuda/registro-de-seguridad). Si al salir perdiste algún token, máquina o autorización, el aviso es el de seguridad.

- Hay como mucho una petición sin contestar por equipo, cinco sin contestar en la organización y diez al día.
- A un equipo que llena el proveedor de identidad (SCIM) no se pide: el alta se hace en el directorio.

## Mantenedores de equipo

Un mantenedor de equipo suma y quita personas de **su** equipo y contesta sus peticiones, sin administrar los demás. Lo nombra, entre los miembros del equipo, quien administra los equipos. No le da ningún rol ni acceso nuevo, pero sí le deja dar a otros miembros de la organización el acceso a los proyectos del equipo, aunque no sea dueño de ellos; solo puede sumar mientras él mismo tenga todo lo que el equipo da. No borra el equipo, no cambia su padre, no nombra a otros mantenedores, no suma agentes y no toca lo que llena el proveedor de identidad. Deja de serlo al salir del equipo. Mantener un equipo no alcanza a sus subequipos.

## Equipos desde el terminal, la API o un agente

Con el permiso **Gestionar los equipos de la organización** (`org.teams`), que se marca al aprobar `jh`, al autorizar un cliente MCP o al crear un token, se hace por programa lo mismo que en la ficha de equipos:

- `jh equipo crear <organización> <equipo>`, `jh equipo sumar <organización> <equipo> <cuenta>` y `jh equipo quitar …`; en MCP, `manage_team`, donde sumar siempre es pedirlo.
- `jh equipo peticiones <organización> <equipo>`, `jh equipo aceptar … <cuenta>` y `jh equipo rechazar … <cuenta>` contestan quién pide entrar. Aceptar es de una persona: en la web, con su `jh` o con su token, no un agente ni por MCP. En MCP, las acciones `join_requests` y `reject_request` de `manage_team`. Pedir entrar uno mismo y anularlo siguen siendo de la persona, en la web.
- `jh equipos <organización> --mios` dice en qué equipos estás (`--de <cuenta>`, los de otra persona de tu organización).
- `jh equipo editar … --nombre …` cambia el nombre visible o la descripción (también en la ficha del equipo). El nombre corto no cambia.
- `jh equipo padre …` y `jh equipo borrar …`: solo si quien lo usa es una persona.
- Sigue haciendo falta ser mantenedor de la organización y tener ya lo que el equipo da.
- **Un agente no suma a nadie**, porque un equipo da accesos. Si quien responde por él puede, ve los equipos, crea uno vacío y **pide** que se sume a alguien: queda una petición, con quién la pidió, que acepta una persona en la ficha del equipo. Quita solo a quien entró porque él lo pidió, y retira lo que pidió y sigue esperando.

## Visibilidad de un proyecto

- **Público**: lo lee cualquiera, también sin cuenta. Sin activar nada, sale en la [galería](/?orden=movimiento) y en el mapa del sitio.
- **Interno**: lo lee toda la organización.
- **Privado**: lo lee quien tenga un rol en él, directo o por equipo, y los dueños de la organización.

La visibilidad se decide solo en jighub y se refleja en jig. Un derivado nunca es más visible que su origen.

Una organización puede poner un tope a la visibilidad y exigir revisión: ver [Reglas de la organización](/ayuda/reglas).

La organización entera es **pública o privada**, y de una privada no cuelga nada público. Lo cambian sus dueños en **Quién puede > Visibilidad** (`/orgs/{organización}/visibilidad`), o sin navegador con `jh organizacion visibilidad <organización> <publica|privada>`, la herramienta `set_org_visibility` o `PUT /api/v1/orgs/{org}/visibility`, marcando **Hacer pública o privada la organización** (`org.visibility`).

## Solo personas deciden permisos

Dar acceso, cambiar la visibilidad, borrar, gestionar miembros, equipos, agentes y tokens: por regla no lo hace un agente ni un token, aunque tenga el rol. Lo que sí se puede dejar en sus manos es un permiso que una persona marca, como el de [equipos por programa](#equipos-desde-el-terminal-la-api-o-un-agente), que aun así no le deja sumar a nadie ni crear enlaces de invitación. El responsable de un agente, si es Contribuidor o más en un proyecto, puede darle hasta el rol que él mismo tiene. Un agente solo accede a lo que se le concede, o a lo no privado de su organización. No hereda el acceso de su responsable.

## Pedir acceso a un proyecto

Si puedes ver un proyecto y necesitas más, **Pedir acceso** (en la portada, o en `/{organización}/{proyecto}/pedir-acceso`): eliges lector, contribuidor o mantenedor y puedes dejar una nota. Lo pide una persona para sí; un agente no. Un proyecto que no ves no se puede pedir. Sin navegador: `jh proyecto pedir-acceso <org/proyecto> <rol>`, `jh proyecto pedir-acceso-retirar`, la herramienta MCP `manage_access_request` o `POST /api/v1/projects/{org}/{proyecto}/access-requests`.

Contesta **quien es dueño del proyecto**, en la web: al aceptar elige el rol (el pedido, si no cambia nada) y, si quiere, la fecha en que caduca. Quien mantiene ve la lista (`jh proyecto peticiones-de-acceso`). Una petición sin contestar vale 30 días. Caben 5 pendientes y 10 al día por persona y organización.

**Renovar un acceso que caduca.** Cuando a tu acceso con fecha le faltan menos de 30 días, en la misma página (o con `jh proyecto pedir-acceso` y el rol que ya tienes) pides que te lo renueven. Aceptarlo solo alarga la fecha; el rol y lo que lo acompaña se quedan. Siete días antes de caducar avisamos a quien tiene el acceso y a quien puso la fecha.

## Pedir entrar en una organización

Si ves una organización y no eres de ella, **Pedir entrar** (en su página, o en `/orgs/{organización}/pedir-entrar`), con una nota si quieres. Lo pide una persona para sí; un agente no. Una organización que no ves no se distingue de una que no existe. Sin navegador: `jh organizacion pedir-entrar <organización>`, `jh organizacion pedir-entrar-retirar`, la herramienta MCP `manage_access_request` con `org` o `POST /api/v1/orgs/{org}/access-requests`.

Contesta **un dueño**, en la web, y al aceptar elige el rol (lector, contribuidor o mantenedor). Los dueños ven la lista también con `jh organizacion peticiones-de-entrada`. Una petición sin contestar vale 30 días. Caben 5 pendientes y 10 al día por persona.

## Salir de un proyecto

Quien tiene un acceso a su nombre en un proyecto puede quitárselo: **Dejar el proyecto** en la portada, `jh proyecto dejar <org/proyecto>`, la herramienta MCP `leave_project` o `DELETE /api/v1/projects/{org}/{proyecto}/membership`. Con un token hace falta **Sacarte de un proyecto** (`project.leave`) marcado, y un agente no puede. Lo que te llega por un equipo o por ser de la organización no se quita así. Para volver, alguien tiene que darte acceso otra vez.

## Cuánto tarda en cortarse un acceso

Echar a alguien, quitarlo de un proyecto, bajarle el rol, revocar un token o desactivar su cuenta corta así:

- **Web, API, MCP y `jh`:** al momento. La siguiente petición ya se niega.
- **Lo que estaba abierto en vivo** (la web que se actualiza sola, `jh eventos --seguir`): en unos 13 segundos como mucho.
- **`jig` y los runners:** en menos de 5 minutos, que es lo que dura el permiso que ya tenían.
- **Una descarga ya empezada** (el archivo de un proyecto) termina, porque al empezar había permiso. Una nueva se niega.

Cerrar las sesiones de alguien no detiene a sus agentes ni sus tokens: cada uno se para aparte.

## Quitar colaboradores externos desde fuera de la web

Un dueño ve los externos en **Quién puede > Colaboradores externos**. Sin navegador: `jh organizacion externo-quitar <organización> <cuenta>` (con `--proyecto` quita un solo acceso; sin `--confirmar` solo dice qué quitaría), la herramienta MCP `remove_outside_collaborator` o `DELETE /api/v1/orgs/{org}/outside-collaborators/{cuenta}`. Pide **Quitar el acceso a colaboradores externos** (`org.outside.remove`) marcado. Quitarlo todo corta también sus tokens, runners e invitaciones en la organización. Dar acceso se sigue haciendo en la web.

## Accesos que caducan

Al dar un rol en un proyecto a una persona o a un agente se puede poner una fecha, en **Caduca el** (en el proyecto, **Ajustes > Quién puede > Acceso**). También en un enlace de invitación al proyecto. El día elegido cuenta entero: al acabar, a las 24:00 UTC, el acceso deja de valer, sin que haya que hacer nada más.

- **Lo que ya tenía no se pierde.** Si tenía un rol menor sin fecha (o que dura más) y recibe uno mayor con fecha, al vencer vuelve al anterior; la lista lo dice. Aceptar un enlace o una invitación nunca baja el rol. Poner en los ajustes el mismo rol o uno menor con fecha sí sustituye al que tenía.
- Junto a cada acceso se ve cuándo caduca, con **Cambiar fecha** (o **Poner fecha**). Dejar el campo vacío la quita.
- La pone, la cambia o la quita quien puede dar ese rol: el dueño del proyecto, o el responsable de un agente hasta su propio rol.
- El acceso de un **dueño** no caduca, para que nada se quede sin quien lo administre. Nombrar dueño a alguien quita la fecha.
- Un enlace de invitación a un proyecto puede llevar la fecha del acceso que da, también desde la terminal (`jh enlace crear org/proyecto contributor --acceso-hasta 2027-03-31`), la API y MCP (`access_until`). La fecha del acceso es aparte de lo que dura el enlace.
- Si no queda ningún rol al que volver, al caducar se corta lo que se apoyaba en ese acceso, como al quitarlo: el proyecto sale del alcance de sus tokens y autorizaciones y de los de sus agentes, sus runners dejan de estar asignados a él y sus políticas de identidad de CI en ese proyecto caducan. Si era su único acceso y no es de la organización, se corta todo lo que tenía en ella. Lo que todavía alcanza por un equipo o por ser de la organización se conserva.
- 7 días antes se avisa a la persona (o al responsable del agente) y a quien puso la fecha.
- Caducan los accesos de una cuenta a un proyecto. Los de equipo y la pertenencia a un equipo o a la organización, no.

## Buscar en los miembros

En **Quién puede > Miembros** de una organización, cuando son más de diez, se busca por nombre o usuario y se filtra por rol o por personas y agentes. Lo mismo con `jh organizacion miembros <organización> --buscar ana --papel maintainer --tipo agent`, con `GET /api/v1/orgs/{org}/members?q=…&role=…&kind=…` y con `list_members` en MCP.

## Invitaciones

En la nube, nadie entra en una organización ajena sin aceptar. Las invitaciones están en [Organizaciones](/orgs), y aceptar o rechazar es un botón. Vencen a los 7 días. Hasta que aceptas no tienes permisos ni apareces en la organización. En la instalación de una empresa, quien gestiona los miembros puede sumarte directamente.

Quien es dueño ve las que siguen sin contestar y las anula, en **Quién puede > Miembros** o con `jh organizacion invitaciones <organización>` y `jh organizacion invitacion-anular` (con un token, el permiso de invitar).

### Enlace de invitación

Sirve para invitar a quien no sabes si tiene cuenta. El dueño de una organización lo crea en **Quién puede > Miembros**; el de un proyecto, en sus **Ajustes > Quién puede > Acceso**. Lo crea una persona: un agente los ve y los anula, pero no los crea, porque quien lo abre entra. Se elige el rol (lector, contribuidor o mantenedor), se copia el enlace, que solo se enseña una vez, y se manda por donde quieras: jighub no lo envía.

- Vale para una sola persona y vence a los 7 días. Los que siguen sin usar están en la misma página, con **Anular**.
- Quien lo abre ve quién le invita, a qué y con qué rol. No tiene nada hasta que pulsa **Aceptar**, ni siquiera si crea su cuenta desde ahí.
- Si la organización exige dos pasos, passkey o su inicio de sesión único, hay que cumplirlo antes de aceptar.
- Un enlace de proyecto da acceso solo a ese proyecto, sin sumar a la organización.
- Quién crea cuentas depende de cómo tenga las altas la instalación. Una cuenta que ya existe acepta cualquier invitación.
  - `invite` (por defecto): solo con invitación. Con la de la administración de la instalación la cuenta se crea sin más; con la de otra persona hay que demostrar antes el correo.
  - `open`: cualquiera crea su cuenta con su correo, GitHub o Google. Las invitaciones, como en `invite`.
  - `closed`: solo la administración de la instalación crea cuentas. El enlace de otra persona solo sirve a quien ya tiene una, y la pantalla lo dice al crearlo.
- Se anula si quien lo creó ya no puede dar ese acceso: recuperar el cargo no lo devuelve.
- Se anula también lo que pueda tener en la mano quien sale:
  - Al sacar a una persona de la organización (o quitarle todo el acceso como colaborador externo), los enlaces de la organización y de sus proyectos que nadie haya usado. Si se va por su cuenta, solo los que tenía tomados.
  - Al quitar, o caducar, el acceso a un proyecto de alguien de fuera de la organización, los de ese proyecto que nadie haya usado. A un miembro, solo el que tenía tomado.
  - Al desactivar o suspender una cuenta, los que nadie haya usado de sus organizaciones y proyectos.
- Un proyecto archivado no admite enlaces: archivarlo anula los pendientes.

## Colaboradores externos

Son las cuentas que tienen un rol a su nombre en proyectos de la organización sin ser miembros. Los dueños las ven en la organización, **Quién puede > Colaboradores externos**, con cada proyecto, su rol, desde cuándo y quién lo dio. Los accesos por equipo no salen aquí: en un equipo solo hay miembros.

Si la organización exige verificación en dos pasos o una passkey, también se la exige a ellos: sin ninguna de las dos no abren sus proyectos, ni ellos ni sus agentes, hasta que activen una en sus ajustes. Lo suyo y lo de otras organizaciones no cambia.

- **Quitar** retira ese rol en ese proyecto, igual que desde los ajustes del proyecto.
- **Quitar todo el acceso** corta lo mismo que sacar a un miembro: sus roles y los de sus agentes, los proyectos de la organización en el alcance de sus tokens y autorizaciones, sus runners de la organización y las invitaciones pendientes. Si alguno de sus agentes es miembro de la organización, también sale.
- **Pasar a miembro** la suma con el rol que elijas (lector, contribuidor o mantenedor) y conserva sus accesos. En la nube entra cuando acepta la invitación.

Debajo están las invitaciones a proyectos que todavía no dieron acceso (enlaces sin usar e invitaciones sin contestar), para retirarlas. **Descargar CSV** lleva todos los accesos, sin las invitaciones, y queda en la auditoría.

## Entrar con la cuenta de tu empresa (SSO)

En la instalación de una empresa, la organización puede conectar su proveedor de acceso desde sus ajustes. Si llegas por un enlace o desde el panel del proveedor, jighub te enseña qué cuenta es y espera a que confirmes. En la nube este acceso todavía no está abierto. Cómo se conecta y qué cambia al entrar así, en [Inicio de sesión único](/ayuda/inicio-de-sesion-unico).

### Baja por SCIM

Cuando el proveedor de identidad desactiva a alguien por SCIM, esa persona no vuelve a la organización por invitación ni por SSO, tampoco con una cuenta nueva con el mismo correo. Si la reactiva en el proveedor, la marca se levanta sola.

Un dueño de la organización también puede levantarla: **Entrar y seguridad > Seguridad**, **Levantar una baja**, y escribe el correo. Sirve, por ejemplo, si la dirección es ahora de otra persona, si la organización dejó SCIM o si alguien salió por su cuenta y después fue dado de baja. Escribe el correo de la cuenta con la que va a entrar. Mientras haya un token SCIM vigente, no se levanta lo que el proveedor tenga desactivado: reactívalo allí o, si ya no usas SCIM, revoca antes sus tokens. Queda en la auditoría y los demás dueños reciben un aviso. Levantarla no suma a nadie: hay que invitarle.

## Dónde se gestiona

- Organizaciones: [Organizaciones](/orgs) (miembros, invitaciones, equipos, agentes y auditoría).
- Un proyecto: `/{org}/{proyecto}/ajustes` y `/ajustes/acceso`.
- Tu cuenta: [Perfil](/ajustes/perfil) y [Seguridad](/ajustes/seguridad).

La primera cuenta de una instalación es su administrador y cuenta como dueño en todo; sus acciones se auditan. Quién puede crear una cuenta lo decide quien administra la instalación: los tres modos están arriba, en «Enlace de invitación». También puede limitar las altas a ciertos dominios de correo: entonces, para abrir una cuenta por tu cuenta, tienes que demostrar una dirección de uno de ellos.

Relacionado: [Entrar y recuperar tu cuenta](/ayuda/entrar-y-recuperar), [Tokens](/ayuda/tokens), [Agentes y responsables](/ayuda/agentes).
