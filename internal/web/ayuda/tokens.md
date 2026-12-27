---
titulo: Tokens
resumen: Para qué sirven, qué alcance tienen y cómo se rotan.
grupo: Cuentas y permisos
orden: 21
---

Un token deja a un programa actuar con tu cuenta o con la de uno de tus agentes, sin tu passkey. Los creas en [Ajustes > Máquinas y claves > Tokens](/ajustes/tokens) (personales) o en la página de cada agente (de agente, en [Agentes](/ajustes/agentes)).

## Forma y vida

- Empiezan por `jh_pat_` (persona) o `jh_agt_` (agente), seguido de 40 caracteres. El prefijo permite que los escáneres de secretos los reconozcan.
- **Se muestran una sola vez**, al crearlos. jighub guarda solo su huella SHA-256: no puede enseñártelo después.
- **Vencen siempre**: 30 días por defecto y 90 como máximo.
- Se anota el último uso, con su IP.

## Alcance

Un token puede, como mucho, lo que su titular puede, y además solo lo que su alcance declara: una lista de permisos (`project.read`, `project.comment`, `project.propose`, `project.land`, `project.checks` (reportar estados de CI), `project.deploy` (apuntar despliegues, sin escribir en el tronco), `project.approve`, `project.settings`, `org.project.create` (crear proyectos), `project.create` (crear proyectos nuevos vacíos; no vale en un token limitado a proyectos concretos, y un agente crea donde puede quien responde por él), `org.read`, `user.read`, `user.saved_replies`, `user.community`, `user.notifications` (marcar como leídos tus avisos; un agente, solo los suyos), `project.security_reports` (leer y escribir reportes de seguridad privados; solo en el token personal que creas para ti: no lo incluye ningún otro, ni lo tienen agentes, aplicaciones ni MCP)) y, si quieres, proyectos concretos. Un token nunca crea tokens ni concede accesos. Esas acciones se hacen con la sesión de una persona.

Tres permisos se marcan aparte en un token personal o de agente: `issues.export` (llevarse los issues de un proyecto en un archivo), `issues.import` (traerlos) y `org.webhooks` (manejar por la API los [webhooks](/ayuda/webhooks) de tus organizaciones). Un agente los usa mientras quien responde por él mantenga el proyecto o sea dueño de la organización. Ningún otro permiso los incluye y uno no vale por otro. Para los de issues hace falta además mantener el proyecto; para `org.webhooks`, ser dueño de la organización y no recortar el token a proyectos. No los tiene nunca un trabajo de CI ni una aplicación conectada. En una organización que exige SSO piden además que el token esté autorizado (ver más abajo).

También se marca aparte `project.trunks` (**Crear, cerrar y ajustar troncos** por la API, `jh` o MCP): no va incluido en `project.land` ni en `project.settings`, y hace falta además el permiso de siempre.

Quien administra la instalación y quiere hacerlo por la API, `jh` o MCP marca `instance.manage` (**Administrar la instalación**). Sin esa casilla, su token o aplicación llega solo a lo que alcanza por sus roles y a lo público, con los mismos cupos y límites que cualquiera, tampoco para registrar proyectos de jig. `user.read` y `user.notifications` ya no bastan, y un agente no la administra.

Un **token de propuesta** lleva solo leer y proponer.

## En una organización que exige SSO

Si una organización exige inicio de sesión único, tus tokens personales y los de tus agentes, las aplicaciones que autorizaste y las sesiones de `jig` y de la terminal no valen allí hasta que los autorizas, con una sesión SSO vigente de esa organización. Se hace en [Ajustes > Entrar y seguridad > Avanzado > SSO y tokens](/ajustes/sso), donde también se ve qué está autorizado y se retira; antes te pedirá «confirma que eres tú». Tiene que ser desde tu propia sesión (passkey o tu acceso normal) a la que sumas el inicio de sesión único: si entraste directamente con él, solo ves lo ya autorizado para esa organización y puedes retirarlo. Al aprobar una máquina o una aplicación, la pantalla dice dónde falta autorizarla y te lleva allí. Sin autorizar, la credencial solo ve lo público de la organización y la API contesta `403 sso_required` con la dirección donde se autoriza. `jig` no muestra ese aviso: el proyecto no aparece hasta que autorizas la sesión, y entra en unos 5 minutos.

