import { test } from "node:test";
import assert from "node:assert/strict";
import { signWebhook, verifyWebhook, verifyWebhookRequest, WebhookHeaders } from "../src/index.ts";

// El mismo vector que las pruebas del SDK de Go (sdk/go/jighub/webhooks) y del servidor.
const secret = "whsec_vector_fijo";
const time = 1_700_000_000;
const body = '{"event":"ping","id":"evt_1"}';
const header = "t=1700000000,v1=8d06a3b30e564e7fc9b836cf79708e8b4860818ebe87314fa2c013380d9b4c5b";
const now = new Date((time + 60) * 1000);
const later = (ms: number) => new Date(time * 1000 + ms);

test("firma igual que el servidor y el SDK de Go", async () => {
  assert.equal(await signWebhook(secret, new Date(time * 1000 + 999), body), header);
  assert.equal(await signWebhook(secret, new Date(time * 1000), new TextEncoder().encode(body)), header);
});

test("acepta la firma buena y rechaza cuerpo o secreto distintos", async () => {
  await verifyWebhook(secret, header, body, { now });
  await verifyWebhook(secret, " t=1700000000 , " + header.slice(header.indexOf("v1=")), body, { now });
  await assert.rejects(verifyWebhook(secret, header, body + " ", { now }), { reason: "mismatch" });
  await assert.rejects(verifyWebhook("otro", header, body, { now }), { reason: "mismatch" });
});

test("tolerancia de reloj en los dos sentidos; 0 no mira la hora", async () => {
  await verifyWebhook(secret, header, body, { now: later(5 * 60_000) });
  await verifyWebhook(secret, header, body, { now: later(-5 * 60_000) });
  await assert.rejects(verifyWebhook(secret, header, body, { now: later(5 * 60_000 + 1) }), { reason: "timestamp" });
  await assert.rejects(verifyWebhook(secret, header, body, { now: later(-5 * 60_000 - 1) }), { reason: "timestamp" });
  await assert.rejects(verifyWebhook(secret, header, body, { now, toleranceMs: Number.NaN }), { reason: "timestamp" });
  await verifyWebhook(secret, header, body, { now: later(86_400_000), toleranceMs: 0 });
});

test("cabeceras mal formadas y secreto vacío", async () => {
  for (const bad of ["", "basura", "t=abc,v1=00", "t=1700000000", "v1=00", "t=1.5,v1=00", "t=99999999999999999999,v1=00"]) {
    await assert.rejects(verifyWebhook(secret, bad, body, { now }), { reason: "malformed" }, bad);
  }
  await assert.rejects(verifyWebhook(secret, null, body, { now }), { reason: "malformed" });
  await assert.rejects(verifyWebhook("", header, body, { now }), TypeError);
});

test("durante una rotación vale cualquiera de las v1", async () => {
  const old = await signWebhook("whsec_viejo", new Date(time * 1000), body);
  const both = header + "," + old.slice(old.indexOf("v1="));
  await verifyWebhook(secret, both, body, { now });
  await verifyWebhook("whsec_viejo", both, body, { now });
  await assert.rejects(verifyWebhook("whsec_otro", both, body, { now }), { reason: "mismatch" });
});

test("verifyWebhookRequest devuelve el cuerpo y corta por encima de 1 MiB", async () => {
  const request = async (content: string) =>
    new Request("https://receptor.example.com/hook", {
      method: "POST",
      body: content,
      headers: { [WebhookHeaders.signature]: await signWebhook(secret, new Date(), content) },
    });
  const got = await verifyWebhookRequest(secret, await request(body));
  assert.equal(new TextDecoder().decode(got), body);
  await assert.rejects(verifyWebhookRequest(secret, await request("a".repeat((1 << 20) + 1))), { reason: "too_large" });
});
