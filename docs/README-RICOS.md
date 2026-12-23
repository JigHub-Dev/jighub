# README ricos

Cómo convierte jighub un README en HTML, qué deja pasar y qué quedó fuera. La versión para quien escribe está en la web, en
`/ayuda/readme` (`internal/web/ayuda/readme.md`), con el código de cada bloque y su resultado.

## Motor

`md.RenderReadme(src, md.HTMLOptions{Dir, FileBase, RawBase, Full})` (`internal/md/readme.go`):

1. goldmark con GFM y notas al pie, sin saltos de línea duros (como GitHub).
2. Extensiones propias: desplegables `:::details Título … :::`, alertas `> [!NOTE]` (y `TIP`, `IMPORTANT`, `WARNING`,
   `CAUTION`), emoji de una tabla fija (`internal/md/emoji.go`), código resaltado, ids de encabezado sin tildes y encabezados
   bajados un nivel (la página ya tiene su `h1`).
3. El HTML escrito a mano se pinta **solo en el proceso pintor** (ver abajo).

Las fórmulas y los diagramas también salen en `RenderRich` (ver «Fórmulas y diagramas»).

Lo usan el README de un proyecto y de sus carpetas, la vista de un archivo `.md`, las notas de versión (y su feed Atom), el
README de perfil y la página de ayuda `/ayuda/readme`.

`Dir` es la carpeta del documento; `FileBase` y `RawBase` son los prefijos con los que se resuelven enlaces e imágenes
relativos. Si van vacíos (README de perfil guardado en la base, feed de versiones), los enlaces e imágenes relativos se
quitan. `Full` es dónde ver el archivo entero cuando pasa de los topes.

Para que una página de ayuda use este motor se pone `motor: readme` en su cabecera. Ahí las rutas cuelgan de `/ayuda`, así que
los enlaces se escriben relativos (`empezar`, `img/marca.svg`), sin `/` delante. Las imágenes de muestra viven en
`internal/web/ayuda/img/` y se sirven en `/ayuda/img/{nombre}`.

## HTML escrito a mano

### En un README: se pinta en el proceso aparte

`md.RenderReadme` (README, `.md`, versiones y su feed, perfil, vista previa y ayuda) pinta una parte del HTML, y lo hace **solo**
`jighub pintar` (`md.readme.html`, `internal/md/html.go`). El proceso servidor no lo analiza nunca: si la pintada muere o
pasa de un tope, el README sale como markdown con las etiquetas reducidas a texto, y ese resultado llega con un error que es
`md.ErrBusy` para que no se guarde en las cachés de página.

**Lo que falla se recuerda** en el grupo de pintores, por operación y contenido: si es cosa del texto (pasa un tope, agota la
memoria o la pila del hijo), hasta que se reinicie jighub (un binario nuevo empieza de cero); si pasó de procesador, una hora;
si pudo ser la carga, 30 s. Así un README hostil no se repinta en cada visita. El código que no dio tiempo a colorear se
recuerda una hora.

**La petición espera 2,5 s en total** (`readmeWait`). Si no hubo sitio sale el texto sin formato, marcado con
`<p data-espera>`, y la página lo vuelve a pedir **una sola vez** a los 2 s (`ui.Lectura`: un disparador htmx fuera de lo que
cambia; la vista previa del editor hace lo mismo desde su isla). Lo que seguía pintándose termina detrás y queda en la caché.
El feed Atom comparte 3 s entre todas las notas y, sin sitio, da solo el resumen.

1. Cada trozo de HTML se recorre con el tokenizador y se escribe de nuevo con una lista cerrada (`htmlAllowed`). Atributos:
   `id` y `name` (con prefijo `u-`), `title`, `lang`, `dir`, `align`, `width`, `height`, los de celdas y listas, `open`, y las
   clases `jh-*`. Nada de `style`, `on*`, `data-*`, htmx ni ARIA. `script`, `style`, `svg`, `math`, `iframe`, formularios y
   similares se van con su contenido. `<h1>` sale como `<h2>`.
2. Direcciones: enlaces `http`, `https`, `mailto`, anclajes y rutas del proyecto; imágenes por `/img` o del proyecto; vídeo solo
   del proyecto. Ninguna petición a terceros desde el navegador.
3. El documento entero se lee como un navegador y se reescribe, para que nada salga de su contenedor. Topes: 60 niveles, 512
   etiquetas sin cerrar, 32 de formato abiertas, y los de entrada y salida de siempre. Dentro de `<pre>` solo queda texto con
   formato (sin imágenes, `<sub>`, `<sup>`, `<small>`, `<del>`, `<s>`, `<q>` ni `dir`), y una fórmula queda como su TeX.

### Lo que se copia es lo que se ve

