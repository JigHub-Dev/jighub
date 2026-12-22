export interface Operacion {
  expresion: string;
  resultado: number;
  hora: string;
}

export type Estado = "pendiente" | "correcta" | "fallida";

export class Historial {
  private items: Operacion[] = [];

  constructor(private readonly limite = 20) {}

  agregar(op: Operacion): void {
    this.items.unshift(op);
    if (this.items.length > this.limite) {
      this.items.length = this.limite;
    }
  }

  mayor(): Operacion | undefined {
    return this.items.reduce<Operacion | undefined>(
      (acc, op) => (acc === undefined || op.resultado > acc.resultado ? op : acc),
      undefined,
    );
  }
}

export function estadoDe(op: Operacion | null): Estado {
  if (op === null) return "pendiente";
  return Number.isFinite(op.resultado) ? "correcta" : "fallida";
}