La autorización se anula sola si sales de la organización, la baja llega por SCIM, desvinculas tu inicio de sesión único o se desactiva la cuenta. Al rotar un token, el nuevo se autoriza aparte. Los agentes de la organización y CI no necesitan autorización.

## El token de un agente de organización

Un token sin lista de proyectos solo lo emite o lo rota quien tiene, en cada proyecto y organización donde el agente tiene rol, al menos ese rol. Con lista, hace falta poder leer cada proyecto de ella y tener en él al menos el rol del agente. En los dos casos hay que cumplir además lo que exige cada organización que el token alcanza, como el segundo factor, el inicio de sesión único o la duración máxima.

## Accesos de agente que no cumplen (dueños)

El SSO y los dos pasos rigen **cada vez que se usa** un acceso de un agente de organización: un token, una aplicación autorizada, una sesión de `jig` o una política de identidad de CI (esta vuelve a valer si alguien que cumple la renueva). Al encender una exigencia, lo abierto antes deja de entrar en tu organización, sin que tengas que hacer nada; lo mismo con lo que se emitió antes de que el agente tuviera acceso a ella, y con lo que emitió o aprobó un miembro que hoy no tiene dos pasos ni passkey. Para volver a entrar se emite un token nuevo o se aprueba otra vez la sesión, que pasan por lo que exiges. En las demás organizaciones todo sigue igual. Los agentes de una persona van aparte: a esos se les exige en cada petición a través de ella.