Lleva botón solo un bloque de código escrito en markdown (vallas o sangrado) fuera del HTML de la persona, con la única
excepción de un `<details>`: nunca un `<pre>` escrito en HTML ni nada dentro de tablas, `jh-*`, enlaces, `dir` o `align`, ni
con más de 20 renglones vacíos seguidos, un tramo de blancos de más de 1000, más de 4 marcas combinantes seguidas o
letras de derecha a izquierda que reordenen lo demás (una cifra detrás de ellas, un signo entre dos). `renderReadme` marca esos bloques (`codigo-md`)
y el segundo paso de `html.go` quita la marca a los envueltos.

`md.CopyableText(s)` es la regla única para el portapapeles: quita los caracteres de control, de dirección y de ancho cero
(conserva los ZWJ, ZWNJ y selectores que forman un emoji o una palabra) y dice si quitó alguno; `md.MarkHidden(s)` da el HTML
que los enseña marcados (`U+202E`). `md.CopyButtons` y «Copiar parche» de una sugerencia usan ambas; en pantalla los bloques
copiables parten las líneas largas (`web/src/css/readme.css`).

### En el resto: se reduce a texto

Comentarios, descripciones, issues, vista previa de conversación, API y avisos (`internal/md/crudo.go`, una pasada del
tokenizador): las etiquetas se quitan y queda su texto escapado; `<script>`, `<style>` y comentarios se van enteros; solo
`<br>` e `<img src alt>` tienen equivalente.

## Modelo de seguridad

Quien escribe un README puede ser cualquiera con acceso de escritura o alguien que propone un cambio; quien lo lee puede estar
con sesión abierta. El markdown se trata como entrada hostil, también para la memoria y la CPU del servidor.

### Qué puede salir

- Solo lo que escribe el propio motor. Los esquemas peligrosos (`javascript:`, `data:`) no llegan a un enlace; en un README
  solo pasan `http`, `https`, `mailto`, anclajes, `?consulta` y rutas del proyecto, y una ruta que se salga del proyecto se
  descarta. Los enlaces externos llevan `rel="noopener noreferrer nofollow ugc"` y los `id` el prefijo `u-`.

### Topes (`internal/md/limites.go`)

| Cuándo | Tope |
|---|---|
| Antes de analizar | 512 KiB, 40 000 líneas, 20 000 delimitadores, 50 contenedores por línea y 100 000 en total, 200 `:::`, 500 notas al pie, 100 000 celdas |
| Con el árbol, antes de reescribir enlaces | destino más título: 16 KiB por uso, y la suma no pasa del documento más 16 KiB |
| Al analizar | 100 bloques unos dentro de otros (50 niveles de lista, 100 citas); desde el renglón que no cabe, el resto sale como texto, con aviso y el original a un clic (`hondura.go`) |
| Fórmulas | 400 por documento, 48 KiB de TeX, 1 s de procesador (0,5 s si hay un solo pintor) y 500 ms de reloj cada una; las que pasen quedan como su TeX. Lo que faltó por tiempo se recuerda 30 s y se vuelve a pintar; lo demás es definitivo |
| Pintores | Los textos con fórmulas no ocupan todos: queda uno para el resto. En su cola quien tiene cuenta pasa delante; una visita sin sesión ocupa un turno por dirección y 1 s de procesador; si no le caben ve el texto con las fórmulas sin dibujar y un aviso, y durante 60 s no se vuelve a intentar para las visitas (`formulas_turno.go`, `pintor/padre.go`) |
| Al escribir | 8 veces la entrada (mínimo 256 KiB, máximo 8 MiB); fórmulas y código resaltado suman aparte |
| A la vez | 2 pintados y 1 análisis |
| Cuadernos | las celdas de texto suman como mucho 8 MiB de HTML |

Lo que pase de un tope sale como texto plano (los primeros 64 KiB), con un aviso y, en un archivo, el enlace para verlo
entero. No hay tope por persona.

La CSP de las páginas (`style-src 'self'`, `img-src 'self' data:`, sin scripts en línea sin nonce) es la segunda barrera.
Las pruebas están en `internal/md/readme_test.go`, `html_test.go`, `ataques_test.go`, `html_ataque_test.go` y
`hostil_ataque_test.go` (los dos últimos con la etiqueta `ataque`).

### Proxy de imágenes `/img`

Las imágenes externas se reescriben a `/img?u=…&s=…` (`internal/imgproxy`). Así el lector no toca la máquina de un tercero,
que no conoce su IP, y la CSP no se abre a la red.

- La firma es un HMAC-SHA256 recortado a 16 bytes con una clave derivada de la maestra: solo se descarga lo que jighub
  escribió en una página. No es un proxy abierto. La firma no caduca.
