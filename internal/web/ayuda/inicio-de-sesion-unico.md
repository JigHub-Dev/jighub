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

En la organización, pestaña **Seguridad**, apartado **Inicio de sesión único**.

1. **Dominios.** Añade el dominio de los correos de trabajo (por ejemplo ejemplo.com), crea en su DNS el registro TXT que muestra la página y pulsa **Verificar**.
2. **Conexión.** Elige OpenID Connect o SAML, copia en tu proveedor la dirección que te da jighub y rellena lo que el proveedor te entregue.
3. **Probar y activar.** Haz una entrada de prueba, que no crea cuentas ni sesiones, y activa la conexión.
4. **Exigir inicio de sesión único**, si quieres. Los miembros solo abren lo de la organización con una sesión que entró por el proveedor hace menos de las horas que fijes. Para encenderlo, tu propia sesión tiene que haber entrado así.

Si encienden la exigencia, tus tokens, aplicaciones y sesiones de terminal no valen en esa organización hasta que [los autorizas](/ayuda/tokens).

Los tokens de agentes de organización emitidos antes siguen entrando. Quien es dueño los ve en la pestaña **Seguridad** y les puede [quitar el acceso](/ayuda/tokens) a su organización.

## Altas y bajas desde tu directorio (SCIM)

En **Seguridad**, **Aprovisionamiento SCIM**, un dueño crea un token para que el proveedor de identidad dé de alta y de baja a las personas y maneje los equipos de la organización. El token se muestra una sola vez y siempre vence. SCIM no nombra dueños ni los quita. Una baja saca a la persona de la organización, pero no borra su cuenta ni lo que escribió.

Relacionado: [Permisos, roles y visibilidad](/ayuda/permisos), [Reglas de la organización](/ayuda/reglas).
