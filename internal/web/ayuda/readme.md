---
titulo: README bonitos
resumen: Qué puede llevar un README en jighub, con el código de cada bloque y cómo se ve.
grupo: Empezar
orden: 10
motor: readme
---

El README de un proyecto o de una carpeta, el README de tu perfil y las notas de una versión admiten el markdown de GitHub, una parte del HTML y cinco bloques de maquetación propios. Debajo, cada cosa lleva su código y su resultado, pintado por el mismo motor que pinta tus README.

Los bloques `jh-hero`, `jh-buttons`, `jh-columns`, `jh-cards` y `jh-gallery` son clases que GitHub ignora: si tienes un espejo en GitHub, allí el texto se lee igual, uno debajo de otro.

# Markdown de siempre

Encabezados, listas, enlaces, tablas, casillas, notas al pie, emoji y código con color.

````markdown
| Orden | Qué hace |
|---|---|
| `jig start` | Da una carpeta de trabajo |
| `jig land` | Entra el cambio |

- [x] Instalado
- [ ] Primer cambio :rocket:

El tronco avanza en línea recta.[^tronco]

[^tronco]: Cada cambio es un `@N`.

```go
func Saluda(nombre string) string { return "Hola, " + nombre }
```
````

**Resultado**

| Orden | Qué hace |
|---|---|
| `jig start` | Da una carpeta de trabajo |
| `jig land` | Entra el cambio |

- [x] Instalado
- [ ] Primer cambio :rocket:

El tronco avanza en línea recta.[^tronco]

[^tronco]: Cada cambio es un `@N`.

```go
func Saluda(nombre string) string { return "Hola, " + nombre }
```

La nota al pie aparece al final de la página.

# Alertas

Hay cinco: `NOTE`, `TIP`, `IMPORTANT`, `WARNING` y `CAUTION`.

```markdown
> [!TIP]
> Un proyecto nuevo ya trae su README inicial.

> [!WARNING]
> Guarda tus códigos de recuperación.
```

**Resultado**

> [!TIP]
> Un proyecto nuevo ya trae su README inicial.

> [!WARNING]
> Guarda tus códigos de recuperación.

# Desplegables

`:::details Título` y `:::` envuelven markdown normal y se pueden anidar. La etiqueta `<details>` de GitHub también vale.

```markdown
:::details Instalar desde el código
Necesitas **Go** y **PostgreSQL**.
:::

<details>
<summary>Variables de entorno</summary>

Están en `.env.example`.

</details>
```

**Resultado**

:::details Instalar desde el código
Necesitas **Go** y **PostgreSQL**.
:::

<details>
<summary>Variables de entorno</summary>

Están en `.env.example`.

</details>

Dentro de una etiqueta HTML, deja una línea en blanco antes y después del markdown para que se interprete como markdown.

# Un poco de HTML

Para lo que markdown no sabe: centrar, teclas, subíndices y el tamaño de una imagen.

```html
<p align="center">Pulsa <kbd>Ctrl</kbd> + <kbd>K</kbd> para buscar. Escribe H<sub>2</sub>O o x<sup>2</sup>.</p>

<p align="center"><img src="img/marca.svg" width="64" height="64" alt="Marca de ejemplo"></p>
```

**Resultado**

<p align="center">Pulsa <kbd>Ctrl</kbd> + <kbd>K</kbd> para buscar. Escribe H<sub>2</sub>O o x<sup>2</sup>.</p>

<p align="center"><img src="img/marca.svg" width="64" height="64" alt="Marca de ejemplo"></p>

Declara `width` y `height` en tus imágenes: así la página no salta mientras cargan.

# Una imagen para cada tema

`<picture>` elige la imagen según el tema que se está viendo: el del sistema del lector o el que eligió en jighub.

```html
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/tema-oscuro.svg">
  <img src="img/tema-claro.svg" width="320" height="120" alt="Muestra que dice el tema de tu sistema">
</picture>
```

**Resultado**

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/tema-oscuro.svg">
  <img src="img/tema-claro.svg" width="320" height="120" alt="Muestra que dice el tema de tu sistema">
