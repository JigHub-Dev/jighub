// El servidor de mentira aplica la escritura y corta o pierde la respuesta: repetir a ciegas la aplicaría dos veces.

import { test } from "node:test";
import assert from "node:assert/strict";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { Client } from "../src/index.ts";

type Step = "cut" | "proxy" | "unsure" | "not-done" | "ok";

async function fake(t: { after(fn: () => void): void }, ...steps: Step[]) {
  const seen = { requests: 0, applied: 0, keys: new Set<string>(), waits: [] as number[] };
  const server = createServer((req, res) => {
    const step = steps[Math.min(seen.requests++, steps.length - 1)]!;
    const key = req.headers["idempotency-key"] as string | undefined;
    req.resume();
    req.on("end", () => {
      if (req.method !== "GET" && step !== "not-done" && !(key && seen.keys.has(key))) {
        seen.applied++;
        if (key) seen.keys.add(key);
      }
      if (step === "cut") res.socket!.destroy();
      else if (step === "proxy") res.writeHead(502).end("<html>Bad Gateway</html>");
      else if (step === "unsure") res.writeHead(503).end('{"error":{"code":"unavailable","applied":"unknown","retry":{"safe":false}}}');
      else if (step === "not-done") res.writeHead(503, { "Retry-After": "2" }).end('{"error":{"code":"server_busy","applied":"no"}}');
      else res.writeHead(200, { Connection: "close" }).end("{}");
    });
  });
  await new Promise<void>((done) => server.listen(0, "127.0.0.1", done));
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  const url = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const client = new Client(url, { sleep: async (ms) => void seen.waits.push(ms) });
  return { seen, client };
}

const issues = "/api/v1/projects/acme/api/issues";
const merge = "/api/v1/projects/acme/api/proposals/1/merge";

for (const [name, method, path, steps, requests, applied, fails] of [
  ["una escritura aplicada y cortada no se repite", "POST", merge, ["cut", "ok"], 1, 1, /no se sabe si/],
  ["un DELETE aplicado con 502 del proxy no se repite", "DELETE", issues + "/1", ["proxy", "ok"], 1, 1, /no se sabe si/],
  ["una creación dudosa según jighub no se repite", "POST", issues, ["unsure", "ok"], 1, 1, /no se sabe si/],
  ["una creación cortada se repite y entra una vez", "POST", issues, ["cut", "ok"], 2, 1, undefined],
  ["una escritura que no se hizo se repite", "POST", merge, ["not-done", "ok"], 2, 1, undefined],
  ["una lectura aguanta 502 y cortes", "GET", issues, ["proxy", "cut", "ok"], 3, 0, undefined],
] as const) {
  test(name, async (t) => {
    const { seen, client } = await fake(t, ...steps);
    const call = client.request(method, path, method === "POST" ? { body: {} } : {});
    if (fails) await assert.rejects(call, fails);
    else await call;
    assert.equal(seen.requests, requests);
    assert.equal(seen.applied, applied);
  });
}

test("con la conexión negada no salió nada: se repite cualquiera y al final dice que no contesta", async () => {
  const server = createServer();
  await new Promise<void>((done) => server.listen(0, "127.0.0.1", done));
  const url = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  await new Promise((done) => server.close(done));
  const waits: number[] = [];
  const client = new Client(url, { sleep: async (ms) => void waits.push(ms) });
  await assert.rejects(client.request("POST", merge, { body: {} }), (error: Error) => {
    assert.match(error.message, /el servidor no contesta \(puede que/);
    assert.doesNotMatch(error.message, /no se sabe/);
    return true;
  });
  assert.equal(waits.length, 6);
});
