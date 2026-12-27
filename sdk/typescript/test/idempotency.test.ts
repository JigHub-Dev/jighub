import { test } from "node:test";
import assert from "node:assert/strict";
import { Client } from "../src/index.ts";

type Reply = Response | Error;

function fake(...replies: Reply[]) {
  const sent: Record<string, string>[] = [];
  const fetch = async (url: string, init: RequestInit) => {
    sent.push({ ...(init.headers as Record<string, string>) });
    const reply = replies.shift();
    assert.ok(reply, "petición de más: " + url);
    if (reply instanceof Error) throw reply;
    return reply;
  };
  const waits: number[] = [];
  const client = new Client("https://hub.example.com", { fetch, sleep: async (ms) => void waits.push(ms) });
  return { client, sent, waits };
}

const json = (body: unknown, status = 200, headers: Record<string, string> = {}) =>
  new Response(JSON.stringify(body), { status, headers });

const issues = "/api/v1/projects/acme/api/issues";

test("una creación lleva la misma clave en todos sus reintentos y otra en la llamada siguiente", async () => {
  const f = fake(
    new TypeError("fetch failed"),
    json({ error: { code: "request_in_progress" } }, 409, { "Retry-After": "5" }),
    json({}, 429, { "Retry-After": "1" }),
    json({ number: 1 }, 201),
    json({ number: 2 }, 201),
  );
  assert.deepEqual(await f.client.request("POST", issues, { body: {} }), { number: 1 });
  await f.client.request("POST", issues, { body: {} });
  const keys = f.sent.map((headers) => headers["Idempotency-Key"]);
  assert.match(keys[0]!, /^[0-9a-f]{32}$/);
  assert.deepEqual(keys.slice(1, 4), [keys[0], keys[0], keys[0]]);
  assert.notEqual(keys[4], keys[0]);
  assert.deepEqual(f.waits, [1000, 5000, 1000]);
});

test("la clave de quien llama manda", async () => {
  const f = fake(json({}, 201));
  await f.client.request("POST", issues, { body: {} }, { headers: { "idempotency-key": "mia" } });
  assert.equal(f.sent[0]!["idempotency-key"], "mia");
  assert.equal(f.sent[0]!["Idempotency-Key"], undefined);
});

test("los demás POST no llevan clave ni se repiten", async () => {
  const f = fake(new TypeError("fetch failed"));
  await assert.rejects(f.client.request("POST", "/api/v1/projects/acme/api/proposals/1/merge"), TypeError);
  assert.equal(f.sent.length, 1);
  assert.equal(f.sent[0]!["Idempotency-Key"], undefined);
});

test("si no vuelve, una creación se rinde a los 30 s diciendo que no se sabe", async () => {
  const f = fake(...Array.from({ length: 7 }, () => new TypeError("fetch failed")));
  await assert.rejects(f.client.request("POST", issues, { body: {} }), /no se sabe si la escritura se aplicó/);
  assert.deepEqual(f.waits, [1000, 2000, 4000, 8000, 8000, 7000]);
  assert.equal(new Set(f.sent.map((headers) => headers["Idempotency-Key"])).size, 1);
});