</picture>

# Portada (jh-hero)

Centra un logo, un título y una frase al principio del README. En tu proyecto el título suele ser un `<h1>`.

```html
<div class="jh-hero">
  <img src="img/marca.svg" width="72" height="72" alt="">
  <h2>mi-proyecto</h2>
  <p>Una frase que diga qué hace y para quién.</p>
</div>
```

**Resultado**

<div class="jh-hero">
  <img src="img/marca.svg" width="72" height="72" alt="">
  <h2>mi-proyecto</h2>
  <p>Una frase que diga qué hace y para quién.</p>
</div>

# Botones (jh-buttons)

Son enlaces normales. El primero se destaca, así que pon ahí lo que más quieres que hagan. Los que llevan a otro sitio salen con una flecha y sin destacar.

```html
<div class="jh-buttons">

[Empezar](empezar) [Atajos](atajos)

</div>
```

**Resultado**

<div class="jh-buttons">

[Empezar](empezar) [Atajos](atajos)

</div>

# Columnas (jh-columns)

Cada `<div>` de dentro es una columna. En un móvil quedan una debajo de otra.

```html
<div class="jh-columns">
<div>

**Para quien lee**

El código, su historia y quién escribió cada línea.

</div>
<div>

**Para quien contribuye**

Cómo proponer un cambio y qué se revisa.

</div>
</div>
```

**Resultado**

<div class="jh-columns">
<div>

**Para quien lee**

El código, su historia y quién escribió cada línea.

</div>
<div>

**Para quien contribuye**

Cómo proponer un cambio y qué se revisa.

</div>
</div>

# Tarjetas (jh-cards)

Como las columnas, con borde y fondo. Van bien para tres o cuatro cosas del mismo peso.

```html
<div class="jh-cards">
<div>

**Tronco**

Una sola línea de cambios, `@1`, `@2`, `@3`.

</div>
<div>

**Verde**

El último punto que el servidor probó y pasó.

</div>
<div>

**Zonas**

Carpetas que piden aprobación de una persona.

</div>
</div>
```

**Resultado**

<div class="jh-cards">
<div>

**Tronco**

Una sola línea de cambios, `@1`, `@2`, `@3`.

</div>
<div>

**Verde**

El último punto que el servidor probó y pasó.

</div>
<div>

**Zonas**

Carpetas que piden aprobación de una persona.

</div>
</div>

# Galería (jh-gallery)

Una rejilla de capturas, todas recortadas a la misma proporción. Enlaza cada una a su versión completa y describe lo que muestra en `alt`.

```html
<div class="jh-gallery">

[![Muestra de una lista](img/captura-lista.svg)](img/captura-lista.svg)
[![Muestra de un diff](img/captura-diff.svg)](img/captura-diff.svg)

</div>
```

**Resultado**

<div class="jh-gallery">

[![Muestra de una lista](img/captura-lista.svg)](img/captura-lista.svg)
[![Muestra de un diff](img/captura-diff.svg)](img/captura-diff.svg)

</div>

# Vídeo

Solo vídeos guardados en el propio proyecto. Sale con los controles del navegador y no arranca solo. Aquí va solo el código, porque la documentación no trae un vídeo de muestra.

```html
<video src="docs/demo.mp4" width="640" poster="docs/demo.png"></video>
```

# Datos de cabecera

Si un archivo `.md` empieza con un bloque YAML entre dos líneas `---` (título, etiquetas, fecha), sale como una tabla al principio. Solo en los archivos: en un comentario, `---` sigue siendo una raya. Hasta 16 KB y 50 claves; si no es un YAML de claves y valores, se lee como markdown corriente.

# Imprimir

Imprimir desde el navegador (o guardar como PDF) un documento, una página de la wiki o un archivo de código da el contenido entero, sin la cabecera ni los botones y con las líneas largas partidas.

# Vídeos

