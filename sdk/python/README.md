# SDK de Python de jighub

Cliente de la API `/api/v1` sobre `urllib`, solo biblioteca estándar. Python 3.9 o posterior. Los tipos (`TypedDict`) y los
servicios (`client.issues`, `client.changes`…) salen de la misma especificación que el SDK de Go. No está publicado en
ningún registro: se instala desde la carpeta (`pip install ./sdk/python`).

```python
import os

from jighub import Client, JighubError

client = Client("https://hub.example.com", os.environ.get("JIGHUB_TOKEN"))

try:
    # una página
    page = client.issues.list("acme", "web", q="is:open", limit=20)
    print(len(page.data), page.next_cursor)

    # todas, pidiendo páginas según se recorren
    for issue in client.issues.list_all("acme", "web"):
        print(issue["number"], issue["title"])
except JighubError as error:
    print(error.status, error.code, error.message, error.request_id)
```

- **Token**: `jh_pat_…` de una persona o `jh_agt_…` de un agente; va en `Authorization: Bearer` y no sigue redirecciones
  a otro origen.
- **Recorrer**: cada lista paginada tiene su `…_all`. Además `client.issues.thread_all(org, project, number)` da los
  comentarios de un issue, y `client.code.search_code_pages`, `search_uses_pages` y `client.changes.search_changes_pages`
  siguen `next` en las búsquedas entre proyectos.
- **Límites**: un 429 se reintenta hasta 3 veces respetando `Retry-After` (`max_retries`, `max_retry_wait`).
- **Reinicios**: ante 502, 503 o una conexión cortada se repite hasta 30 s en total las lecturas y las creaciones; lo demás
  que escribe, solo si consta que no llegó o no se hizo. Si no, el error dice que compruebes antes de repetirlo.
  `RequestOptions(on_response=...)` da `rate_limit` y `rate_remaining`.
- **Sin duplicados**: los POST que crean algo llevan solos una `Idempotency-Key` (la tuya, con
  `RequestOptions(headers=...)`) y también se repiten una vez tras un corte de red.
- **Errores**: `JighubError` con `status`, `code`, `message`, `request_id`, `details` y `retry_after`.
- **ETag**: `RequestOptions(if_none_match=...)` lanza `NotModifiedError` si no cambió; `etag_cache=True` lo hace solo.
- **Archivos**: `client.code.file_raw(...)` da los bytes. Las rutas que suben o bajan archivos adjuntos no están en el SDK.

## Un agente que propone un cambio

[`tests/agent_example.py`](tests/agent_example.py) toma el siguiente issue de la cola, pide el cambio a tu agente (una función
`solve`), lo propone sobre el mismo `@N` que leyó y comenta el issue; si no sale, lo suelta.

## Webhooks

`jighub.webhooks` comprueba la firma `Jighub-Signature` igual que el SDK de Go: HMAC-SHA256 en tiempo constante, 5 minutos
de tolerancia de reloj (`tolerance`, en segundos) y cualquiera de las firmas durante una rotación de secreto. Si no vale
lanza `WebhookError` (`reason`). Con `http.server`:

```python
from jighub import webhooks

body = webhooks.verify_request(secret, self.headers, self.rfile)  # hasta 1 MiB
```

Con otro servidor: `webhooks.verify(secret, cabecera, cuerpo_sin_tocar)`. `webhooks.sign` sirve para probar tu receptor.

Las respuestas son diccionarios con los nombres de la API; las listas, `Page(data, next_cursor)`.

Pruebas: `python3 -m unittest discover -s tests` desde esta carpeta.

El código `*_gen.py` no se edita: `go run ./cmd/sdkgen` desde la raíz del repositorio.
