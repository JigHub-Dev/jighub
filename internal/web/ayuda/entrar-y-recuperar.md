---
titulo: Entrar, segundo paso y recuperar tu cuenta
resumen: Passkeys, verificación en dos pasos, códigos de recuperación y qué hacer si no puedes entrar.
grupo: Cuentas y permisos
orden: 19
---

## Cómo se entra

En jighub no hay contraseña. Entras con una **passkey**: la guarda tu navegador o tu gestor de contraseñas, y para usarla te pide tu huella, tu cara o un PIN. Según la instalación, también puedes entrar con GitHub, con Google o con el [inicio de sesión único](/ayuda/inicio-de-sesion-unico) de tu organización.

En [Ajustes > Entrar y seguridad > Seguridad](/ajustes/seguridad) añades y quitas passkeys, y vinculas GitHub o Google donde estén disponibles. Conviene tener dos passkeys en sitios distintos, por ejemplo tu ordenador y tu teléfono o una llave de seguridad.

## Verificación en dos pasos

Se activa en [Ajustes > Entrar y seguridad > Dos pasos](/ajustes/dos-pasos) y necesita una app de autenticación en el teléfono. jighub te pide el código de la app al entrar con GitHub, Google o un enlace de recuperación. Con una passkey no lo pide, porque la passkey ya cuenta como dos factores.

1. Pulsa **Activar verificación en dos pasos**.
2. Escanea el código QR, o escribe la clave en tu app.
3. Escribe el código de 6 dígitos que muestra la app.
4. Guarda los diez **códigos de recuperación**. No se vuelven a mostrar y cada uno sirve una sola vez.

En la misma página generas códigos nuevos, que dejan sin efecto los anteriores, o desactivas la verificación. Si una organización tuya exige dos pasos y no tienes ninguna passkey, no la puedes desactivar.

Tras varios códigos mal escritos seguidos, jighub bloquea un rato el código de la app y te avisa. Los códigos de recuperación y tus passkeys siguen sirviendo.

Una organización puede [exigir el segundo paso](/ayuda/reglas) para abrir sus proyectos.

## Si no puedes entrar

En la pantalla de entrar, pulsa **No puedo entrar**.

- Si tienes otra passkey, o vinculaste GitHub o Google, entra con eso.
- Si perdiste la passkey y la instalación envía correo, escribe el correo de tu cuenta. Te llega un código, que vale 10 minutos, y un enlace, que vale 24 horas y una sola vez. Con cualquiera de los dos creas una passkey nueva. Si activaste los dos pasos, se te pide además el código de la app o uno de recuperación.
- Sin correo, o sin acceso a él, pide un enlace de un solo uso a quien administra la instalación. Vale 15 minutos. En la nube, escribe a soporte. Cada vez que se crea uno para tu cuenta recibes un aviso de seguridad, también por correo si tienes dirección: si no lo pediste, habla con quien administra.
- Si perdiste el teléfono y también los códigos de recuperación, solo la administración de la instalación puede quitar la verificación en dos pasos.

Recuperar la cuenta cierra tus otras sesiones. No borra las passkeys anteriores: quita en Seguridad las que ya no tengas. Tampoco revoca por sí solo tus [tokens](/ayuda/tokens) ni tus máquinas: si alguien pudo verlos, asegura la cuenta.

## Si alguien pudo entrar en tu cuenta

En [Ajustes > Entrar y seguridad > Seguridad](/ajustes/seguridad), **Asegurar la cuenta** cierra las demás sesiones y, si la eliges, quita una passkey. Para cambiar tu única passkey, añade antes la nueva. La casilla **Revocar también tokens, máquinas y aplicaciones** viene marcada: deja sin efecto tus tokens y los de tus agentes, las sesiones de `jig login` y de la terminal, los ejecutores que registraste y las aplicaciones que autorizaste. La CI, los scripts y las máquinas que los usen dejan de funcionar hasta que crees tokens nuevos o vuelvas a conectarlas. No toca lo de otras personas ni los tokens de los agentes de una organización.

La misma casilla sale en [Sesiones](/ajustes/sesiones) al cerrar todas las demás. Salir de una sesión no desconecta `jig login`.

## Confirmar que eres tú

Casi nada lo pide. Solo lo que cambia cómo entras a tu cuenta (passkeys, verificación en dos pasos, proveedores, correo, cerrarla), lo que crea una credencial (tokens, secretos de aplicación, una máquina o un agente en `/dispositivo`), lo que no tiene vuelta atrás (eliminar para siempre, traspasar un proyecto, cambiar quién es dueño de una organización), el SSO y hacer administrador. La confirmación vale 2 horas, y entrar con tu passkey ya cuenta.

## Tus datos y borrar la cuenta

En [Ajustes > Cuenta y datos > Tus datos](/ajustes/datos) descargas un archivo con lo que jighub guarda de ti. Incluye las preguntas que hicieron tus agentes y lo que contestaste a las de otros; no lo que otra persona respondió a las tuyas.

**Borrar tu propia cuenta todavía no está disponible.**

Relacionado: [Registro de seguridad](/ayuda/registro-de-seguridad), [Permisos, roles y visibilidad](/ayuda/permisos).