`![La demo](demo.mp4)` con un vídeo del proyecto (`.mp4`, `.webm`, `.mov`, `.m4v`, `.ogv`) sale como reproductor. No arranca solo. Con un audio queda un enlace a su página, que lo reproduce. Un enlace a `archivo#L10` o `archivo#L10-L20` abre ese archivo del proyecto con las líneas marcadas. Uno a `archivo?raw=true` da el contenido tal cual, y uno a `archivo?plain=1`, la vista del código.

Como en GitHub, una imagen cuya dirección acaba en `#gh-dark-mode-only` solo se ve con el tema oscuro, y la que acaba en `#gh-light-mode-only`, solo con el claro.

# Enlace a una sección

Al pasar por un título aparece `#`: es el enlace a esa sección. Con el teclado se llega con Tab.

# Qué archivos son markdown

Se pintan como markdown los `.md`, `.markdown`, `.mdown`, `.mdwn`, `.mkd`, `.mkdn`, `.mkdown`, `.mdx`, `.rmd` y `.qmd`. De un `.mdx` o un `.rmd` no se ejecuta nada: sus componentes y su código salen como texto.

# README en otros formatos

Si la carpeta no tiene README en Markdown, se busca `README.rst`, `README.adoc`, `README.org` o `README.txt`. Se leen los primeros 512 KB.

Un `.rst` (reStructuredText) se ve con formato, como README y en su página: secciones, listas, bloques de código, enlaces, imágenes e insignias, avisos (`note`, `warning`…) y `contents`. No es un intérprete completo: las tablas salen como texto, las directivas de Sphinx que no se conocen enseñan solo su contenido y `include` y `raw` no hacen nada. **Vista | Código** cambia al texto. Si no está en UTF-8 o pasa de 512 KB, el README sale como texto.

Un `.adoc` o `.asciidoc` (AsciiDoc) se ve igual: títulos, listas, bloques de código y delimitados, tablas sencillas, enlaces, imágenes, avisos, atributos `{nombre}` y `:toc:`. `include::` no hace nada y el HTML de paso (`++++`) no sale.

Un `.org` (Org mode) también: títulos, listas y casillas, bloques `#+BEGIN_…`, tablas, enlaces y énfasis; los ajustes y los cajones `:PROPERTIES:` no salen.

Los `.rst`, `.adoc` y `.org` tienen también vista previa al editarlos y **Vista** en los cambios, como un Markdown.

Los demás salen como texto tal cual, con sus saltos de línea: jighub no interpreta esos formatos.

# Enlaces e imágenes

- Una ruta relativa como `docs/guia.md` abre ese archivo del proyecto, en el mismo punto del tronco que estás leyendo. Las imágenes y vídeos relativos salen del proyecto.
- Una imagen de otro sitio (una insignia, por ejemplo) la descarga jighub y te la sirve él, así quien la aloja no ve quién lee tu README. Admite PNG, JPEG, GIF, WebP, AVIF, ICO y SVG de hasta 5 MB.
- Un anclaje como `#instalar` salta al encabezado con ese nombre.
- Al ver un archivo `.md` con dos encabezados o más, el botón **Índice** los lista para saltar a cualquiera.

# Índice dentro del documento

Una línea que sea solo `[[_TOC_]]` o `[TOC]` sale como la lista de los encabezados, con sus enlaces. Solo la primera, y hasta 200 encabezados. En los comentarios no.

# Colores en las conversaciones

En comentarios y descripciones, un código en línea que es solo un color (`#0969da`, `rgb(9, 105, 218)` o `hsl(212, 92%, 45%)`) lleva al lado una muestra.

# Mapas y piezas 3D

Un bloque `geojson`, `topojson` o `stl` (de texto) sale dibujado, en un README, en un archivo `.md` y en la conversación; el texto queda debajo, en un desplegable. Sin mapa de calles y sin girar la pieza. Hasta 64 KB por bloque y 4 dibujos por documento; lo que no se pueda leer sale como código.

# Fórmulas

Escribe TeX entre `$` y jighub lo convierte en MathML, que tu navegador dibuja sin descargar nada. Funciona en los README, los archivos `.md`, los comentarios, las descripciones, las issues y las propuestas.

