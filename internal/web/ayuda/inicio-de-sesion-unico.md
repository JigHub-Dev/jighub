---
titulo: Inicio de sesión único de una organización
resumen: Entrar con la cuenta de tu empresa, cómo se conecta el proveedor y qué pasa con tus tokens.
grupo: Cuentas y permisos
orden: 28
---

Una organización puede conectar el proveedor de identidad de su empresa (Okta, Entra ID, Keycloak, Google Workspace u otro) por **OpenID Connect** o por **SAML 2.0**. No hay ninguno conectado hasta que se configura.

En la nube este acceso todavía no está abierto: solo lo configura y lo usa la administración de la instalación.

## Entrar

Cuando hay una conexión activa, la pantalla de entrar muestra **Entrar con SSO**. Escribes tu correo de trabajo y jighub te lleva al proveedor de tu empresa. La organización también puede repartir su propia dirección de entrada.

- En la instalación de una empresa, la conexión puede crear tu cuenta y sumarte a la organización la primera vez, con el rol que ella fije y nunca como dueño. Si no tiene esa alta automática, solo entra quien ya es miembro.
- En la nube, si ya tenías cuenta, te deja una invitación que aceptas tú.
- Si ya tienes una cuenta con ese correo y no está vinculada, entra primero como siempre y después usa **Entrar con SSO**. jighub te pregunta antes de vincularlas: quien administra el acceso de tu empresa podrá entrar en tu cuenta en esa organización.
- Si tienes la [verificación en dos pasos](/ayuda/entrar-y-recuperar), se te puede pedir el código también por aquí.

Una sesión que empieza con el inicio de sesión único suele abrir solo lo de esa organización. Para tus ajustes y para lo demás, entra con tu passkey o como entres siempre. En una instalación de una sola empresa puede abrir la cuenta entera.

## Conectarlo (dueños)

En la organización, **Entrar y seguridad > Seguridad**, apartado **Inicio de sesión único**.

1. **Dominios.** Añade el dominio de los correos de trabajo (por ejemplo ejemplo.com), crea en su DNS el registro TXT que muestra la página y pulsa **Verificar**.
2. **Conexión.** Elige OpenID Connect o SAML, copia en tu proveedor la dirección que te da jighub y rellena lo que el proveedor te entregue.
3. **Probar y activar.** Haz una entrada de prueba, que no crea cuentas ni sesiones, y activa la conexión.
4. **Exigir inicio de sesión único**, si quieres. Los miembros solo abren lo de la organización con una sesión que entró por el proveedor hace menos de las horas que fijes. Para encenderlo, tu propia sesión tiene que haber entrado así.

Si encienden la exigencia, tus tokens, aplicaciones y sesiones de terminal no valen en esa organización hasta que [los autorizas](/ayuda/tokens).

Los tokens y las sesiones de agentes de organización abiertos antes de exigirlo dejan de entrar en ella (una credencial ya entregada a `jig` vale como mucho 5 minutos más). Quien es dueño los ve en **Entrar y seguridad > Seguridad** y puede [quitarles el acceso](/ayuda/tokens) del todo.

## Rol y equipo según los grupos

En la pantalla de la conexión, **Grupos del proveedor**, una dueña dice qué recibe quien llega con un grupo: un rol (lector, contribuidor o mantenedor), un equipo o las dos cosas. Si varias reglas dan rol, vale el más alto; si ninguna, el de la conexión.

- Se aplica **al sumarse** a la organización. A quien ya es miembro no se le cambia el rol ni se le mete o saca de equipos; para mantenerlo al día usa SCIM.
- Un grupo nunca hace dueño a nadie, no abre nada fuera de la organización y no quita la verificación en dos pasos de la persona.
- Tu proveedor tiene que mandar los grupos: en OIDC, el claim `groups` del id_token; en SAML, un atributo como `groups` o `memberOf`. Si usa otro nombre, escríbelo en esa misma sección.
- La entrada de prueba dice qué grupos llegaron y qué daría cada uno.

## Cuando alguien no puede entrar

Abajo en la pantalla de la conexión salen las **entradas rechazadas** de los últimos 30 días: en qué paso se quedó cada una, el motivo completo y qué revisar. Las ven las dueñas de la organización. Todo queda además en la auditoría (`sso.login.failed`).

## Ver el estado sin entrar en la web

`jh seguridad identidad acme` enseña la conexión (activa, probada, qué caduca, qué da cada grupo del proveedor, entradas rechazadas) y la sincronización SCIM (última llamada del proveedor, personas, equipos y tokens). Por la API, `GET /api/v1/orgs/{org}/identity`; por MCP, `identity_status`. Solo dueñas; un token o un agente necesita **`org.security.read`** marcado. Cambiar algo se hace en la web.

## Antes de que algo caduque

Una conexión activa se rompe cuando caduca el secreto del cliente (OIDC), el certificado de firma del proveedor o el del SP (SAML). jighub avisa a las dueñas 30 días antes, en Avisos y por correo, y otra vez cuando caduca. La pantalla de la conexión lo dice arriba.

La fecha de los certificados sale de ellos. La del secreto no la da el proveedor: escríbela en la conexión.

## Altas y bajas desde tu directorio (SCIM)

En **Entrar y seguridad > Seguridad**, **Aprovisionamiento SCIM**, un dueño crea un token para que el proveedor de identidad dé de alta y de baja a las personas y maneje los equipos de la organización. El token se muestra una sola vez y siempre vence. SCIM no nombra dueños ni los quita. Una baja saca a la persona de la organización, pero no borra su cuenta ni lo que escribió. Si el alta de un grupo grande se corta a medias, jighub termina de llenarlo solo a los pocos minutos, sin volver a meter a quien el proveedor haya quitado entretanto.

Relacionado: [Permisos, roles y visibilidad](/ayuda/permisos), [Reglas de la organización](/ayuda/reglas).
