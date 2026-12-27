// Cliente de jighub sobre `fetch`, sin dependencias: token, reintentos, Idempotency-Key, errores, ETag.

import { JighubError, NotModifiedError } from "./errors.ts";
import { isCreation, newIdempotencyKey } from "./idempotency.ts";
import { DOWN_TEXT, explain, likeRestart, notSent, outage, Outage, UNKNOWN_TEXT } from "./outage.ts";
import { expandPath, follow } from "./page.ts";
import { ChangesService, CodeService, GeneratedClient, IssuesService } from "./services_gen.ts";
import type { ChangesSearchChangesParams, CodeSearchCodeParams, CodeSearchUsesParams } from "./services_gen.ts";
import type { RequestInput, RequestOptions, ResponseInfo } from "./transport.ts";
import type * as T from "./types_gen.ts";

/** Versión del SDK; va en el User-Agent. */
export const VERSION = "0.1.0";

const MAX_CACHE_ENTRIES = 256;

export interface ClientOptions {
  /** `jh_pat_…` de una persona o `jh_agt_…` de un agente. Sin token el cliente es anónimo y solo lee proyectos públicos. */
  token?: string;
  /** Otro `fetch` (proxy, pruebas). */
  fetch?: (url: string, init: RequestInit) => Promise<Response>;
  /** Nombre de tu aplicación, delante del User-Agent del SDK. */
  userAgent?: string;
  /**
   * Reintentos de una petición que recibió 429 (3 por defecto; 0 no reintenta nunca). Las creaciones se repiten además ante un
   * 409 `request_in_progress`. Con la instalación reiniciándose (502, 503 o conexión cortada) se repite hasta 30 s en total:
   * las lecturas, las creaciones con su Idempotency-Key y, de lo demás que escribe, solo lo que consta que no llegó o no se hizo.
   */
  maxRetries?: number;
  /** Lo más que se espera en un reintento (60 000). Si Retry-After pide más, no se espera y se lanza el 429. */
  maxRetryWaitMs?: number;
  /** Tiempo máximo de cada petición (30 000; 0 lo quita). */
  timeoutMs?: number;
  /** Guarda en memoria las lecturas con su ETag y las revalida: un 304 se contesta con lo guardado. */
  etagCache?: boolean;
  /** Cómo esperar entre reintentos (para las pruebas). */
  sleep?: (ms: number, signal?: AbortSignal) => Promise<void>;
}

/** Servicio de código con lo que no sale de la especificación: los bytes de un archivo y recorrer las búsquedas. */
export class CodeServiceWithRaw extends CodeService {
  /**
   * Los bytes de un archivo tal cual (`?format=raw`, hasta 2 MiB). `ref` es `tip` (lo que hay si no se pone) o un número de
   * cambio (`12` o `@12`). `trunk` es el tronco del que se lee (sin él, el principal). Para el archivo con sus metadatos usa `file`. Permiso del token: `project.read`.
   */
  async fileRaw(org: string, project: string, path: string, ref?: string, trunk?: string, options?: RequestOptions): Promise<Uint8Array> {
    const url = expandPath("/api/v1/projects/{org}/{project}/file", { org, project });
    return this.c.request("GET", url, { query: { format: "raw", path, ref, trunk }, raw: true }, options);
  }

  /** `searchCode` en todos los proyectos, siguiendo `next` hasta el final. */
  searchCodePages(q: string, params?: CodeSearchCodeParams, options?: RequestOptions): AsyncGenerator<T.CodeSearch, void, void> {
    return follow(params?.after, (after) => this.searchCode(q, { ...params, after }, options), (result) => result.next);
  }

  /** `searchUses` en todos los proyectos, siguiendo `next` hasta el final. */
  searchUsesPages(
    project: string,
    name: string,
    params?: CodeSearchUsesParams,
    options?: RequestOptions,
  ): AsyncGenerator<T.SymbolUses, void, void> {
    return follow(params?.after, (after) => this.searchUses(project, name, { ...params, after }, options), (result) => result.next);
  }
}

/** Cambios, con el recorrido de la búsqueda en todos los proyectos. */
export class ChangesServiceWithPages extends ChangesService {
  /** `searchChanges`, siguiendo `next` hasta el final. */
  searchChangesPages(
    q: string,
    params?: ChangesSearchChangesParams,
    options?: RequestOptions,
  ): AsyncGenerator<T.ChangeSearch, void, void> {
    return follow(params?.after, (after) => this.searchChanges(q, { ...params, after }, options), (result) => result.next);
  }
}

/** Issues, con el recorrido del hilo. */
export class IssuesServiceWithThread extends IssuesService {
  /** Todos los comentarios del hilo de un issue, pidiendo páginas según se recorren. */
  async *threadAll(org: string, project: string, number: string, options?: RequestOptions): AsyncGenerator<T.Comment, void, void> {
    const pages = follow(
      undefined,
      (cursor) => this.get(org, project, number, { limit: 100, cursor }, options),
      (issue) => issue.thread_next_cursor,
    );
    for await (const issue of pages) yield* issue.thread ?? [];
  }
}

