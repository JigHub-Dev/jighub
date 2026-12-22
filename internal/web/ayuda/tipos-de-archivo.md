---
titulo: Cuadernos, tablas, mapas y PDF
resumen: Qué se ve al abrir un .ipynb, un CSV, un mapa GeoJSON o un PDF en el código, y hasta qué tamaño.
grupo: Conceptos de jig en la web
orden: 20
---

Al abrir uno de estos archivos en **Código**, jighub lo muestra con su forma. No ejecuta nada. Lo puede ver quien puede ver el archivo, y **Descargar** entrega siempre el original.

## Cuadernos de Jupyter (`.ipynb`)

Salen las celdas y las salidas que quedaron guardadas en el archivo. Se muestran el texto, los errores y las imágenes PNG, JPEG y GIF. El HTML, el JavaScript, los controles interactivos y el SVG de una salida **no se muestran**; en **Código** está el archivo.

| Qué | Hasta |
|---|---|
| Archivo | 8 MB |
| Celdas | 400 |
| Salidas por celda | 100 |
| Texto de una salida | 200 KB |
| Una imagen, y todas juntas | 2 MB y 6 MB |

## CSV y TSV

Una tabla con la primera fila de encabezado. Una fórmula se ve como texto. Se lee el primer MB, con un máximo de 1 000 columnas y un millón de celdas. Cada página lleva hasta 1 000 filas, o menos si hay muchas columnas, y una celda larga se recorta. **Vista | Código** cambia entre la tabla y el texto.

**Filtrar filas** deja las que contienen el texto en cualquier columna, sin mirar mayúsculas ni tildes. Pulsar el nombre de una columna ordena de menor a mayor, otra vez de mayor a menor y una tercera devuelve el orden del archivo; las celdas vacías quedan al final. El número de cada fila sigue siendo el del archivo. El filtro y el orden van en la dirección, así que se puede compartir. En un fragmento no están.

## Mapas (`.geojson`)

Se dibujan los puntos, las líneas y los polígonos (con sus huecos) sobre un fondo liso: **no hay mapa de calles** porque jighub no pide nada a servicios de fuera. Se acerca con los botones, con el pellizco o Ctrl/⌘ y la rueda, y se desplaza arrastrando. Con el mapa enfocado: flechas para desplazar, **+** y **-** para acercar y alejar, **0** para verlo todo. Al pulsar un elemento, o al abrirlo en la lista, se ven sus propiedades como texto; los enlaces no se activan. **Esc** lo suelta.

Las coordenadas son longitud y latitud. Lo que no sea un par de números en ese rango se descarta, así que un archivo en metros (otra proyección) no se dibuja. Una línea que cruza el meridiano 180 sale por el otro lado.

| Qué | Hasta |
|---|---|
| Archivo | 4 MB |
| Elementos y vértices | 2 000 y 100 000 |
| Propiedades por elemento | 30, de 300 caracteres |
| Colecciones de geometrías anidadas | 8 |

## PDF

jighub no lo abre dentro de la página: un PDF puede traer código, y aquí no se ejecuta nada de los proyectos. Se ve cuánto pesa y se descarga.

## Qué cambió, por celdas

En los **Archivos** de un cambio y al **Comparar**, un cuaderno o una tabla se abre en **Celdas**: filas y columnas en un CSV o TSV; celdas, líneas y salidas en un cuaderno. **Líneas** vuelve al diff de siempre, que es donde se comenta. En una propuesta también, si entraste con tu cuenta; entre dos versiones de una propuesta solo hay líneas.

Una imagen que cambia se ve antes y después, también en una propuesta si entraste con tu cuenta (hasta 1 MB por archivo allí).

No cuentan el número de ejecución ni los metadatos de un cuaderno, ni se comparan sus salidas HTML.

| Qué | Hasta |
|---|---|
| CSV o TSV, por versión | 1 MB |
| Cuaderno, por versión | 8 MB y 400 celdas |
| Filas y columnas a la vista | 500 y 40 |
| Celdas de cuaderno a la vista | 200 |

Si un archivo pasa del tope, la vista lo dice y ofrece las líneas.

Cuando algo se recorta, la página lo dice.
