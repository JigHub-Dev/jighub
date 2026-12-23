// Lo que comparten el cliente (client.ts) y los servicios generados (services_gen.ts).

/** Lo que un método generado manda en una llamada. */
export interface RequestInput {
  query?: Record<string, unknown>;
  body?: unknown;
  /** La respuesta no es JSON: se devuelve como bytes. */
  raw?: boolean;
}

/** Ajustes de una sola llamada. */
export interface RequestOptions {
  /** ETag que ya tienes: si el contenido no cambió, la llamada lanza `NotModifiedError`. */
  ifNoneMatch?: string;
  /** Cabeceras añadidas a esta llamada. */
  headers?: Record<string, string>;
  /** Para cancelar la llamada, también mientras espera un reintento. */
  signal?: AbortSignal;
  /** Recibe el estado, el ETag y los límites de uso de cada respuesta. */
  onResponse?: (info: ResponseInfo) => void;
}

/** Datos de la respuesta HTTP que no están en el resultado. */
export interface ResponseInfo {
  status: number;
  headers: Headers;
  etag: string;
  requestId: string;
  /** Peticiones hechas: más de una si hubo reintentos por 429. */
  attempts: number;
  /** `X-RateLimit-*`: el tope por minuto, lo que queda y cuándo se renueva. */
  rateLimit?: { limit: number; remaining: number; reset: Date };
}

export interface Transport {
  request<R>(method: string, path: string, input?: RequestInput, options?: RequestOptions): Promise<R>;
}
