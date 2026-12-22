# Calculadora de muestra

![Logo de la calculadora](docs/img/logo.png)

Proyecto pequeño para probar la vista de Código de jighub: evalúa expresiones aritméticas y guarda un historial.
Tiene código en Go, Python, JavaScript, TypeScript, Rust y C, datos y un cuaderno de análisis.

## Cómo está organizado

| Carpeta | Contenido |
| --- | --- |
| [`cmd/muestra`](cmd/muestra/main.go) | Comando que lee expresiones y las evalúa. |
| [`internal/calc`](internal/calc/calc.go) | Analizador por descenso recursivo, con [pruebas](internal/calc/calc_test.go). |
| [`internal/almacen`](internal/almacen/almacen.go) | Historial en memoria. |
| [`web`](web/app.js) | Interfaz mínima en JavaScript y [tipos en TypeScript](web/tipos.ts). |
| [`scripts`](scripts/resumen.py) | Resumen de ventas en Python. |
| [`datos`](datos/ventas.csv) | Ventas de ejemplo y [configuración](datos/config.json). |
| [`notebooks`](notebooks/analisis.ipynb) | Análisis de las ventas. |

![Flujo de la calculadora](docs/img/diagrama.svg)

## Uso

```sh
go run ./cmd/muestra "2 * (3 + 4)"
python3 scripts/resumen.py datos/ventas.csv
```

Más detalle en la [guía](docs/guia.md) y en la [arquitectura](docs/arquitectura.md). Para el enlace dentro de esta
página, ver [Licencia](#licencia).

## Licencia

MIT. El texto completo está en [LICENSE](LICENSE).
