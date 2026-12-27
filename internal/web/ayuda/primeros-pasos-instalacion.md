---
titulo: Primeros pasos de una instalación nueva
resumen: Qué conviene configurar al instalar jighub y qué pasa si falta.
grupo: Empezar
orden: 20
---

## Dónde está

En Administración, pestaña «Primeros pasos». Solo la ve quien administra la instalación. Cada punto se marca solo, con la configuración y los datos de la instalación. No consulta servicios de fuera.

## Los puntos

| Punto | Dónde se arregla |
| --- | --- |
| Dirección pública con TLS | `JIGHUB_BASE_URL` con `https://`, y `JIGHUB_DEV` apagado |
| Passkey o segundo factor en tu cuenta | Ajustes > Entrar y seguridad > Seguridad |
| Correo saliente | `JIGHUB_SMTP_ADDR` y `JIGHUB_SMTP_FROM` |
| Respaldos | `JIGHUB_BACKUP_STATUS_DIR`, la carpeta donde el respaldo deja la hora del último que terminó bien. El estado se ve en Administración, Respaldos |
| Conexión con jigd | `JIGHUB_JIGD_SOCKET` o `JIGHUB_JIGD_URL` |
| Primer proyecto | Crear proyecto |
| Invitar a alguien más | Miembros de la organización |

Después de cambiar una variable hay que reiniciar jighub.

En la nube no salen la dirección con TLS, el primer proyecto ni las invitaciones.

Para unir una propuesta de otra persona, jig tiene que dejar que jighub anote quién la escribió (`act_as`). Con `JIGHUB_JIGD_URL` (compose, Helm, Coolify) ya va en cada token y no hay que configurar nada. Con `JIGHUB_JIGD_SOCKET` hay que añadir al `jigd.toml` de jigd el usuario del sistema con el que corre jighub y reiniciar jigd:

```toml
[delegates]
allow = ["usuario-de-jighub"]
```

## Lo borrado de verdad

De fábrica (`JIGHUB_PURGA=contar`) no se elimina nada de forma definitiva: se cuenta lo que se eliminaría. Si al arrancar tras restaurar un respaldo vuelve algo que se había eliminado, no se borra: queda apartado (la cuenta no entra, la imagen no se sirve, un proyecto con textos eliminados queda cerrado) y se avisa a la administración, que decide en «Borrados restaurados». Con `JIGHUB_PURGA=borrar` se eliminan los comentarios que borró quien los escribió, pasados 30 días.

## Ocultar el aviso

Mientras falte algo, el panel de Administración lo avisa. El aviso se puede ocultar en este navegador; la pestaña sigue ahí y desde ella se puede volver a mostrar.

La misma lista sale con `jh instalacion pasos`, con la herramienta MCP `instance_setup` o en `GET /api/v1/instance/setup`.

## Respaldos, escrituras sin terminar y avisos

Todo esto es para quien administra una instalación propia.

- **Respaldos**: en [Administración, Respaldos](/admin/respaldos) se ve el último respaldo completo, cuánto ocupa, si se comprobó y la última restauración de prueba buena. Donde la instalación lo permite, **Pedir uno ahora** lo encarga sin esperar a su hora. Lo mismo con `jh instalacion respaldos [pedir]`, las herramientas MCP `instance_backups` y `request_instance_backup` o `GET` y `POST /api/v1/instance/backups`.
- **Proyectos sin terminar**: [Administración, Importaciones](/admin/importaciones) lista lo que dejó en `jig` la creación de un proyecto desde una plantilla que no acabó, y que sigue contando en la cuota de quien la pidió. **Quitar el apunte** no borra nada en `jig`. Lo mismo con `jh instalacion importaciones [olvidar <id>]`, `instance_import_leftovers` y `forget_import_leftover` o `/api/v1/instance/import-leftovers`.
- **Correo cuando algo falla**: con correo configurado, jighub escribe a la administración si el respaldo falla o se atrasa, si el disco llega al 80 % o si hay trabajos de fondo descartados. En un servidor con `JIGHUB_ALERT_EMAIL` avisa en su lugar el vigilante del servidor.
- **Aviso de versión nueva**: viene apagado. Se enciende con `JIGHUB_UPDATE_CHECK_URL`; jighub pregunta como mucho una vez al día, sin mandar datos de la instalación, y lo dice en la portada de Administración.