```markdown
La media es $\bar{x} = \frac{1}{n}\sum_{i=1}^{n} x_i$.

$$
x = \frac{-b \pm \sqrt{b^2 - 4ac}}{2a}
$$
```

**Resultado**

La media es $\bar{x} = \frac{1}{n}\sum_{i=1}^{n} x_i$.

$$
x = \frac{-b \pm \sqrt{b^2 - 4ac}}{2a}
$$

Un bloque ```` ```math ```` hace lo mismo que `$$`.

Los precios y las variables no se toman por fórmulas: «cuesta $20 y $30» o «$HOME y $PATH» se quedan como están. Para que un `$…$` sea fórmula, va en una sola línea, sin espacio por dentro junto a cada `$` y sin letras ni números pegados por fuera. Para escribir un `$` que no abra nada, pon `\$`.

Si una fórmula tiene un error, ves su texto subrayado con puntos. No hay comandos que creen enlaces, carguen imágenes o pongan estilos a mano (`\href`, `\includegraphics`, `\style`). Cada fórmula admite hasta 4.000 caracteres, y cada documento hasta 400 fórmulas.

# Diagramas

Un bloque ```` ```mermaid ```` se dibuja con [Mermaid](https://mermaid.js.org/intro/syntax-reference.html), con los colores y el tema de jighub.

````markdown
```mermaid
flowchart LR
  A[Carpeta de trabajo] -->|jig land| B[Tronco]
  B --> C{¿Verde?}
  C -->|no| D[Reversión del culpable]
```
````

**Resultado**

```mermaid
flowchart LR
  A[Carpeta de trabajo] -->|jig land| B[Tronco]
  B --> C{¿Verde?}
  C -->|no| D[Reversión del culpable]
```

El diagrama se dibuja en un marco aislado y sin red: las imágenes externas, los enlaces y las órdenes `click` dentro del diagrama no funcionan. El dibujante se descarga solo en las páginas que tienen un diagrama, cuando te acercas a él. Debajo queda «Ver el texto del diagrama». Sin JavaScript, o si el diagrama tiene un error, ves el texto. Uno muy ancho se encoge y, si aún no cabe, se desplaza de lado.

# Lo que no sale

jighub limpia el HTML antes de mostrarlo: solo pasa una lista de etiquetas y atributos. Se quitan los scripts, los estilos, los marcos (`iframe`), los formularios, los dibujos SVG escritos a mano, los atributos de eventos y las clases que no sean las de arriba. Un `<h1>` sale como `<h2>`. Si el HTML es demasiado complejo (cientos de etiquetas sin cerrar o anidadas) o no se puede preparar a tiempo, el README sale sin él: queda su texto.

El HTML solo se interpreta en los README, los archivos `.md`, las notas de versión, el perfil y esta documentación. En comentarios, descripciones, issues y propuestas queda como texto.

# El botón «Copiar»

Los bloques de código escritos en markdown (con ```` ``` ````, `~~~` o sangrados) llevan su botón, y copia lo que se ve: las líneas largas se parten en pantalla y los caracteres invisibles (de control, de dirección o de ancho cero) salen marcados, como `U+202E`, y no se copian.

El bloque sale sin botón si va dentro de HTML que hayas escrito tú (un `<div>`, una tabla, una columna o una tarjeta `jh-*`, un enlace), salvo un `<details>`; si está escrito con `<pre>`; si tiene más de 20 renglones vacíos seguidos; si apila más de 4 marcas sobre una letra, que taparían el renglón de al lado; o si sus letras de derecha a izquierda (árabe, hebreo) cambian a la vista el orden: una cifra detrás de ellas o un signo entre dos. En listas, citas y alertas de markdown sí lo lleva.

# Probarlo antes de publicar

El editor web abre el archivo desde su botón «Editar» (la dirección es `/{org}/{proyecto}/editar/README.md`) y muestra los cambios antes de guardar. Hace falta una cuenta que pueda proponer o entrar cambios en el proyecto.

Relacionado: [Empezar en jighub](empezar), [Código, historia y autoría por línea](autoria).
