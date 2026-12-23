---
titulo: Cuadernos, tablas, mapas y PDF
resumen: Qué se ve al abrir un cuaderno, un CSV, un mapa GeoJSON, un audio, un vídeo o un PDF en el código, y hasta qué tamaño.
grupo: Conceptos de jig en la web
orden: 20
---

Al abrir uno de estos archivos en **Código**, jighub lo muestra con su forma. No ejecuta nada. Lo puede ver quien puede ver el archivo, y **Descargar** entrega siempre el original.

## Cuadernos de Jupyter (`.ipynb`)

Salen las celdas y las salidas que quedaron guardadas en el archivo. Se muestran el texto, los errores, las imágenes PNG, JPEG, GIF y SVG (dibujadas como imagen: no ejecutan nada ni piden nada de fuera), el markdown, las fórmulas y el JSON. Si el HTML de una salida es una sola tabla (un DataFrame de pandas), sale como tabla: de él solo se toman las filas, las celdas y su texto, hasta 200 filas y 50 columnas. El resto del HTML, el JavaScript y los controles interactivos **no se muestran**; en **Código** está el archivo.

| Qué | Hasta |
|---|---|
| Archivo | 8 MB |
| Celdas | 400 |
| Salidas por celda | 100 |
| Texto de una salida | 200 KB |
| Una imagen, y todas juntas | 2 MB y 6 MB |

## CSV y TSV

Una tabla con la primera fila de encabezado. Una fórmula se ve como texto. Se lee el primer MB, con un máximo de 1 000 columnas y un millón de celdas. Cada página lleva hasta 1 000 filas, o menos si hay muchas columnas, y una celda larga se recorta. **Vista | Código** cambia entre la tabla y el texto.

**Filtrar filas** deja las que contienen el texto en cualquier columna, o en la que elijas al lado, sin mirar mayúsculas ni tildes. Pulsar el nombre de una columna ordena de menor a mayor, otra vez de mayor a menor y una tercera devuelve el orden del archivo; las celdas vacías quedan al final. El número de cada fila sigue siendo el del archivo. El filtro y el orden van en la dirección, así que se puede compartir. En un fragmento funcionan igual.

## Comprimidos (`.zip`, `.tar.gz`)

De un `.zip` (también `.jar`, `.war`, `.whl`, `.nupkg`, `.vsix`), un `.tar`, un `.tar.gz` o `.tgz` y un `.crate` se ve qué lleva dentro: nombres y tamaños. No se saca ni se abre nada: para eso, **Descargar**. Hasta 8 MB de archivo y 2 000 entradas; un `.tar.gz` se recorre hasta 64 MB descomprimidos.

## Piezas 3D (`.stl`)

Se dibuja la pieza con sombreado plano, sin perspectiva, desde **Isométrica**, **Frente**, **Lado** o **Arriba** (cada una es un enlace que se puede compartir), y dice cuánto mide de ancho, fondo y alto en las unidades del archivo. No se gira con el ratón: para eso, descárgala. Hasta 4 MB y 30 000 triángulos, en binario o en texto.

## Mapas (`.geojson` y `.topojson`)

Se dibujan los puntos, las líneas y los polígonos (con sus huecos) sobre un fondo liso: **no hay mapa de calles** porque jighub no pide nada a servicios de fuera. Se acerca con los botones, con el pellizco o Ctrl/⌘ y la rueda, y se desplaza arrastrando. Con el mapa enfocado: flechas para desplazar, **+** y **-** para acercar y alejar, **0** para verlo todo. Al pulsar un elemento, o al abrirlo en la lista, se ven sus propiedades como texto; los enlaces no se activan. **Esc** lo suelta.

Las coordenadas son longitud y latitud. Lo que no sea un par de números en ese rango se descarta, así que un archivo en metros (otra proyección) no se dibuja. Unos datos a los dos lados del meridiano 180 (Fiyi, las Aleutianas) se dibujan juntos si todos caben en 90° alrededor de él; si no, cada vértice va en su longitud y una línea que lo cruce atraviesa el dibujo.

De un TopoJSON se arman las geometrías a partir de sus bordes compartidos y se dibujan igual, con los mismos topes.

| Qué | Hasta |
|---|---|
| Archivo | 4 MB |
| Elementos y vértices | 2 000 y 100 000 |
| Propiedades por elemento | 30, de 300 caracteres |
| Colecciones de geometrías anidadas | 8 |

