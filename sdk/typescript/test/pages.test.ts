import { test } from "node:test";
import assert from "node:assert/strict";
import { Client } from "../src/index.ts";

function client(...bodies: unknown[]) {
  const urls: string[] = [];
  const fetch = async (url: string) => {
    assert.ok(bodies.length, "petición de más: " + url);
    urls.push(url.slice("https://hub.example.com/api/v1".length));
    return new Response(JSON.stringify(bodies.shift()));
  };
  return { urls, client: new Client("https://hub.example.com", { fetch }) };
}

test("las búsquedas siguen next y dan cada respuesta", async () => {
  const f = client({ matches: 1, next: "acme/web" }, { matches: 2 });
  const seen: number[] = [];
  for await (const page of f.client.code.searchCodePages("hola")) seen.push(page.matches);
  assert.deepEqual(seen, [1, 2]);
  assert.deepEqual(f.urls, ["/search/code?q=hola", "/search/code?after=acme%2Fweb&q=hola"]);
});

test("usos y cambios también, y un next repetido no da vueltas", async () => {
  const uses = client({ next: "a" }, { next: "a" });
  let pages = 0;
  for await (const _ of uses.client.code.searchUsesPages("acme/web", "Saluda")) pages++;
  assert.equal(pages, 2);

  const changes = client({ next: "b" }, {});
  pages = 0;
  for await (const _ of changes.client.changes.searchChangesPages("arreglo")) pages++;
  assert.equal(pages, 2);
  assert.match(changes.urls[1]!, /after=b/);
});

test("threadAll recorre el hilo entero", async () => {
  const f = client({ thread: [{ body: "uno" }], thread_next_cursor: "c2" }, { thread: [{ body: "dos" }] });
  const seen: string[] = [];
  for await (const comment of f.client.issues.threadAll("acme", "web", "7")) seen.push(comment.body!);
  assert.deepEqual(seen, ["uno", "dos"]);
  assert.match(f.urls[1]!, /cursor=c2/);
});