/** Cliente de una instalación de jighub. Los servicios (`client.changes`, `client.issues`…) salen de la especificación. */
export class Client extends GeneratedClient {
  override readonly code: CodeServiceWithRaw = new CodeServiceWithRaw(this);
  override readonly changes: ChangesServiceWithPages = new ChangesServiceWithPages(this);
  override readonly issues: IssuesServiceWithThread = new IssuesServiceWithThread(this);

  private readonly base: string;
  private readonly options: ClientOptions;
  private readonly cache = new Map<string, { etag: string; body: string }>();

  /** `baseUrl` es la raíz de la instalación, por ejemplo `https://hub.example.com`. */
  constructor(baseUrl: string, options: ClientOptions = {}) {
    super();
    this.base = baseUrl.replace(/\/+$/, "");
    this.options = options;
  }

  async request<R>(method: string, path: string, input: RequestInput = {}, options: RequestOptions = {}): Promise<R> {
    const url = this.base + path + queryString(input.query);
    const headers: Record<string, string> = { Accept: "application/json" };
    const { token, userAgent } = this.options;
    headers["User-Agent"] = (userAgent ? userAgent.trim() + " " : "") + "jighub-typescript/" + VERSION;
    if (token?.trim()) headers["Authorization"] = "Bearer " + token.trim();
    let body: string | undefined;
    if (input.body !== undefined) {
      body = JSON.stringify(input.body);
      headers["Content-Type"] = "application/json";
    }
    const useCache = !!this.options.etagCache && method === "GET" && !input.raw && !options.ifNoneMatch;
    const hit = useCache ? this.cache.get(url) : undefined;
    const ifNoneMatch = options.ifNoneMatch ?? hit?.etag;
    if (ifNoneMatch) headers["If-None-Match"] = ifNoneMatch;
    Object.assign(headers, options.headers);
    // Una clave por llamada, la misma en sus reintentos; la de quien llama manda.
    const creation = isCreation(method, path);
    if (creation && !Object.keys(headers).some((name) => name.toLowerCase() === "idempotency-key")) {
      headers["Idempotency-Key"] = newIdempotencyKey();
    }

    const maxRetries = this.options.maxRetries ?? 3;
    const maxWait = this.options.maxRetryWaitMs ?? 60_000;
    const send = this.options.fetch ?? ((u: string, init: RequestInit) => fetch(u, init));

    const read = method === "GET" || method === "HEAD";
    const down = new Outage(creation);
    const pause = (ms: number) => (this.options.sleep ?? sleep)(ms, options.signal);
    let odd = 0; // repeticiones por un nombre o un plazo
    let throttled = 0; // 429 y 409 `request_in_progress`, que van por maxRetries
    let doubt: { error: unknown } | undefined; // el primer envío que pudo aplicarse sin decirlo
    // Tras un envío que pudo aplicarse, ese es el error, salvo que lo último lo aclare (`status` 0: no aclara nada).
    const final = (status: number, error: unknown) =>
      doubt && creation && (status === 0 || status === 401 || status === 429 || status >= 500) ? doubt.error : error;
    for (let attempt = 1; ; attempt++) {
      let res: Response;
      let received: Uint8Array | undefined;
      try {
        res = await send(url, { method, headers, body, signal: this.signal(options.signal) });
        // Se lee aquí para que un corte a media respuesta cuente como corte.
        if (res.ok) received = new Uint8Array(await res.arrayBuffer());
      } catch (error) {
        if (maxRetries === 0 || options.signal?.aborted) throw final(0, error);
        const sent = !notSent(error);
        const repeatable = read || creation;
        let said = error;
        if (sent && !read) {
          said = explain(UNKNOWN_TEXT, error);
          doubt ??= { error: said };
        }
        if (sent && !repeatable) throw said;
        if (!likeRestart(error)) {
          if (!repeatable || odd > 0) throw final(0, said);
          odd++;
        }
        const wait = down.wait(0, maxWait);
        if (wait === undefined) throw final(0, sent ? said : explain(DOWN_TEXT, error));
        await pause(wait);
        continue;
      }
      options.onResponse?.(responseInfo(res, attempt));

      if (res.status === 429 || (creation && res.status === 409 && (await errorFrom(res.clone())).code === "request_in_progress")) {
        const wait = retryAfterMs(res.headers, throttled + 1);
        if (throttled < maxRetries && wait !== undefined && wait <= maxWait) {
          throttled++;
          await res.body?.cancel();
          await pause(wait);
          continue;
        }
        const error = await errorFrom(res, wait === undefined ? undefined : Math.ceil(wait / 1000));
        throw final(res.status === 409 ? 0 : res.status, error);
      }
      if (res.status === 502 || res.status === 503) {
        const { notDone, stop } = outage(await res.clone().text().catch(() => ""));
        const asked = res.headers.get("Retry-After") ? retryAfterMs(res.headers, 1) : undefined;
        const unsure = !read && !notDone;
        const error = await errorFrom(res, asked === undefined ? undefined : Math.ceil(asked / 1000), unsure ? UNKNOWN_TEXT : stop ? undefined : DOWN_TEXT);
        if (unsure) doubt ??= { error };
        if (stop || maxRetries === 0 || (!read && !creation && !notDone)) throw final(res.status, error);
        const wait = down.wait(asked ?? 0, maxWait);
        if (wait === undefined) throw final(res.status, error);
        await pause(wait);
        continue;
      }
      if (res.status === 304) {
        if (hit) return decode(hit.body) as R;
        throw new NotModifiedError(res.headers.get("X-Request-Id") ?? undefined);
      }
      if (!res.ok) throw final(res.status, await errorFrom(res));
      if (input.raw) return received as R;

      const text = new TextDecoder().decode(received);
      const etag = res.headers.get("ETag");
      if (useCache && etag) this.remember(url, { etag, body: text });
      return decode(text) as R;
    }
  }

