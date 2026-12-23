// Paginación por cursor y rutas con parámetros.

/** Una página de una lista: `{"data": [...], "next_cursor": "…" | null}`. */
export interface Page<T> {
  data: T[];
  next_cursor: string | null;
}

/**
 * Recorre todas las páginas de una lista. Termina cuando no hay cursor siguiente, o cuando llega una página vacía con el mismo
 * cursor que se mandó: así acaba el listado de eventos, que siempre trae cursor (es desde donde seguir sondeando).
 */
export async function* paginate<T>(
  cursor: string | undefined,
  fetchPage: (cursor: string | undefined) => Promise<Page<T>>,
): AsyncGenerator<T, void, void> {
  let current = cursor;
  for (;;) {
    const page = await fetchPage(current);
    for (const item of page.data ?? []) yield item;
    const next = page.next_cursor;
    if (!next || ((page.data ?? []).length === 0 && next === current)) return;
    current = next;
  }
}

/**
 * Repite una llamada mientras la respuesta diga desde dónde seguir. Da cada respuesta entera: en las búsquedas, además de los
 * resultados, cada una dice qué se quedó sin mirar.
 */
export async function* follow<R>(
  cursor: string | undefined,
  fetchPage: (cursor: string | undefined) => Promise<R>,
  nextOf: (result: R) => string | undefined,
): AsyncGenerator<R, void, void> {
  let current = cursor;
  for (;;) {
    const result = await fetchPage(current);
    yield result;
    const next = nextOf(result);
    if (!next || next === current) return;
    current = next;
  }
}

/** Rellena `{nombre}` de una ruta con los valores dados, escapados. */
export function expandPath(template: string, values: Record<string, string>): string {
  return template.replace(/\{([^}]+)\}/g, (_match: string, name: string) => {
    const value = values[name];
    // "." y ".." cambiarían de ruta: el intérprete de direcciones los resuelve aunque vayan escapados.
    if (value === undefined || value === "" || value === "." || value === "..") {
      throw new TypeError(`jighub: falta el parámetro de ruta "${name}"`);
    }
    return encodeURIComponent(value);
  });
}
