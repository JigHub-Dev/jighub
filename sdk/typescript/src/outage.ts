// Mientras la instalación se actualiza o reinicia contesta 502 o 503, o corta la conexión. El cliente lo aguanta con esperas
// cortas y crecientes. Una escritura que el servidor pudo haber aplicado no se repite: solo si no se llegó a conectar, si la
// respuesta dice que no se hizo (`error.applied` = "no") o si es una creación con Idempotency-Key.

/** Lo que se espera, en total, a que vuelva. */
const OUTAGE_BUDGET_MS = 30_000;
const FIRST_PAUSE_MS = 1000;
const MAX_PAUSE_MS = 8000;

export const DOWN_TEXT =
  "el servidor no contesta (puede que se esté actualizando o reiniciando): vuelve a intentarlo en un momento";
export const UNKNOWN_TEXT =
  "el servidor no contesta y no se sabe si la escritura se aplicó: compruébalo antes de repetirla";

type Cause = { code?: string; syscall?: string; errors?: Cause[] };

/** Node dice en `cause` si la conexión se negó: entonces no salió nada. Lo demás pudo salir. */
export function notSent(error: unknown): boolean {
  const cause = (error as { cause?: Cause } | undefined)?.cause;
  if (!cause) return false;
  const refused = (c: Cause) => c.code === "ECONNREFUSED";
  return refused(cause) && (!cause.errors || cause.errors.every(refused));
}

/** Una conexión negada o cortada, no un nombre que no existe ni un plazo que venció. */
export function likeRestart(error: unknown): boolean {
  const { name, cause } = (error ?? {}) as { name?: string; cause?: Cause };
  return name !== "TimeoutError" && cause?.code !== "ENOTFOUND" && cause?.code !== "EAI_AGAIN";
}

/** El mismo tipo de error, diciendo en claro qué pasa; el original va en `cause`. */
export function explain(text: string, error: unknown): unknown {
  if (!(error instanceof Error) || error.name === "TimeoutError" || error.name === "AbortError") return error;
  const Kind = error instanceof TypeError ? TypeError : Error;
  return new Kind(`jighub: ${text}: ${error.message}`, { cause: error });
}

/** Lo que dice un 502 o un 503: `notDone`, consta que no se hizo; `stop`, repetir no es seguro o no sirve. */
export function outage(body: string): { notDone: boolean; stop: boolean } {
  let error: { code?: string; applied?: string; retry?: { safe?: boolean } } | undefined;
  try {
    error = (JSON.parse(body) as { error?: typeof error }).error;
  } catch {
    // un proxy
  }
  return {
    notDone: error?.applied === "no",
    stop: error?.retry?.safe === false || error?.code === "disk_full" || error?.code === "installation_full",
  };
}

/** Cuánto esperar entre los envíos de una llamada mientras la instalación no contesta. */
export class Outage {
  private readonly start = Date.now();
  private first: number | undefined;
  private waited = 0;
  private pause = FIRST_PAUSE_MS;
  private readonly keyed: boolean;

  constructor(keyed: boolean) {
    this.keyed = keyed;
  }

  /** `undefined`: ya no se repite. */
  wait(asked: number, maxWait: number): number | undefined {
    this.first ??= Date.now();
    // Con clave, el tope cuenta desde el primer envío: el servidor guarda la clave de uno a medias un minuto por lo menos.
    const left = OUTAGE_BUDGET_MS - Math.max(this.waited, Date.now() - (this.keyed ? this.start : this.first));
    if (left < 1000 || asked > left || asked > maxWait || maxWait <= 0) return undefined;
    const ms = Math.min(Math.max(this.pause, asked), left, maxWait);
    this.pause = Math.min(2 * this.pause, MAX_PAUSE_MS);
    this.waited += ms;
    return ms;
  }
}
