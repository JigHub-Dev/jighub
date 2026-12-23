import { test } from "node:test";
import assert from "node:assert/strict";
import { Client, JighubError, NotModifiedError } from "../src/index.ts";

type Call = { url: string; init: RequestInit };

function fake(...responses: Response[]) {
  const calls: Call[] = [];
  const fetch = async (url: string, init: RequestInit) => {
    calls.push({ url, init });
    const res = responses.shift();
    assert.ok(res, "petición de más: " + url);
    return res;
  };
  return { calls, fetch };
}

const json = (body: unknown, status = 200, headers: Record<string, string> = {}) =>
  new Response(JSON.stringify(body), { status, headers });

const headersOf = (call: Call) => call.init.headers as Record<string, string>;

test("manda el token, la ruta escapada y solo los parámetros puestos", async () => {
  const f = fake(json({ data: [], next_cursor: null }));
  const client = new Client("https://hub.example.com/", { token: "jh_pat_prueba", fetch: f.fetch });
  await client.issues.list("acme", "a/b", { limit: 5 });
  assert.equal(f.calls[0]?.url, "https://hub.example.com/api/v1/projects/acme/a%2Fb/issues?limit=5");
  assert.equal(headersOf(f.calls[0]!)["Authorization"], "Bearer jh_pat_prueba");
});

test("listAll sigue el cursor hasta el final", async () => {
  const f = fake(json({ data: [{ number: 1 }], next_cursor: "c2" }), json({ data: [{ number: 2 }], next_cursor: null }));
  const client = new Client("https://hub.example.com", { fetch: f.fetch });
  const seen: number[] = [];
  for await (const issue of client.issues.listAll("acme", "web")) seen.push(issue.number);
  assert.deepEqual(seen, [1, 2]);
  assert.match(f.calls[1]!.url, /cursor=c2/);
});

test("reintenta un 429 esperando Retry-After", async () => {
  const waits: number[] = [];
  const f = fake(json({}, 429, { "Retry-After": "7" }), json({ data: [], next_cursor: null }));
  const client = new Client("https://hub.example.com", { fetch: f.fetch, sleep: async (ms) => void waits.push(ms) });
  await client.issues.list("acme", "web");
  assert.deepEqual(waits, [7000]);
});

test("no espera más de lo permitido", async () => {
  const f = fake(json({ error: { code: "rate_limited", message: "espera" } }, 429, { "Retry-After": "600" }));
  const client = new Client("https://hub.example.com", { fetch: f.fetch });
  await assert.rejects(client.issues.list("acme", "web"), (error: unknown) => {
    assert.ok(error instanceof JighubError);
    assert.equal(error.code, "rate_limited");
    assert.equal(error.retryAfter, 600);
    return true;
  });
});

test("un error de la API trae código, mensaje y request_id", async () => {
  const f = fake(json({ error: { code: "not_found", message: "No existe.", request_id: "r1" } }, 404));
  const client = new Client("https://hub.example.com", { fetch: f.fetch });
  await assert.rejects(client.issues.list("acme", "web"), { status: 404, code: "not_found", detail: "No existe.", requestId: "r1" });
});

test("304: con ifNoneMatch lanza; con la caché contesta lo guardado", async () => {
  const f = fake(
    new Response(null, { status: 304 }),
    json({ data: [{ number: 1 }], next_cursor: null }, 200, { ETag: '"a"' }),
    new Response(null, { status: 304 }),
  );
  const client = new Client("https://hub.example.com", { fetch: f.fetch, etagCache: true });
  await assert.rejects(client.issues.list("acme", "web", {}, { ifNoneMatch: '"x"' }), NotModifiedError);
  await client.issues.list("acme", "web");
  const again = await client.issues.list("acme", "web");
  assert.equal(again.data.length, 1);
  assert.equal(headersOf(f.calls[2]!)["If-None-Match"], '"a"');
});

test("un parámetro de ruta vacío o con puntos no sale de la máquina", async () => {
  const f = fake();
  const client = new Client("https://hub.example.com", { fetch: f.fetch });
  await assert.rejects(client.issues.list("acme", ".."), TypeError);
  await assert.rejects(client.issues.list("", "web"), TypeError);
  assert.equal(f.calls.length, 0);
});

test("fileRaw devuelve los bytes", async () => {
  const f = fake(new Response("hola"));
  const client = new Client("https://hub.example.com", { fetch: f.fetch });
  const bytes = await client.code.fileRaw("acme", "web", "a.txt");
  assert.equal(new TextDecoder().decode(bytes), "hola");
  assert.match(f.calls[0]!.url, /format=raw&path=a\.txt$/);
});
