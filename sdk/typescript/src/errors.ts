/** Una respuesta de error de la API: `{"error": {"code", "message", "request_id"}}` más el estado HTTP. */
export class JighubError extends Error {
  /** Estado HTTP. */
  readonly status: number;
  /** Código estable de la API (`not_found`, `rate_limited`…); vacío si la respuesta no era de la API. */
  readonly code: string;
  /** Explicación que manda la API. */
  readonly detail: string;
  /** El mismo valor que la cabecera X-Request-Id; dalo al pedir ayuda. */
  readonly requestId: string;
  /** Datos extra de algunos errores (por ejemplo qué campos fallaron). */
  readonly details: unknown;
  /** En un 429, los segundos que pidió esperar el servidor. */
  readonly retryAfter: number | undefined;

  constructor(init: { status: number; code?: string; message?: string; requestId?: string; details?: unknown; retryAfter?: number }) {
    let text = `jighub: ${init.status}`;
    if (init.code) text += ` ${init.code}`;
    if (init.message) text += `: ${init.message}`;
    if (init.requestId) text += ` (request_id ${init.requestId})`;
    super(text);
    this.name = "JighubError";
    this.status = init.status;
    this.code = init.code ?? "";
    this.detail = init.message ?? "";
    this.requestId = init.requestId ?? "";
    this.details = init.details;
    this.retryAfter = init.retryAfter;
  }
}

/** Lo lanzan las lecturas con `ifNoneMatch` cuando el servidor contesta 304: lo guardado sigue valiendo. */
export class NotModifiedError extends JighubError {
  constructor(requestId?: string) {
    super({ status: 304, message: "sin cambios", requestId });
    this.name = "NotModifiedError";
  }
}
