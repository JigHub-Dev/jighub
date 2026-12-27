---
titulo: Copiar la configuración a otra organización
resumen: Si llevas varias organizaciones, compáralas y trae a una lo que ya pusiste en otra.
grupo: Cuentas y permisos
orden: 31
---

Para quien lleva varias organizaciones (una agencia, una empresa con filiales). Hay que ser dueño de las dos.

## Comparar

En la organización que quieres dejar como la otra, en sus ajustes: **Seguridad > Seguridad**, **Comparar o copiar la configuración de otra organización tuya**, y escribe el nombre corto de la de origen. No cambia nada.

Sin abrir la web: `jh org config comparar <organización> <origen>`, `compare_org_settings` por MCP o `GET /api/v1/orgs/{org}/config-compare?from=` en la API. Con un token hace falta `org.security.read` marcado.

Se compara:

- **Privilegios de los miembros**: quién crea proyectos y equipos, hasta qué visibilidad, el permiso base y quién da acceso a gente de fuera.
- **Seguridad**: dos pasos o passkey, duración de la sesión, miembros y avisos por correo solo de tus dominios, aprobación de los accesos nuevos y rol máximo de los agentes.
- **Roles propios**, por nombre.
- **Equipos**, por nombre corto.

## Copiar

Solo en la web, con tu sesión y confirmando que eres tú. Marcas lo que quieres y pulsas **Copiar lo marcado**. Cada ajuste se guarda como si lo cambiaras en su formulario, con las mismas comprobaciones: para exigir dos pasos tienes que cumplirlo tú, para limitar a tus dominios hace falta uno verificado en la de destino, y un límite de sesión que la tuya ya supere te pide confirmar. Si uno no sale, los demás sí y se dice cuál falló y por qué.

La copia **no le da más a nadie**:

- Un ajuste solo se copia si endurece. Lo que aflojaría se enseña y se cambia a mano.
- Un equipo que falta se crea **sin personas ni accesos**, con su descripción y su reparto de revisiones. Solo queda dentro de otro si ese otro se crea en la misma copia. Los que ya están no se tocan.
- Un rol propio que falta se crea, sin ponérselo a nadie. A uno que ya está puesto no se le suman permisos. Si se le quitan, sus titulares los pierden y la comparación lo avisa. La base de un rol no se cambia.
- No se borra nada de la de destino.

No se copian personas, accesos, secretos, el inicio de sesión único, los dominios, los tokens, los webhooks ni las [reglas de la organización](/ayuda/reglas).

Si algo cambia en una de las dos entre la comparación y la copia, ese cambio no se aplica y vuelve a salir.

En la auditoría de la de destino queda cada ajuste cambiado y, además, una entrada con la organización de origen.
