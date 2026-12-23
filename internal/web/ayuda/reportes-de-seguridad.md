---
titulo: Reportes de seguridad
resumen: Cómo contar un fallo en privado, quién lo ve y cómo publica un aviso quien mantiene.
grupo: Comunidad
orden: 38
---

Si encuentras un fallo de seguridad en un proyecto, no lo cuentes en un issue: cualquiera que lo lea podría aprovecharlo antes de que esté arreglado. Entra en **Seguridad, Reportes** del proyecto (`/{org}/{proyecto}/reportes-de-seguridad`) y pulsa **Reportar un fallo**.

## Quién lo ve

- Quien lo envía y quien mantiene el proyecto. Nadie más, tampoco quien contribuye.
- Los avisos de «Para mirar» y el correo dicen que hay algo en ese proyecto, sin título ni texto.
- No sale en la actividad, en los webhooks ni en la API de eventos.

## Reportar

Escribe un título, qué pasa y cómo reproducirlo, y las versiones afectadas si las sabes. No pegues contraseñas ni datos de otras personas. Marca la casilla si quieres que te nombren cuando se publique. Cada persona puede enviar 3 reportes por proyecto y día. Los agentes no reportan: lo hace la persona que responde por ellos.

## Si mantienes el proyecto

1. Responde en la conversación privada.
2. **Aceptar como fallo**, o **Descartar** diciendo por qué. Si además es spam, márcalo (en la terminal, `--spam`): baja los cupos internos de quien lo envió, no publica nada y se deshace al reabrirlo. Lo hace una persona.
3. Cuando esté arreglado, escribe el **Aviso público**: qué pasa, a qué versiones afecta y el `@N` que lo arregla. Lo que se publica es solo ese texto, y lo lee quien puede leer el proyecto.

Puedes corregir o retirar un aviso, y borrar un reporte entero: el borrado no se puede deshacer.

Por ahora no hay identificadores CVE ni adjuntos.

## Por la API

Las mismas operaciones están en `/api/v1/projects/{org}/{proyecto}/security-reports`. Piden un [token](/ayuda/tokens) con `project.security_reports`, que ningún otro permiso incluye; los agentes no pueden usarlo. No hay herramientas MCP.
