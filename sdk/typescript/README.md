# SDK de TypeScript de jighub

Cliente de la API `/api/v1` sobre `fetch`, sin dependencias. Node 20.3 o posterior, o un navegador. Los tipos y los servicios
(`client.issues`, `client.changes`…) salen de la misma especificación que el SDK de Go. No está publicado en ningún registro.

```ts
import { Client, JighubError } from "./sdk/typescript/src/index.ts"; // Node 22.18+ ejecuta TypeScript tal cual

const client = new Client("https://hub.example.com", { token: process.env.JIGHUB_TOKEN });

try {
  // una página
  const page = await client.issues.list("acme", "web", { q: "is:open", limit: 20 });
  console.log(page.data.length, page.next_cursor);

  // todas, pidiendo páginas según se recorren
  for await (const issue of client.issues.listAll("acme", "web")) {
    console.log(issue.number, issue.title);
  }
} catch (error) {
  if (error instanceof JighubError) console.error(error.status, error.code, error.detail, error.requestId);
  else throw error;
}
```

- **Token**: `jh_pat_…` de una persona o `jh_agt_…` de un agente; va en `Authorization: Bearer`.
- **Recorrer**: cada lista paginada tiene su `…All`. Además `client.issues.threadAll(org, project, number)` da los
  comentarios de un issue, y `client.code.searchCodePages`, `searchUsesPages` y `client.changes.searchChangesPages` siguen
  `next` en las búsquedas entre proyectos.
- **Límites**: un 429 se reintenta hasta 3 veces respetando `Retry-After` (`maxRetries`, `maxRetryWaitMs`). `onResponse` de
  cada llamada da `rateLimit`.
- **Sin duplicados**: los POST que crean algo llevan solos una `Idempotency-Key` (la tuya, con `headers` en la llamada).
- **Reinicios**: ante 502, 503 o una conexión cortada se repite hasta 30 s en total las lecturas y las creaciones; lo demás
  que escribe, solo si consta que no llegó o no se hizo. Si no, el error dice que compruebes antes de repetirlo.
- **Errores**: `JighubError` con `status`, `code`, `detail`, `requestId`, `details` y `retryAfter`.
- **ETag**: `ifNoneMatch` en una llamada lanza `NotModifiedError` si no cambió; `etagCache: true` lo hace solo.
- **Archivos**: `client.code.fileRaw(...)` da los bytes. Las rutas que suben o bajan archivos adjuntos no están en el SDK.

## Un agente que propone un cambio

[`test/agent-example.ts`](test/agent-example.ts) toma el siguiente issue de la cola, pide el cambio a tu agente (una función
`solve`), lo propone sobre el mismo `@N` que leyó y comenta el issue; si no sale, lo suelta.

## Webhooks

`verifyWebhook` comprueba la firma `Jighub-Signature` igual que el SDK de Go: HMAC-SHA256 en tiempo constante, 5 minutos de
tolerancia de reloj (`toleranceMs`) y cualquiera de las firmas durante una rotación de secreto. Si no vale lanza
`WebhookError` (`reason`). Con una `Request` de `fetch`:

```ts
const body = await verifyWebhookRequest(secret, request); // bytes tal cual llegaron, hasta 1 MiB
```

Con otro servidor: `await verifyWebhook(secret, cabecera, cuerpoSinTocar)`. `signWebhook` sirve para probar tu receptor.

Compilar a JavaScript: `npm install && npm run build` (deja `dist/`). Pruebas: `npm test` (Node 22.18+).

El código `*_gen.ts` no se edita: `go run ./cmd/sdkgen` desde la raíz del repositorio.
