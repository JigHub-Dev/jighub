---
titulo: Tokens
resumen: Para qué sirven, qué alcance tienen y cómo se rotan.
grupo: Cuentas y permisos
orden: 21
---

Un token deja a un programa actuar con tu cuenta o con la de uno de tus agentes, sin tu passkey. Los creas en [Ajustes, Tokens](/ajustes/tokens) (personales) o en la página de cada agente (de agente, en [Agentes](/ajustes/agentes)).

## Forma y vida

- Empiezan por `jh_pat_` (persona) o `jh_agt_` (agente), seguido de 40 caracteres. El prefijo permite que los escáneres de secretos los reconozcan.
- **Se muestran una sola vez**, al crearlos. jighub guarda solo su huella SHA-256: no puede enseñártelo después.
- **Vencen siempre**: 30 días por defecto y 90 como máximo.
- Se anota el último uso, con su IP.

## Alcance

Un token puede, como mucho, lo que su titular puede, y además solo lo que su alcance declara: una lista de permisos (`project.read`, `project.comment`, `project.propose`, `project.land`, `project.checks` (reportar estados de CI), `project.deploy` (apuntar despliegues, sin escribir en el tronco), `project.approve`, `project.settings`, `org.project.create` (crear proyectos), `project.create` (crear proyectos nuevos vacíos; no vale en un token limitado a proyectos concretos, y un agente crea donde puede quien responde por él), `org.read`, `user.read`, `user.saved_replies`, `user.community`, `user.notifications` (marcar como leídos tus avisos; un agente, solo los suyos), `project.security_reports` (leer y escribir reportes de seguridad privados; solo en el token personal que creas para ti: no lo incluye ningún otro, ni lo tienen agentes, aplicaciones ni MCP)) y, si quieres, proyectos concretos. Un token nunca crea tokens ni concede accesos. Esas acciones se hacen con la sesión de una persona.

Tres permisos van aparte y solo en un token personal que creas para ti: `issues.export` (llevarse los issues de un proyecto en un archivo), `issues.import` (traerlos) y `org.webhooks` (manejar por la API los [webhooks](/ayuda/webhooks) de tus organizaciones). Ningún otro permiso los incluye y uno no vale por otro. Para los de issues hace falta además mantener el proyecto; para `org.webhooks`, ser dueño de la organización y no recortar el token a proyectos. No los tiene nunca un agente, un trabajo de CI ni una aplicación conectada. En una organización que exige SSO piden además que el token esté autorizado (ver más abajo).

Un **token de propuesta** lleva solo leer y proponer.

## En una organización que exige SSO

Si una organización exige inicio de sesión único, tus tokens personales y los de tus agentes, las aplicaciones que autorizaste y las sesiones de `jig` y de la terminal no valen allí hasta que los autorizas, con una sesión SSO vigente de esa organización. Se hace en [Ajustes, SSO y tokens](/ajustes/sso), donde también se ve qué está autorizado y se retira; antes te pedirá «confirma que eres tú». Tiene que ser desde tu propia sesión (passkey o tu acceso normal) a la que sumas el inicio de sesión único: si entraste directamente con él, solo ves lo ya autorizado para esa organización y puedes retirarlo. Al aprobar una máquina o una aplicación, la pantalla dice dónde falta autorizarla y te lleva allí. Sin autorizar, la credencial solo ve lo público de la organización y la API contesta `403 sso_required` con la dirección donde se autoriza. `jig` no muestra ese aviso: el proyecto no aparece hasta que autorizas la sesión, y entra en unos 5 minutos.

La autorización se anula sola si sales de la organización, la baja llega por SCIM, desvinculas tu inicio de sesión único o se desactiva la cuenta. Al rotar un token, el nuevo se autoriza aparte. Los agentes de la organización y CI no necesitan autorización.

## El token de un agente de organización

Un token sin lista de proyectos solo lo emite o lo rota quien tiene, en cada proyecto y organización donde el agente tiene rol, al menos ese rol. Con lista, hace falta poder leer cada proyecto de ella y tener en él al menos el rol del agente. En los dos casos hay que cumplir además lo que exige cada organización que el token alcanza, como el segundo factor, el inicio de sesión único o la duración máxima.

## Tokens de agente que no cumplen (dueños)

En un agente de organización, el SSO y los dos pasos se comprueban al emitir o rotar su token, no cada vez que se usa. Por eso un token emitido antes de encender la exigencia sigue entrando. Los de un agente de una persona no: a esos se les exige en cada petición a través de ella.

Con alguna de las dos encendida, la pestaña **Seguridad** de la organización lista esos tokens en **Tokens de agente que no cumplen**, y al encenderla te lleva allí. Salen los emitidos antes de encenderla o antes de que el agente tuviera acceso a la organización, y los que emitió un miembro que hoy no tiene dos pasos ni passkey. Se ve el agente, su responsable, quién lo emitió si es miembro y la última vez que se usó; del token de un agente de otra organización no se ve ni el nombre.

**Quitar acceso** (o **Quitar el acceso a todos**) pide confirmar que eres tú y vale solo para tu organización:

- En las demás el token sigue igual. Si llevaba lista de proyectos pierde los tuyos, y si no le queda ninguno se revoca.
- En la tuya solo le queda lo público, y no se deshace: tampoco al rotarlo, al darle al agente un rol nuevo ni al apagar la exigencia. Para volver a entrar hay que emitir un token nuevo, que pasa por lo que exiges.
- Un token ya emitido hacia jig vale como mucho 5 minutos más.

## Rotar y revocar

Rotar crea otro con los mismos permisos y proyectos. Dura lo mismo que el anterior, nunca más: si era de 7 días, el nuevo vale 7. El anterior sigue valiendo como mucho 24 horas, para que lo cambies sin cortar nada. Si se filtró, no lo rotes: revócalo, que deja de valer al instante. Desactivar un agente revoca sus tokens.

## Aviso de caducidad

jighub avisa en [Para mirar](/para-mirar) y por correo 7 días antes de que caduque un token, y otra vez cuando caduca. El de un token personal te llega a ti; el de un agente tuyo, a ti; el de un agente de una organización, a quienes son dueñas, igual que los tokens SCIM y las políticas de identidad de CI. Sale una sola vez: rotar o renovar empieza la cuenta de nuevo, y revocar lo cierra. El token que dura 7 días o menos solo avisa al caducar, y el de un día o menos no avisa. El correo se apaga en [Ajustes de avisos](/ajustes/avisos).

## Cuánto se usa

En [Ajustes, Tokens, Uso](/ajustes/tokens/uso) se ve, de los últimos 30 días, cuántas peticiones hizo cada token tuyo y cada aplicación que autorizaste, cuántas fueron errores, cuántas rechazó el límite por minuto y las 10 rutas más usadas. La página de cada agente tiene la suya, para quien puede administrarlo, y la de una aplicación enseña a quien la hizo el total de todas las personas que la usan, sin decir quiénes.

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
