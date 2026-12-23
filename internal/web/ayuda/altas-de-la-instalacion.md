---
titulo: Quién puede crear una cuenta
resumen: Cerrar las altas de la instalación sin reiniciar el servidor, y qué dominios de correo entran.
grupo: Cuentas y permisos
orden: 24
---

## Dónde está

En Administración, pestaña «Altas». Solo la ve quien administra la instalación. Guardar pide confirmar que eres tú.

## Qué se puede cerrar

- **Registro**: dejarlo «Solo con invitación» o «Cerrado» aunque la configuración del servidor lo tenga abierto.
- **Solo estos dominios de correo**: quien se da de alta por su cuenta necesita una dirección demostrada de uno de ellos.
- **Dominios que no abren cuenta**: se suman a los de usar y tirar, con sus subdominios.

Nada de esto toca las cuentas que ya existen, ni las invitaciones de quien administra la instalación. Cerrado, el enlace de otra persona, el inicio de sesión único y SCIM de una organización que no configuró la administración dejan de crear cuentas.

Desde la web solo se cierra. Para abrir más hay que cambiar `JIGHUB_SIGNUP` o `JIGHUB_SIGNUP_DOMAINS` y reiniciar.

## Sin entrar en la web

En el servidor: `jighub admin registro` dice lo que rige; `jighub admin registro cerrar` corta las altas, `invitacion` las deja con invitación y `como-config` quita todo lo puesto desde la administración. Los dominios se ponen con `jighub admin registro dominios empresa.com,otra.com` y `jighub admin registro bloqueados malo.example`; `ninguno` quita la lista.

Desde la terminal: `jh instalacion registro` lo enseña y `jh instalacion registro poner --modo cerrado --dominios empresa.com --bloqueados ninguno` lo cambia. Lo que no digas se queda como está.

Para agentes: las herramientas MCP `instance_registration` y `set_instance_registration`, que solo cierra (con invitación,
cerrado, dominios bloqueados o admitidos); quitar un cierre se hace aquí, con `jh` o en el servidor. En la API, `GET` y `PUT /api/v1/instance/registration` (`closed_by_admin`, `admin_domains`, `admin_blocked_domains`).

Todo pide la cuenta de quien administra, con un token sin límite de proyectos ni de organizaciones que lleve `instance.manage`. El token no pasa la confirmación de identidad que pide la web. Cada cambio queda en la auditoría.