`jig` recibe credenciales de 5 minutos: la ya entregada se corta en segundos ([qué se corta al momento](#rotar-y-revocar)) y la siguiente ya sale recortada.

La página **Entrar y seguridad > Seguridad** de la organización los lista en **Accesos de agente que no cumplen**, y al encender la exigencia te lleva allí. Se ve el agente, su responsable, quién lo emitió o aprobó si es miembro y la última vez que se usó; del acceso de un agente de otra organización no se ve ni el nombre.

Si apagas la exigencia vuelven a entrar. **Quitar acceso** (o **Quitar el acceso a todos**) lo hace definitivo, solo para tu organización:

- En las demás sigue igual. Un token con lista de proyectos pierde los tuyos, y si no le queda ninguno se revoca.
- En la tuya solo le queda lo público, y no se deshace: tampoco al rotar el token, al darle al agente un rol nuevo ni al apagar la exigencia.

## Todo lo que alcanza tu organización (dueños)

En **Entrar y seguridad > Seguridad**, **Tokens y sesiones que alcanzan la organización** lista los tokens, las sesiones de aplicación y las políticas de CI vivos que llegan a ella, de personas y de agentes, con sus permisos, los proyectos tuyos de su lista, cuándo se dieron y cuándo se usaron. El nombre solo se ve en los de agentes de la organización y en los tuyos; de otras organizaciones no sale nada. **Quitar acceso** corta solo en la tuya y no se deshace: en las demás sigue igual y se avisa por correo a quien lo dio. Lo que `jig` ya tenía no se corta por organización: a un agente se le cortan en segundos todas sus credenciales de `jig` (con lo que le quede saca otras) y a una persona le caducan solas en 5 minutos como mucho. La cuenta puede crear otro. Por programa: `jh accesos tokens <org>` y `jh accesos quitar-token <org> <id>`, `GET /api/v1/orgs/{org}/token-access` y `DELETE …/token-access/{id}`, y por MCP `org_token_access` y `remove_org_token_access`; piden `org.access.review` marcado, y quitar lo hace una persona.

### Aprobación antes de entrar

En esa misma página un dueño puede **exigir aprobación**. Desde entonces, un acceso nuevo de un miembro, un colaborador o un agente (un token, la autorización de una aplicación, una sesión de `jig` o de `jh`, o una política de identidad de CI) no entra en la organización (le queda lo público) hasta que un dueño lo aprueba; se avisa por correo a los dueños y a quien lo emitió o aprobó. Lo dado antes por quien ya tenía acceso sigue entrando y lo que emite o aprueba un dueño no espera. Rotar un token no cambia en esto nada: el nuevo entra si el anterior entraba (aprobado o dado antes), y si esperaba sigue esperando, lo rote quien lo rote. Volver a entrar desde una máquina crea una sesión nueva, que se aprueba otra vez. Renovar una política de CI vigente la conserva; revivir una caducada cuenta como nueva. Fuera de la organización y en tu propia cuenta todo sigue igual. Para rechazarlo, **Quitar acceso**. Aprobar lo hace una persona: en la página, con `jh accesos aprobar-token <org> <id>` o `POST /api/v1/orgs/{org}/token-access/{id}/approve`. Encender y apagar la exigencia, solo en la web.

### Permisos máximos de los agentes

En la misma página un dueño puede poner hasta qué rol llegan los agentes en la organización: **lector** (leen, comentan y proponen, no entran cambios), **contribuidor** (además entran) o **mantenedor**. Vale para cualquier agente, propio o de fuera, tenga el rol que tenga, aunque su token lleve permisos marcados o su rol propio sume otros, y vale desde ese momento para las credenciales que ya existen. Las personas no cambian. Se pone solo en la web; `jh accesos tokens` y la API dicen cuál rige.

## Rotar y revocar

Rotar crea otro con los mismos permisos y proyectos. Dura lo mismo que el anterior, nunca más: si era de 7 días, el nuevo vale 7. El anterior sigue valiendo como mucho 24 horas, para que lo cambies sin cortar nada. Si se filtró, no lo rotes: revócalo, que deja de valer al instante. Desactivar un agente revoca sus tokens.

Un token también puede cambiar **su propio** secreto, sin pedir permiso: `jh token rotar` o `POST /api/v1/user/token/rotate`. Es el mismo token con otra cadena: mismos permisos, proyectos y emisor, y vence cuando vencía, así que no sirve para alargarlo. El anterior deja de valer en ese momento, sin plazo: guarda el nuevo antes de seguir. Conserva lo que tenía atado (reglas automáticas, autorización de SSO) y lo que lo frena. Por MCP no está, a propósito: el secreto acabaría en la conversación. Las sesiones con código y las aplicaciones ya se renuevan solas.

**Lo que `jig` ya tenía.** `jig` trabaja con credenciales de 5 minutos. Al pausar o dar de baja una cuenta, sacar a alguien de una organización, cerrar todos los accesos de una cuenta, quitar o cambiar lo que puede un agente, o pasar un proyecto a privado, retirarlo o mandarlo a la papelera, las ya entregadas se cortan en segundos. Hasta 5 minutos pueden tardar revocar un solo token o cambiar un rol o un permiso de una persona (se cortará al momento cuando `jigd` sepa cortar solo eso), las redes permitidas, exigir la verificación en dos pasos, los topes de gasto, el horario de un agente y lo que vence por fecha. Si el `jigd` de la instalación es anterior a esta función, todo puede tardar esos 5 minutos. Un proyecto retirado en cuarentena queda además congelado en `jig` hasta que sale de ella, sin tocar las ventanas que pusiera otra persona.

## Un token filtrado

Si tienes delante un secreto de jighub que no debería verse (en un código, un issue, un registro, un chat), anúlalo presentándolo. No hace falta que sea tuyo ni haber entrado:

- Con `jh`, por una tubería y nunca como argumento: `jh token revocar-filtrado --servidor <dirección> < archivo`.
- Por API: `POST /api/v1/credentials/revoke` con `{"token": "…"}`, sin cabecera de autorización.
- Por MCP: la herramienta `revoke_leaked_token`.

Vale para tokens personales y de agente (`jh_pat_`, `jh_agt_`), autorizaciones de aplicaciones y máquinas (`jh_oat_`, `jh_ort_`), tokens de SCIM (`jh_scim_`), secretos de aplicación (`jh_ocs_`) y enlaces de invitación (`jh_inv_`). Los códigos de un solo uso (`jh_oac_`, `jh_dvc_`) caducan solos en minutos.

Deja de valer en ese momento y no se deshace. La respuesta es la misma valiera o no: no dice de quién es ni si existía. Quien responde por él (su titular, la persona responsable del agente o, si es de una organización, sus dueñas) recibe un aviso de seguridad. Hay 10 intentos por minuto y dirección. Si se anula el secreto vigente de una aplicación, genera otro en sus ajustes.

## Si jighub ve uno escrito

Cuando el secreto de una credencial que todavía vale aparece en el código de un proyecto (con la [revisión de claves](/ayuda/claves-filtradas) encendida) o en un issue, una propuesta, una discusión o un comentario, quien responde por ella recibe un aviso de seguridad. La credencial **no se anula sola**.

- En [Secretos a la vista](/ajustes/hallados) se listan las que siguen valiendo, con un botón para anular cada una: las tuyas, las de tus agentes y las de las organizaciones que posees.
- Con `jh`: `jh token hallados` y `jh token anular-hallado <id>`. Por API: `GET /api/v1/user/leaked-tokens` y `POST /api/v1/user/leaked-tokens/{id}/revoke`. Por MCP: `my_exposed_tokens` y `revoke_exposed_token`. Con un token piden `account.sessions`; las de una organización (SCIM, aplicaciones, enlaces) piden además `org.security.read` para verse y se anulan desde la web.
- El sitio solo se nombra si puedes leer ese proyecto.
- jighub guarda la huella del secreto y dónde se vio, nunca el secreto. Sale como mucho un aviso al día por credencial.

## Desde dónde y cuándo se usó

- Sesiones, tokens y aplicaciones autorizadas, tuyos y de tus agentes: [Ajustes > Entrar y seguridad > Sesiones](/ajustes/sesiones), `jh sesiones` o `GET /api/v1/user/sessions`.
- Tokens de SCIM de tus organizaciones y secretos de cliente de tus aplicaciones: en la página de cada uno, `jh token usos`, `GET /api/v1/user/credential-uses` o la herramienta `my_credential_uses` (las de una organización piden `org.security.read`). El uso de un secreto de aplicación se anota desde que existe este dato: «sin uso anotado» no quiere decir que no se usara antes.

## Aviso de caducidad

jighub avisa en [Avisos](/avisos) y por correo 7 días antes de que caduque un token, y otra vez cuando caduca. El de un token personal te llega a ti; el de un agente tuyo, a ti; el de un agente de una organización, a quienes son dueñas, igual que los tokens SCIM y las políticas de identidad de CI. Sale una sola vez: rotar o renovar empieza la cuenta de nuevo, y revocar lo cierra. El token que dura 7 días o menos solo avisa al caducar, y el de un día o menos no avisa. El correo se apaga en [Ajustes de avisos](/ajustes/avisos).

## Cuánto se usa

En [Ajustes > Máquinas y claves > Tokens > Uso](/ajustes/tokens/uso) se ve, de los últimos 30 días, cuántas peticiones hizo cada token tuyo y cada aplicación que autorizaste, cuántas fueron errores, cuántas rechazó el límite por minuto y las 10 rutas más usadas. La página de cada agente tiene la suya, para quien puede administrarlo, y la de una aplicación enseña a quien la hizo el total de todas las personas que la usan, sin decir quiénes.

- Cuenta la [API](/ayuda/api), `/mcp` (como una ruta aparte) y los canjes de token para `jig`. No cuenta las páginas web ni el registro de paquetes.
- Las rutas salen como patrón, con `{org}` o `{project}` en su sitio: no se guarda la dirección completa, la consulta, la IP ni el contenido.
- Las cifras llegan con hasta 30 segundos de retraso y son aproximadas: un corte brusco del servidor pierde las últimas.
- También por API: `GET /api/v1/user/usage`, `GET /api/v1/agents/{handle}/usage` y `GET /api/v1/apps/{client}/usage`, con un token personal o de agente con `user.read` y sin límite de proyectos.

## Cómo se usan

- En la [API](/ayuda/api): cabecera `Authorization: Bearer <token>`, nunca en la dirección.
- jighub los intercambia por un token de 5 minutos, firmado y ligado a la clave del cliente, que es el que entiende `jigd`. Eso lo hace jighub; tú no lo ves.

Guárdalo como una contraseña: en un gestor de secretos o en una variable de entorno, no en un archivo versionado.

Una organización o un proyecto pueden pedir tokens de menos días: ver [Reglas de la organización](/ayuda/reglas).

Relacionado: [Agentes y responsables](/ayuda/agentes), [Permisos, roles y visibilidad](/ayuda/permisos).
