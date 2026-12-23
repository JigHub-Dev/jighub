---
titulo: Aviso en la pantalla de entrada
resumen: Poner un aviso de uso o unas condiciones donde se entra y donde se crea la cuenta.
grupo: Cuentas y permisos
orden: 24
---

## Qué es

Un texto de quien administra la instalación que se enseña en «Entrar», en «Crear una cuenta» y en la entrada con inicio de sesión único: quién puede usar el sistema, que la actividad queda registrada, o a quién preguntar. No se acepta ni se cierra: está siempre ahí. Para avisar de algo puntual a quien ya ha entrado está el aviso de la instalación.

Es texto plano, de hasta 2000 caracteres, un párrafo por línea. Lo ve cualquiera que llegue a la entrada, así que no pongas en él nada interno.

## Cómo se pone

Solo quien administra la instalación.

- En el servidor: `jighub admin aviso-entrada poner "Solo personal autorizado."`; con `poner -` lee varias líneas de la entrada estándar; `jighub admin aviso-entrada quitar`.
- Desde la terminal: `jh instalacion aviso-entrada`, `jh instalacion aviso-entrada poner "…"` y `quitar`.
- Para agentes: las herramientas MCP `instance_signin_notice` y `set_instance_signin_notice`; en la API, `GET` y `PUT /api/v1/instance/signin-notice`.

Las condiciones de uso legales, las que se aceptan al crear una cuenta, son otra cosa y siguen donde estaban.
