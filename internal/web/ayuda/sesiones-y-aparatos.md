---
titulo: Sesiones y aparatos
resumen: Ver y cerrar todo lo que puede actuar con tu cuenta o la de tus agentes sin volver a entrar.
grupo: Cuentas y permisos
orden: 20
---

En [Ajustes > Entrar y seguridad > Sesiones](/ajustes/sesiones) está junto todo lo que puede actuar sin volver a entrar:

- **Navegadores** donde tienes la sesión abierta.
- **`jh` y `jig login`**, con el nombre de la máquina.
- **Aplicaciones** y clientes MCP que autorizaste.
- **Tokens**.

De cada uno se ve cuándo se usó por última vez y desde qué dirección. No se ve nunca su valor. Los ejecutores están aparte, en [Máquinas](/ajustes/maquinas).

Ves lo tuyo y lo de tus agentes. Si eres dueño de una organización, también lo de sus agentes. Nadie ve lo de otra cuenta.

## Cerrar

**Cerrar** quita ese acceso ya: quien lo usaba tiene que volver a entrar o necesita un token nuevo. El token que una máquina de `jig` ya tenga vale como mucho 5 minutos más. En cada agente, **Cerrar todo** quita lo suyo de una vez. Lo que se cierra no se recupera.

Cerrar lo tuyo no para a tus agentes: ellos y los tokens que no cierres o revoques siguen activos. Se paran en [Ajustes, Agentes](/ajustes/agentes); los de una organización, en sus **Agentes > Agentes**.

Si algo no lo reconoces, ciérralo y [asegura la cuenta](/ayuda/entrar-y-recuperar).

## Desde la terminal, la API o MCP

```sh
jh sesiones
jh sesion cerrar token 0b0e…          # la clase y el id de la lista
jh sesion cerrar-todas --cuenta mi-bot
```

Por la API son `GET /api/v1/user/sessions`, `DELETE /api/v1/user/sessions/{clase}/{id}` y `POST /api/v1/user/sessions/close-all`. Por MCP, `my_sessions`, `close_session` y `close_all_sessions`.

Tu token necesita el permiso **Ver y cerrar sesiones y credenciales de la cuenta** (`account.sessions`): se marca al crearlo, al aprobar `jh` o al autorizar el cliente MCP. Un agente no lo necesita: con su token ve y cierra lo suyo, y nada de quien responde por él.

`cerrar-todas` deja abierta la credencial con la que lo pides.