  private signal(signal: AbortSignal | undefined): AbortSignal | undefined {
    const ms = this.options.timeoutMs ?? 30_000;
    if (ms <= 0) return signal;
    const timeout = AbortSignal.timeout(ms);
    return signal ? AbortSignal.any([signal, timeout]) : timeout;
  }

  private remember(url: string, entry: { etag: string; body: string }): void {
    if (!this.cache.has(url) && this.cache.size >= MAX_CACHE_ENTRIES) {
      const oldest = this.cache.keys().next();
      if (!oldest.done) this.cache.delete(oldest.value);
    }
    this.cache.set(url, entry);
  }
}

/** Los parámetros sin valor (`undefined`, `null` o vacíos) no se mandan. */
function queryString(query: Record<string, unknown> | undefined): string {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query ?? {})) {
    if (value !== undefined && value !== null && value !== "") params.set(key, String(value));
  }
  const text = params.toString();
  return text ? "?" + text : "";
}

function decode(text: string): unknown {
  if (!text.trim()) return undefined;
  try {
    return JSON.parse(text);
  } catch {
    throw new Error("jighub: respuesta que no se entiende");
  }
}

function responseInfo(res: Response, attempts: number): ResponseInfo {
  const info: ResponseInfo = {
    status: res.status,
    headers: res.headers,
    etag: res.headers.get("ETag") ?? "",
    requestId: res.headers.get("X-Request-Id") ?? "",
    attempts,
  };
  const [limit, remaining, reset] = ["Limit", "Remaining", "Reset"].map((name) => res.headers.get("X-RateLimit-" + name));
  if (limit && remaining && reset) {
    info.rateLimit = { limit: Number(limit), remaining: Number(remaining), reset: new Date(Number(reset) * 1000) };
  }
  return info;
}

/** Retry-After en milisegundos (segundos o fecha). Sin la cabecera, 1 s, 2 s, 4 s…; `undefined` si no se entiende. */
function retryAfterMs(headers: Headers, attempt: number): number | undefined {
  const value = headers.get("Retry-After")?.trim();
  if (!value) return 1000 * 2 ** Math.min(attempt - 1, 6);
  if (/^\d+$/.test(value)) return Number(value) * 1000;
  const date = Date.parse(value);
  return Number.isNaN(date) ? undefined : Math.max(date - Date.now(), 0);
}

/** `note` se añade al mensaje; en una respuesta que no es de la API (la página de un proxy) es el mensaje. */
async function errorFrom(res: Response, retryAfter?: number, note?: string): Promise<JighubError> {
  const text = await res.text().catch(() => "");
  let error: { code?: string; message?: string; request_id?: string; details?: unknown } | undefined;
  try {
    error = (JSON.parse(text) as { error?: typeof error }).error;
  } catch {
    // no era de la API (un proxy, por ejemplo)
  }
  const fallback = text.trim().slice(0, 200) || res.statusText;
  return new JighubError({
    status: res.status,
    code: error?.code,
    message: note ? (error?.message ? error.message + " " + note : note) : error?.message || (error?.code ? "" : fallback),
    requestId: error?.request_id || (res.headers.get("X-Request-Id") ?? undefined),
    details: error?.details,
    retryAfter,
  });
}

function sleep(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) {
      reject(signal.reason);
      return;
    }
    const abort = () => {
      clearTimeout(timer);
      reject(signal?.reason);
    };
    const timer = setTimeout(() => {
      signal?.removeEventListener("abort", abort);
      resolve();
    }, ms);
    signal?.addEventListener("abort", abort, { once: true });
  });
}
