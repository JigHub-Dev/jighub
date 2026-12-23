// Firma y verificación de las entregas de webhooks de jighub. Es la misma cuenta que hacen el servidor y el SDK de Go:
// `Jighub-Signature: t=<segundos>,v1=<hex>` con v1 = HMAC-SHA256(secreto, "<t>.<cuerpo>"). La marca de tiempo va dentro de lo
// firmado: quien recibe rechaza las entregas viejas (repetición). Usa Web Crypto: vale en Node y en el navegador.

/** Cabeceras de cada entrega. */
export const WebhookHeaders = {
  event: "Jighub-Event",
  delivery: "Jighub-Delivery",
  eventId: "Jighub-Event-Id",
  signature: "Jighub-Signature",
} as const;

/** Lo más viejo que se acepta por costumbre. */
export const DEFAULT_WEBHOOK_TOLERANCE_MS = 5 * 60_000;

/** Lo más grande que lee `verifyWebhookRequest`. */
const MAX_BODY_BYTES = 1 << 20;

export type WebhookErrorReason = "malformed" | "timestamp" | "mismatch" | "too_large";

const messages: Record<WebhookErrorReason, string> = {
  malformed: "firma mal formada",
  timestamp: "la marca de tiempo está fuera de la tolerancia",
  mismatch: "la firma no coincide",
  too_large: "el cuerpo es demasiado grande",
};

/** Una entrega que no se debe aceptar. */
export class WebhookError extends Error {
  readonly reason: WebhookErrorReason;

  constructor(reason: WebhookErrorReason) {
    super("jighub: " + messages[reason]);
    this.name = "WebhookError";
    this.reason = reason;
  }
}

export interface WebhookOptions {
  /** Lo más viejo (o adelantado) que se acepta, en milisegundos (5 minutos); 0 no comprueba la hora. */
  toleranceMs?: number;
  /** La hora contra la que comparar (para las pruebas). */
  now?: Date;
}

/** Firma un cuerpo. Sirve para probar tu receptor. */
export async function signWebhook(secret: string, at: Date, body: Uint8Array | string): Promise<string> {
  const t = String(Math.floor(at.getTime() / 1000));
  return `t=${t},v1=${await digest(secret, t, body)}`;
}

/**
 * Comprueba la cabecera `Jighub-Signature` de una entrega con el cuerpo tal cual llegó (sin volver a codificarlo) y lanza
 * `WebhookError` si no vale. Una cabecera con varias firmas v1 (durante una rotación de secreto) vale si alguna coincide.
 */
export async function verifyWebhook(
  secret: string,
  header: string | null | undefined,
  body: Uint8Array | string,
  options: WebhookOptions = {},
): Promise<void> {
  let ts = "";
  const signatures: string[] = [];
  for (const part of (header ?? "").split(",")) {
    const item = part.trim();
    const eq = item.indexOf("=");
    if (eq < 0) continue;
    const key = item.slice(0, eq);
    if (key === "t") ts = item.slice(eq + 1);
    else if (key === "v1") signatures.push(item.slice(eq + 1));
  }
  // Un entero de 64 bits, como lo lee el servidor; se firma su forma normal.
  if (!/^[+-]?\d+$/.test(ts) || signatures.length === 0) throw new WebhookError("malformed");
  const seconds = BigInt(ts);
  if (seconds !== BigInt.asIntN(64, seconds)) throw new WebhookError("malformed");

  const tolerance = options.toleranceMs ?? DEFAULT_WEBHOOK_TOLERANCE_MS;
  // Las dos negaciones hacen que una tolerancia o una hora que no son números rechacen en vez de dejar pasar.
  if (!(tolerance <= 0)) {
    const age = (options.now ?? new Date()).getTime() - Number(seconds) * 1000;
    if (!(Math.abs(age) <= tolerance)) throw new WebhookError("timestamp");
  }
  const want = await digest(secret, String(seconds), body);
  let found = false;
  for (const signature of signatures) found = sameText(signature, want) || found;
  if (!found) throw new WebhookError("mismatch");
}

/** Lee el cuerpo de una petición entrante (hasta 1 MiB), comprueba su firma y lo devuelve. */
export async function verifyWebhookRequest(secret: string, request: Request, options: WebhookOptions = {}): Promise<Uint8Array> {
  const body = await readLimited(request);
  await verifyWebhook(secret, request.headers.get(WebhookHeaders.signature), body, options);
  return body;
}

async function digest(secret: string, t: string, body: Uint8Array | string): Promise<string> {
  // Con un secreto vacío (una variable sin poner) cualquiera podría firmar.
  if (!secret) throw new TypeError("jighub: falta el secreto del webhook");
  const encoder = new TextEncoder();
  const prefix = encoder.encode(t + ".");
  const content = typeof body === "string" ? encoder.encode(body) : body;
  const data = new Uint8Array(prefix.length + content.length);
  data.set(prefix);
  data.set(content, prefix.length);
  const key = await crypto.subtle.importKey("raw", encoder.encode(secret), { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  const mac = new Uint8Array(await crypto.subtle.sign("HMAC", key, data));
  return Array.from(mac, (byte) => byte.toString(16).padStart(2, "0")).join("");
}

/** Comparación en tiempo constante; como la de Go, solo la longitud se nota. */
function sameText(a: string, b: string): boolean {
  if (a.length !== b.length) return false;
  let diff = 0;
  for (let i = 0; i < a.length; i++) diff |= a.charCodeAt(i) ^ b.charCodeAt(i);
  return diff === 0;
}

async function readLimited(request: Request): Promise<Uint8Array> {
  const chunks: Uint8Array[] = [];
  let size = 0;
  if (request.body) {
    const reader = request.body.getReader();
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      size += value.length;
      if (size > MAX_BODY_BYTES) {
        await reader.cancel();
        throw new WebhookError("too_large");
      }
      chunks.push(value);
    }
  }
  const body = new Uint8Array(size);
  let offset = 0;
  for (const chunk of chunks) {
    body.set(chunk, offset);
    offset += chunk.length;
  }
  return body;
}
