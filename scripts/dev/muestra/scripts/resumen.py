#!/usr/bin/env python3
"""Resume datos/ventas.csv: total por región y producto más vendido."""
import csv
import sys
from collections import defaultdict
from dataclasses import dataclass


@dataclass
class Venta:
    fecha: str
    region: str
    producto: str
    unidades: int
    precio: float

    @property
    def total(self) -> float:
        return self.unidades * self.precio


def leer(ruta: str) -> list[Venta]:
    with open(ruta, newline="", encoding="utf-8") as f:
        return [
            Venta(r["fecha"], r["region"], r["producto"], int(r["unidades"]), float(r["precio"]))
            for r in csv.DictReader(f)
        ]


def por_region(ventas: list[Venta]) -> dict[str, float]:
    acc: dict[str, float] = defaultdict(float)
    for v in ventas:
        acc[v.region] += v.total
    return dict(sorted(acc.items(), key=lambda kv: kv[1], reverse=True))


def main() -> int:
    ruta = sys.argv[1] if len(sys.argv) > 1 else "datos/ventas.csv"
    ventas = leer(ruta)
    for region, total in por_region(ventas).items():
        print(f"{region:<8} {total:>10.2f}")
    mejor = max(ventas, key=lambda v: v.total)
    print(f"\nMayor venta: {mejor.producto} en {mejor.region} ({mejor.total:.2f})")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
