---
titulo: Enviar la auditoría a tu sistema de seguridad
resumen: Splunk, Datadog, tu propio servidor o un cubo S3 reciben cada hecho nuevo de la auditoría.
grupo: Cuentas y permisos
orden: 24
---

## Quién lo configura

El **dueño de una organización** envía la auditoría de su organización desde **Entrar y seguridad > Auditoría**, con el botón «Envío continuo». Quien **administra la instalación** puede enviar la de todo jighub desde la auditoría de Administración, con el mismo botón. Cada cambio pide confirmar que eres tú. Caben 3 destinos por organización y 3 de instalación.

Se envía lo que pase **desde que creas el destino**. Lo anterior se descarga en la página de auditoría (en una organización, **Entrar y seguridad > Auditoría**; CSV o JSON Lines).

La de toda la instalación la lee y la descarga quien la administra también sin entrar en la web: `jh instalacion auditoria` y
`jh instalacion auditoria exportar --csv`, la herramienta MCP `instance_audit_log` o `GET /api/v1/instance/audit-log`, con un
token sin recortar que lleve marcados `instance.manage` y `org.audit.read`.

## Qué llega

Cada hecho lleva los mismos campos que la exportación en JSON Lines: `id`, `at`, `org`, `actor`, `actor_kind`, `action`, `resource_kind`, `resource_id`, `result`, `ip`, `detail` y, si los hay, `on_behalf_of` y `token_id`. Además lleva `uid`, que no cambia nunca.

**Puede llegar repetido.** Si tu receptor guarda un lote y la confirmación se pierde por el camino, jighub lo manda otra vez. Quita los repetidos por `uid`.

Los lotes salen de uno en uno, los más antiguos primero. Un hecho que tardó en guardarse puede salir en el lote siguiente al de otros posteriores: ordena por `at`.

**Splunk y Datadog.** jighub sigue sus guías y se ha probado contra receptores que las imitan, no contra los servicios de verdad. Usa «Enviar una prueba» y comprueba en tu sistema que el evento llegó.

## Splunk

1. En Splunk, crea un token de HTTP Event Collector, **sin** confirmación de indexado («indexer acknowledgment»).
2. En jighub elige «Splunk (HEC)», pon como dirección `https://tu-splunk:8088/services/collector/event` y el token en «Token del receptor».

Llega con `source` `jighub`, `sourcetype` `jighub:audit` y la hora del hecho en `time`.

## Datadog

1. Crea una API key en Datadog.
2. En jighub elige «Datadog», pon como dirección la del intake de logs de tu sitio (por ejemplo `https://http-intake.logs.datadoghq.eu/api/v2/logs`) y la API key en «Token del receptor».

Llega con `ddsource` y `service` `jighub`, y el hecho dentro del atributo `jighub`. La hora que Datadog pone al log es la de llegada, porque Datadog descarta lo fechado hace más de 18 horas. La hora del hecho está en `jighub.at`.

## Tu propio servidor

Elige «JSON por líneas». Cada petición es un POST con un hecho por línea (`application/x-ndjson`) y la cabecera `Jighub-Batch-Id`, igual en los reintentos del mismo lote. Si pones un token, va en `Authorization: Bearer`.

Responde con un estado 2xx cuando lo hayas guardado. Cualquier otra respuesta se reintenta con el mismo lote. Un 410 pausa el destino. No se siguen redirecciones.

## Comprobar la firma

Toda petición HTTPS va firmada con la clave que jighub te enseña una sola vez al crear el destino:

`Jighub-Signature: t=<segundos>,v1=<hex>`

`v1` es HMAC-SHA256 de `<t>.<cuerpo>` con la clave. Calcúlalo sobre el cuerpo tal como llega y rechaza marcas de tiempo de más de 5 minutos. Es el mismo esquema que el de los [webhooks](/api/#webhooks). Splunk y Datadog no la comprueban: ahí protege el token.

## Cubo S3

Vale AWS S3 y los almacenes compatibles (R2, MinIO). Necesitas el punto de acceso (solo el servidor), el cubo, la región y una clave de acceso que pueda escribir objetos (`s3:PutObject`) en el prefijo. No hace falta que pueda leer ni borrar.

Cada lote es un objeto `<prefijo>audit/AAAA/MM/DD/<primero>-<último>-<cuántos>.jsonl`, con un hecho por línea. Un reintento escribe el mismo objeto. La prueba deja un objeto en `<prefijo>jighub-prueba/`.

## Si falla

El envío espera cada vez más entre intentos: 30 segundos, 2 minutos, 8, 32, y así hasta 6 horas. La página del destino enseña el último error, cuánto hay pendiente y el retraso.

Tras **24 horas** fallando, el destino se **pausa** y quien lo administra recibe un aviso en su bandeja. Lo nuevo sigue apuntado y, al pulsar «Reanudar envío», continúa desde donde quedó. Si tu plan limita cuántos días de auditoría se pueden consultar, lo que haya quedado fuera de ese plazo no se envía, y la página dice cuántos hechos fueron.

Apagar un destino hace lo mismo que la pausa: guarda lo pendiente. Quitarlo lo descarta.

Si creas, cambias, apagas o quitas un destino, los demás dueños reciben un aviso.

Cada destino guarda hasta **50 000 eventos** pendientes. Si se pasa de ahí, se descarta lo más antiguo y no en silencio: la página del destino dice cuántos fueron y de qué fechas, quien lo administra recibe un aviso y queda anotado en la auditoría. Lo descartado no se envía, pero se recupera con la **exportación de la auditoría** eligiendo esas fechas (cada descarga lleva hasta 100 000 filas; si hay más, divide el periodo). El `id` de la exportación es el número que va en el `uid` de cada evento enviado.

## Qué no hace

No envía la historia anterior, no filtra por tipo de hecho, no usa roles de AWS y no borra nada de tu cubo. La [API](/api/) solo deja leer el estado de los destinos.
