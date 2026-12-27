---
titulo: Notebooks, tables, maps and PDF
resumen: What you see when you open a notebook, a CSV, a GeoJSON map, an audio file, a video or a PDF in the code, and up to what size.
grupo: Conceptos de jig en la web
orden: 20
---

When you open one of these files in **Code**, jighub shows it in its own form. It executes nothing. Whoever can see the file can see it, and **Download** always delivers the original.

## Jupyter notebooks (`.ipynb`)

You get the cells and the outputs that were saved in the file. It shows text, errors, PNG, JPEG, GIF and SVG images (drawn as images: they execute nothing and request nothing from outside), markdown, formulas and JSON. If an output's HTML is a single table (a pandas DataFrame), it shows as a table: only its rows, cells and their text are taken, up to 200 rows and 50 columns. The rest of the HTML, JavaScript and interactive controls **are not shown**; the file is in **Code**.

| What | Up to |
|---|---|
| File | 8 MB |
| Cells | 400 |
| Outputs per cell | 100 |
| Text of one output | 200 KB |
| One image, and all together | 2 MB and 6 MB |

## CSV and TSV

A table with the first row as header. A formula shows as text. The first MB is read, with at most 1,000 columns and a million cells. Each page holds up to 1,000 rows, or fewer if there are many columns, and a long cell is cut. **Preview | Code** switches between the table and the text.

**Filter rows** keeps those containing the text in any column, or in the one you choose next to it, ignoring case and accents. Pressing a column name sorts from lowest to highest, again from highest to lowest, and a third time returns the file's order; empty cells go last. Each row's number is still that of the file. The filter and the order go in the address, so it can be shared.

## Archives (`.zip`, `.tar.gz`)

Of a `.zip` (also `.jar`, `.war`, `.whl`, `.nupkg`, `.vsix`), a `.tar`, a `.tar.gz` or `.tgz` and a `.crate` you see what's inside: names and sizes. Nothing is extracted or opened: for that, **Download**. Up to 8 MB of archive and 2,000 entries; a `.tar.gz` is read up to 64 MB decompressed.

## 3D parts (`.stl`)

The part is drawn with flat shading, without perspective, from **Isometric**, **Front**, **Side** or **Top** (each is a link that can be shared), and it says how wide, deep and high it is in the file's units. It isn't rotated with the mouse: for that, download it. Up to 4 MB and 30,000 triangles, binary or text.

## Maps (`.geojson` and `.topojson`)

Points, lines and polygons (with their holes) are drawn on a plain background: **there is no street map** because jighub requests nothing from outside services. Zoom with the buttons, with a pinch or Ctrl/⌘ and the wheel, and pan by dragging. With the map focused: arrows to pan, **+** and **-** to zoom in and out, **0** to see everything. Pressing a feature, or opening it in the list, shows its properties as text; links aren't activated. **Esc** releases it.

Coordinates are longitude and latitude. What isn't a pair of numbers in that range is discarded, so a file in meters (another projection) isn't drawn. Data on both sides of the 180th meridian (Fiji, the Aleutians) is drawn together if it all fits within 90° around it; if not, each vertex goes at its longitude and a line crossing it cuts across the drawing.

From a TopoJSON the geometries are assembled from their shared edges and drawn the same way, with the same limits.

| What | Up to |
|---|---|
| File | 4 MB |
| Features and vertices | 2,000 and 100,000 |
| Properties per feature | 30, of 300 characters |
| Nested geometry collections | 8 |

## API descriptions (OpenAPI and Swagger)

In a change, **Preview** compares the two versions by operations and schemas, not by lines of YAML. An `openapi.yaml`, `openapi.json` or `swagger.*` (also `nombre.openapi.yaml`) shows as a list of operations by tag, with their parameters, the body they ask for and their responses, and the schemas at the end. It is read-only: nothing is called from here and references to other files aren't followed. Up to 1 MB, 500 operations and 200 schemas. **Preview | Code** switches to the text.

## License

Above the root `LICENSE` (or `COPYING`), if its text is that of a known license, you get a summary of what it allows, what it requires and what it doesn't give. It is for guidance: the text rules. Nothing is summarized for a modified license.

## Invisible characters

There are characters that don't show on screen but change what a program does or what an agent reads: those that reverse the order of text, zero-width ones and the "tags" with which whole sentences are hidden. When a file has them, the page warns with the lines and each one is marked with its code (for example **U+202E**). The same in the differences of a change and a proposal. Copying gives the original text. The zero-width joiners of emojis and of scripts such as Persian don't count.

## Large text files

Over 1 MB and up to 64 MB, a text file is read in parts of 256 KB: **Previous**, **Next** and **Go to line**. Line numbers are those of the file and can be selected and linked as always; a link to a line opens its part. Only the first part is colored. They have no line-by-line authorship. Larger than that, you see the beginning and the rest is in raw.

## Text that isn't UTF-8

A file in UTF-16 (with its mark at the start, like those Windows writes) or in Latin-1 is shown converted, and the page says so. It has no line-by-line authorship. Raw and download deliver the original bytes.

A file with execute permission has **executable** next to its details.

## Diagrams (`.mmd`, `.mermaid`)

In a change, **Preview** shows the diagram before and after.

A Mermaid file is seen drawn, like a README's `mermaid` block, up to 50,000 bytes. **Preview | Code** switches between the drawing and the text.

## Audio and video

A video (`.mp4`, `.m4v`, `.webm`, `.mov`, `.ogv`) or audio (`.mp3`, `.wav`, `.ogg`, `.oga`, `.opus`, `.flac`, `.m4a`, `.aac`) plays on the page with your browser's player. It doesn't start by itself and is downloaded in parts as you advance. Whether it sounds or shows depends on the formats your browser understands; if it can't, you have the link to download it. A file with that name that is actually text opens as text.

## PDF

jighub doesn't open it inside the page: a PDF can carry code, and nothing from projects is executed here. You see how much it weighs and download it.

## What changed, by cells

In the **Files** of a change and in **Compare**, a notebook or a table opens in **Cells**: rows and columns in a CSV or TSV; cells, lines and outputs in a notebook. **Lines** goes back to the usual diff, which is where you comment. A Markdown opens in **Lines**, and **Preview** shows it in already rendered blocks (paragraphs, lists, headings, tables, code): the earlier text next to the current one, only in what changed. With a map (`.geojson`, `.topojson`) or a text `.stl` part, **Preview** shows the earlier drawing next to the current one, up to 64 KB per side. In a proposal too, if you signed in with your account; between two versions of a proposal there are only lines.

An image that changes is seen before and after, also in a proposal if you signed in with your account (up to 1 MB per file there).

A notebook's execution number and metadata don't count, nor are its HTML outputs compared.

| What | Up to |
|---|---|
| CSV or TSV, per version | 1 MB |
| Notebook, per version | 8 MB and 400 cells |
| Rows and columns on view | 500 and 40 |
| Notebook cells on view | 200 |

If a file goes over the limit, the view says so and offers the lines.

When something is trimmed, the page says so.
