import { test } from "node:test";
import assert from "node:assert/strict";
import { Client } from "../src/index.ts";
import { proposeNextIssue, type Solve } from "./agent-example.ts";

const taken = { taken: true, number: 7, title: "Falla el saludo", brief: "Arregla el saludo." };
const api = "https://hub.example.com/api/v1/projects/acme/web";
const json = (body: unknown) => new Response(JSON.stringify(body));
const noContent = () => new Response(null, { status: 204 });

function client(...responses: Response[]) {
  const calls: { method: string; path: string; body: any }[] = [];
  const fetch = async (url: string, init: RequestInit) => {
    const res = responses.shift();
    assert.ok(res, "petición de más: " + url);
    calls.push({ method: init.method!, path: url.slice(api.length), body: init.body ? JSON.parse(String(init.body)) : null });
    return res;
  };
  return { calls, client: new Client("https://hub.example.com", { token: "jh_agt_prueba", fetch }) };
}

test("toma un issue y propone el cambio", async () => {
  const f = client(json(taken), json({ tip: 42 }), json({ content: "hola" }), json({ number: 3, url: "u" }), json({}));
  const solve: Solve = async (brief, read) => {
    assert.equal(brief, "Arregla el saludo.");
    return { "hola.txt": (await read("hola.txt")) + "!" };
  };
  const proposal = await proposeNextIssue(f.client, "acme", "web", solve);
  assert.equal(proposal?.number, 3);
  assert.deepEqual(
    f.calls.map((call) => `${call.method} ${call.path}`),
    ["POST /queue/next", "GET /trunk", "GET /file?path=hola.txt&ref=42", "POST /proposals", "POST /issues/7/comments"],
  );
  assert.equal(f.calls[3]?.body.base_tx, 42);
  assert.equal(f.calls[3]?.body.body, "fixes #7");
  assert.deepEqual(f.calls[3]?.body.files, [{ path: "hola.txt", content: "hola!" }]);
});

test("suelta el issue si no hay cambio o si falla, sin copiar el texto del error", async () => {
  const empty = client(json(taken), json({ tip: 42 }), noContent());
  assert.equal(await proposeNextIssue(empty.client, "acme", "web", async () => ({})), undefined);
  assert.equal(empty.calls.at(-1)?.path, "/issues/7/queue/release");
  assert.deepEqual(Object.keys(empty.calls.at(-1)?.body).sort(), ["reason", "tried"]);

  const failing = client(json(taken), json({ tip: 42 }), noContent());
  const solve: Solve = async () => {
    throw new Error("secreto que no debe salir");
  };
  await assert.rejects(proposeNextIssue(failing.client, "acme", "web", solve), /secreto/);
  assert.doesNotMatch(JSON.stringify(failing.calls.at(-1)?.body), /secreto/);
});

test("nada que tomar", async () => {
  const f = client(json({ taken: false }));
  assert.equal(await proposeNextIssue(f.client, "acme", "web", async () => ({})), undefined);
  assert.equal(f.calls.length, 1);
});