- La descarga usa `internal/netguard` (no llega a redes internas, tampoco por redirección ni por un nombre que resuelva hacia
  dentro), solo `http` y `https`, sin bajar de `https` a `http`, hasta 5 MB, 10 s y 16 descargas a la vez, 4 como mucho por
  dirección de quien pide (IPv6: su /64); las demás suyas esperan turno, y la
  última cuarta parte de las 16 solo es para quien no tiene ninguna dentro. Lo que está en la caché no cuenta.
- El tipo se decide por los primeros bytes, no por lo que diga el origen: PNG, JPEG, GIF, WebP, AVIF, ICO o SVG. La respuesta
  lleva `nosniff`, y una CSP con `sandbox` para que un SVG abierto directamente no ejecute ni pida nada.
- Hay caché en memoria (32 MB con un límite de 768 MB, 18 con 896, hasta 48; 1 h; los fallos, 5 min).

Lo que el proxy no evita: quien pone la imagen puede usar una dirección única y saber que la página se vio (no quién la vio),
porque la primera petición llega a su servidor desde jighub.

## Fórmulas y diagramas

El porqué de cada elección está en `docs/DECISIONES.md`, «diagramas Mermaid y fórmulas».

### Fórmulas: MathML en el servidor

- `$…$`, `$$…$$` y ```` ```math ```` (`internal/md/formulas.go`). Las reglas contra falsos positivos están probadas en
  `formulas_test.go`.
- Las convierte Temml dentro de goja (`internal/md/tex.go`), con `trust:false` y topes de tiempo, tamaño y número. Sin script
  en la página y sin tocar la CSP.
- El MathML se vuelve a construir con una lista propia (`cleanMathML`, en `mathml.go`): sin `href`, `style`, `maction` ni
  `annotation-xml`. Cualquier elemento fuera de la lista descarta la fórmula entera y queda su TeX. `<math>` escrito a mano
  no se pinta.
- `HTMLOptions.NoMath` las deja como texto (feed Atom de versiones).
- `internal/md/temml/temml.min.js` es copia del paquete npm; la mantiene `web/build.mjs`.

### Diagramas: marco aislado

- El servidor entrega el bloque como código. La isla `web/src/islands/diagrama.js` se pide solo si la página trae un
  diagrama, y crea un `<iframe sandbox="allow-scripts">` sin `allow-same-origin` al acercarse a la vista.
- El marco es `/static/marco/diagrama` (`internal/web/marco.go`), con su CSP: `default-src 'none'`, `script-src` solo sus dos
  archivos, `style-src 'unsafe-inline'` solo ahí y `sandbox` en la cabecera. No tiene red ni acceso a cookies o a la página.
- Se hablan por `postMessage`: va el texto y los colores, vuelve la altura o un error.
- La página principal solo añade `frame-src 'self'`, que además impide que el marco navegue a otro sitio.

## Límites conocidos

- MathML lo dibuja cada navegador con sus fuentes: el trazo cambia entre Chromium, Firefox y Safari. Solo se comprobó en
  Chromium.
- Un diagrama muy ancho se encoge hasta el 55 % y después se desplaza de lado; en un teléfono el texto queda pequeño.
- Una imagen sin `width` ni `height` solo reserva un hueco mínimo (1,25em), así que la página puede saltar al cargarla.

## Editor

Al editar o crear un `.md` desde la web (`internal/web/code_readme_editor.go` y `.templ`, isla `web/src/islands/edicion.js`):

- **Vista previa al lado** desde 960 px de ancho; por debajo, pestañas «Escribir» y «Vista previa». Se actualiza 500 ms después
  de dejar de escribir. Usa `RenderReadme` con las mismas `HTMLOptions` que la página del archivo, en el `@N` con que se abrió el
  editor: una imagen que todavía no está en el tronco sale rota hasta guardarla.
- `POST /{org}/{proj}/vista-previa` (`ruta`, `base`, `contenido`) devuelve el fragmento ya seguro (la comparten las tablas,
  los mapas y los cuadernos: `docs/diseno/EDITOR-CUADERNOS-Y-VISTA-PREVIA.md`). Exige sesión,
  `project.propose` y el origen de la página, como guardar; admite hasta 512 KiB de texto y 600 peticiones por persona cada
  10 minutos. No lee ni escribe en jig.
- **Sin JavaScript** el botón «Vista previa» envía el formulario (`accion=vista`) y muestra el resultado debajo del cuadro.
- **Insertar** pone en el cursor un ejemplo de portada, botones, columnas, tarjetas, galería, desplegable, alerta, tabla o
  imagen por tema (`readmeBlocks`). Necesita JavaScript.
- **Plantillas** «Biblioteca», «Aplicación» y «Herramienta de línea de comandos» (`internal/web/plantillas_readme/`): salen con
  el cuadro vacío, en un README o al crear un archivo sin nombre, y nunca pisan texto. Sus imágenes van comentadas para no
  salir rotas, y sus anclas van sin tildes para que sirvan igual en jighub y en GitHub.