## Descripciones de API (OpenAPI y Swagger)

En un cambio, **Vista** compara las dos versiones por operaciones y esquemas, no por líneas de YAML. Un `openapi.yaml`, `openapi.json` o `swagger.*` (también `nombre.openapi.yaml`) se ve como lista de operaciones por etiqueta, con sus parámetros, el cuerpo que piden y sus respuestas, y los esquemas al final. Es solo lectura: desde aquí no se llama a nada ni se siguen referencias a otros archivos. Hasta 1 MB, 500 operaciones y 200 esquemas. **Vista | Código** cambia al texto.

## Licencia

Sobre el `LICENSE` (o `COPYING`) de la raíz, si su texto es el de una licencia conocida, sale un resumen de qué permite, qué pide y qué no da. Es orientativo: manda el texto. De una licencia con cambios no se resume nada.

## En un fragmento

Los archivos de un fragmento se ven igual que en el código: markdown, reStructuredText, AsciiDoc, tablas CSV y TSV, cuadernos, JSON, mapas, piezas STL, diagramas Mermaid y descripciones OpenAPI.

## Caracteres que no se ven

Hay caracteres que no se ven en pantalla pero cambian lo que hace un programa o lo que lee un agente: los que le dan la vuelta al orden del texto, los de ancho cero y las «etiquetas» con las que se esconden frases enteras. Cuando un archivo los tiene, la página avisa con las líneas y cada uno sale marcado con su código (por ejemplo **U+202E**). Lo mismo en las diferencias de un cambio y de una propuesta. Al copiar sale el texto original. Las uniones de ancho cero de los emojis y de escrituras como el persa no cuentan.

## Archivos de texto grandes

De más de 1 MB y hasta 64 MB, un archivo de texto se lee por partes de 256 KB: **Anterior**, **Siguiente** e **Ir a la línea**. Los números de línea son los del archivo y se pueden elegir y enlazar como siempre; el enlace a una línea abre su parte. Solo la primera parte lleva color. No tienen autoría por línea. Más grandes, se ve el principio y el resto está en el crudo.

## Texto que no está en UTF-8

Un archivo en UTF-16 (con su marca al principio, como los que escribe Windows) o en Latin-1 se muestra convertido, y la página lo dice. No lleva autoría por línea. El crudo y la descarga entregan los bytes originales.

Un archivo con permiso de ejecución lleva **ejecutable** junto a sus datos.

## Diagramas (`.mmd`, `.mermaid`)

En un cambio, **Vista** enseña el diagrama antes y después.

Un archivo de Mermaid se ve dibujado, como el bloque `mermaid` de un README, hasta 50 000 bytes. **Vista | Código** cambia entre el dibujo y el texto.

## Audio y vídeo

Un vídeo (`.mp4`, `.m4v`, `.webm`, `.mov`, `.ogv`) o un audio (`.mp3`, `.wav`, `.ogg`, `.oga`, `.opus`, `.flac`, `.m4a`, `.aac`) se reproduce en la página con el reproductor de tu navegador. No empieza solo y se baja por partes a medida que avanzas. Que suene o se vea depende de los formatos que entienda tu navegador; si no puede, queda el enlace para descargarlo. Un archivo con ese nombre que en realidad es texto se abre como texto.

## PDF

jighub no lo abre dentro de la página: un PDF puede traer código, y aquí no se ejecuta nada de los proyectos. Se ve cuánto pesa y se descarga.

## Qué cambió, por celdas

En los **Archivos** de un cambio y al **Comparar**, un cuaderno o una tabla se abre en **Celdas**: filas y columnas en un CSV o TSV; celdas, líneas y salidas en un cuaderno. **Líneas** vuelve al diff de siempre, que es donde se comenta. Un Markdown se abre en **Líneas**, y **Vista** lo enseña por bloques ya pintados (párrafos, listas, títulos, tablas, código): el texto de antes junto al de ahora, solo en lo que cambió. Con un mapa (`.geojson`, `.topojson`) o una pieza `.stl` de texto, **Vista** enseña el dibujo de antes junto al de ahora, hasta 64 KB por lado. En una propuesta también, si entraste con tu cuenta; entre dos versiones de una propuesta solo hay líneas.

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
