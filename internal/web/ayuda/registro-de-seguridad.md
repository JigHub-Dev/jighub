---
titulo: Registro de seguridad de tu cuenta
resumen: Qué ha pasado con tu cuenta, desde dónde y quién lo hizo.
grupo: Cuentas y permisos
orden: 25
---

## Dónde está

En [Ajustes > Entrar y seguridad > Avanzado > Registro de seguridad](/ajustes/registro). Solo tú ves el tuyo.

## Qué sale

- Entradas, salidas, sesiones cerradas y códigos de dos pasos incorrectos.
- Intentos fallidos de entrar que se sabe que eran de tu cuenta, con la dirección desde la que se hicieron.
- Passkeys, verificación en dos pasos, formas de entrar y correo.
- Tokens y aplicaciones o máquinas que autorizaste o retiraste.
- Altas, cambios de rol y bajas en organizaciones.
- Cuando alguien te suma a un equipo o acepta tu petición, con quién lo aprobó.
- Lo que la administración o un directorio cambió en tu cuenta.

Cuando lo hizo otra persona, ves qué pasó y en calidad de qué actuó, pero no su nombre ni su dirección IP. Las excepciones: la entrada en un equipo dice quién la aprobó, y un intento de entrada fallido dice desde qué dirección se hizo.

## Intentos de entrada fallidos

Salen cuando jighub sabe de qué cuenta eran sin fiarse de lo que escribe quien intenta entrar:

- Con **passkey**: la que presentó es una de las tuyas y no pasó la comprobación, o la entrada falló después.
- Con **GitHub, Google o el inicio de sesión único**: el proveedor confirmó que era tu cuenta allí, ya vinculada aquí, y jighub no la dejó entrar (por ejemplo, porque la cuenta estaba desactivada).

De cada forma de entrar se anotan como mucho tres por hora; el tercero avisa de que puede haber más.

Si no fuiste tú: con una passkey, quítala en [Seguridad](/ajustes/seguridad) y añade otra; con un proveedor, cambia la contraseña allí y revisa sus sesiones.

## Qué no sale

Los demás intentos **no aparecen**: jighub no sabe de qué cuenta eran, o no lo comprobó. Por ejemplo, una passkey que no es tuya, una respuesta del proveedor que no se pudo verificar, una cuenta de GitHub o Google que no está vinculada (aunque use tu correo) o un enlace de recuperación que ya no sirve. Que no veas ninguno no quiere decir que no los haya habido. Sí salen los códigos de dos pasos incorrectos y las confirmaciones de identidad fallidas.

## Filtrar y descargar

Elige un tipo y un rango de fechas. Sin fecha inicial salen los últimos 30 días. **Descargar CSV** baja lo que cumple los filtros, y la descarga queda anotada en el registro.

## Si algo no es tuyo

Cierra esa sesión en [Sesiones](/ajustes/sesiones), revoca el token en [Tokens](/ajustes/tokens) y quita la forma de entrar en [Seguridad](/ajustes/seguridad). Para cortarlo todo de una vez, usa **Asegurar la cuenta** en Seguridad ([qué hace](/ayuda/entrar-y-recuperar)).

## Si entraste con el inicio de sesión único

Depende de la instalación. En la de una sola empresa, si esa entrada te abre toda la cuenta, también abre el registro. En la nube, y donde la sesión solo abre lo de su organización, entra con tu passkey, GitHub, Google o «No puedo entrar».
