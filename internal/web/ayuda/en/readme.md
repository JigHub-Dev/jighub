---
titulo: Good-looking READMEs
resumen: What a README can contain on jighub, with the code for each block and how it looks.
grupo: Empezar
orden: 10
motor: readme
---

A project's or folder's README, your profile README and release notes accept GitHub markdown, part of HTML and five layout blocks of jighub's own. Below, each thing comes with its code and its result, rendered by the same engine that renders your READMEs.

The `jh-hero`, `jh-buttons`, `jh-columns`, `jh-cards` and `jh-gallery` blocks are classes that GitHub ignores: if you have a mirror on GitHub, the text reads the same there, one below the other.

# Regular markdown

Headings, lists, links, tables, checkboxes, footnotes, emoji and syntax highlighting.

````markdown
| Command | What it does |
|---|---|
| `jig start` | Gives you a working folder |
| `jig land` | Lands the change |

- [x] Installed
- [ ] First change :rocket:

The trunk moves in a straight line.[^trunk]

[^trunk]: Every change is an `@N`.

```go
func Saluda(nombre string) string { return "Hola, " + nombre }
```
````

**Result**

| Command | What it does |
|---|---|
| `jig start` | Gives you a working folder |
| `jig land` | Lands the change |

- [x] Installed
- [ ] First change :rocket:

The trunk moves in a straight line.[^trunk]

[^trunk]: Every change is an `@N`.

```go
func Saluda(nombre string) string { return "Hola, " + nombre }
```

The footnote appears at the end of the page.

# Alerts

There are five: `NOTE`, `TIP`, `IMPORTANT`, `WARNING` and `CAUTION`.

```markdown
> [!TIP]
> A new project already comes with its initial README.

> [!WARNING]
> Keep your recovery codes safe.
```

**Result**

> [!TIP]
> A new project already comes with its initial README.

> [!WARNING]
> Keep your recovery codes safe.

# Collapsible sections

`:::details Title` and `:::` wrap normal markdown and can be nested. GitHub's `<details>` tag works too.

```markdown
:::details Install from source
You need **Go** and **PostgreSQL**.
:::

<details>
<summary>Environment variables</summary>

They are in `.env.example`.

</details>
```

**Result**

:::details Install from source
You need **Go** and **PostgreSQL**.
:::

<details>
<summary>Environment variables</summary>

They are in `.env.example`.

</details>

Inside an HTML tag, leave a blank line before and after the markdown so it is read as markdown.

# A bit of HTML

For what markdown can't do: centering, keys, subscripts and the size of an image.

```html
<p align="center">Press <kbd>Ctrl</kbd> + <kbd>K</kbd> to search. Write H<sub>2</sub>O or x<sup>2</sup>.</p>

<p align="center"><img src="img/marca.svg" width="64" height="64" alt="Sample logo"></p>
```

**Result**

<p align="center">Press <kbd>Ctrl</kbd> + <kbd>K</kbd> to search. Write H<sub>2</sub>O or x<sup>2</sup>.</p>

<p align="center"><img src="img/marca.svg" width="64" height="64" alt="Sample logo"></p>

Declare `width` and `height` on your images: that way the page doesn't jump while they load.

# One image per theme

`<picture>` chooses the image according to the theme being viewed: the reader's system theme or the one chosen in jighub.

```html
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/tema-oscuro-en.svg">
  <img src="img/tema-claro-en.svg" width="320" height="120" alt="Sample that says your system theme">
</picture>
```

**Result**

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/tema-oscuro-en.svg">
  <img src="img/tema-claro-en.svg" width="320" height="120" alt="Sample that says your system theme">
</picture>

# Cover (jh-hero)

Centers a logo, a title and a sentence at the top of the README. In your project the title is usually an `<h1>`.

```html
<div class="jh-hero">
  <img src="img/marca.svg" width="72" height="72" alt="">
  <h2>my-project</h2>
  <p>A sentence saying what it does and for whom.</p>
</div>
```

**Result**

<div class="jh-hero">
  <img src="img/marca.svg" width="72" height="72" alt="">
  <h2>my-project</h2>
  <p>A sentence saying what it does and for whom.</p>
</div>

# Buttons (jh-buttons)

They are normal links. The first one stands out, so put there what you most want people to do. Those that lead to another site show an arrow and don't stand out.

```html
<div class="jh-buttons">

[Get started](empezar) [Shortcuts](atajos)

</div>
```

**Result**

<div class="jh-buttons">

[Get started](empezar) [Shortcuts](atajos)

</div>

# Columns (jh-columns)

Each `<div>` inside is a column. On a phone they stack one below the other.

```html
<div class="jh-columns">
<div>

**For readers**

The code, its history and who wrote each line.

</div>
<div>

**For contributors**

How to propose a change and what gets reviewed.

</div>
</div>
```

**Result**

<div class="jh-columns">
<div>

**For readers**

The code, its history and who wrote each line.

</div>
<div>

**For contributors**

How to propose a change and what gets reviewed.

</div>
</div>

# Cards (jh-cards)

Like columns, with a border and background. They work well for three or four things of equal weight.

```html
<div class="jh-cards">
<div>

**Trunk**

A single line of changes, `@1`, `@2`, `@3`.

</div>
<div>

**Green**

The last point the server tested and passed.

</div>
<div>

**Zones**

Folders that need a person's approval.

</div>
</div>
```

**Result**

<div class="jh-cards">
<div>

**Trunk**

A single line of changes, `@1`, `@2`, `@3`.

</div>
<div>

**Green**

The last point the server tested and passed.

</div>
<div>

**Zones**

Folders that need a person's approval.

</div>
</div>

# Gallery (jh-gallery)

A grid of screenshots, all cropped to the same proportion. Link each one to its full version and describe what it shows in `alt`.

```html
<div class="jh-gallery">

[![Sample of a list](img/captura-lista-en.svg)](img/captura-lista-en.svg)
[![Sample of a diff](img/captura-diff-en.svg)](img/captura-diff-en.svg)

</div>
```

**Result**

<div class="jh-gallery">

[![Sample of a list](img/captura-lista-en.svg)](img/captura-lista-en.svg)
[![Sample of a diff](img/captura-diff-en.svg)](img/captura-diff-en.svg)

</div>

# Video

Only videos stored in the project itself. It shows the browser's controls and doesn't start by itself. Only the code is here, because the documentation has no sample video.

```html
<video src="docs/demo.mp4" width="640" poster="docs/demo.png"></video>
```

# Front matter

If a `.md` file starts with a YAML block between two `---` lines (title, labels, date), it shows as a table at the top. Only in files: in a comment, `---` is still a rule. Up to 16 KB and 50 keys; if it isn't YAML of keys and values, it is read as ordinary markdown.

# Printing

Printing from the browser (or saving as PDF) a document, a wiki page or a code file gives the whole content, without the header or buttons and with long lines wrapped.

# Videos

`![The demo](demo.mp4)` with a video from the project (`.mp4`, `.webm`, `.mov`, `.m4v`, `.ogv`) shows as a player. It doesn't start by itself. With audio, you get a link to its page, which plays it. A link to `archivo#L10` or `archivo#L10-L20` opens that project file with the lines highlighted. One to `archivo?raw=true` gives the content as it is, and one to `archivo?plain=1`, the code view.

As on GitHub, an image whose address ends in `#gh-dark-mode-only` is only seen with the dark theme, and one ending in `#gh-light-mode-only`, only with the light one.

# Linking to a section

When you hover over a heading, `#` appears: it is the link to that section. With the keyboard you reach it with Tab.

# Which files are markdown

`.md`, `.markdown`, `.mdown`, `.mdwn`, `.mkd`, `.mkdn`, `.mkdown`, `.mdx`, `.rmd` and `.qmd` are rendered as markdown. Nothing in an `.mdx` or `.rmd` is executed: their components and code show as text.

# READMEs in other formats

If the folder has no Markdown README, `README.rst`, `README.adoc`, `README.org` or `README.txt` is looked for. The first 512 KB are read.

A `.rst` (reStructuredText) shows formatted, as a README and on its page: sections, lists, code blocks, links, images and badges, admonitions (`note`, `warning`…) and `contents`. It isn't a full interpreter: tables show as text, unknown Sphinx directives show only their content, and `include` and `raw` do nothing. **Preview | Code** switches to the text. If it isn't in UTF-8 or is over 512 KB, the README shows as text.

A `.adoc` or `.asciidoc` (AsciiDoc) shows the same way: headings, lists, code and delimited blocks, simple tables, links, images, admonitions, `{name}` attributes and `:toc:`. `include::` does nothing and passthrough HTML (`++++`) doesn't show.

A `.org` (Org mode) too: headings, lists and checkboxes, `#+BEGIN_…` blocks, tables, links and emphasis; settings and `:PROPERTIES:` drawers don't show.

`.rst`, `.adoc` and `.org` also have a preview when you edit them and **Preview** in changes, like Markdown.

The others show as plain text, with their line breaks: jighub doesn't interpret those formats.

# Links and images

- A relative path like `docs/guia.md` opens that project file, at the same point of the trunk you are reading. Relative images and videos come from the project.
- An image from another site (a badge, for example) is downloaded by jighub and served by it, so whoever hosts it doesn't see who reads your README. It accepts PNG, JPEG, GIF, WebP, AVIF, ICO and SVG up to 5 MB.
- An anchor like `#instalar` jumps to the heading with that name.
- When viewing a `.md` file with two or more headings, the **Contents** button lists them so you can jump to any.

# Table of contents inside the document

A line that is just `[[_TOC_]]` or `[TOC]` shows as the list of headings, with their links. Only the first one, and up to 200 headings. Not in comments.

# Colors in conversations

In comments and descriptions, inline code that is just a color (`#0969da`, `rgb(9, 105, 218)` or `hsl(212, 92%, 45%)`) shows a swatch next to it.

# Maps and 3D parts

A `geojson`, `topojson` or `stl` (text) block is drawn, in a README, in a `.md` file and in conversations; the text stays below, in a collapsible. No street map and no rotating the part. Up to 64 KB per block and 4 drawings per document; what can't be read shows as code.

# Formulas

Write TeX between `$` and jighub turns it into MathML, which your browser draws without downloading anything. It works in READMEs, `.md` files, comments, descriptions, issues and proposals.

```markdown
The mean is $\bar{x} = \frac{1}{n}\sum_{i=1}^{n} x_i$.

$$
x = \frac{-b \pm \sqrt{b^2 - 4ac}}{2a}
$$
```

**Result**

The mean is $\bar{x} = \frac{1}{n}\sum_{i=1}^{n} x_i$.

$$
x = \frac{-b \pm \sqrt{b^2 - 4ac}}{2a}
$$

A ```` ```math ```` block does the same as `$$`.

Prices and variables are not taken as formulas: "it costs $20 and $30" or "$HOME and $PATH" stay as they are. For `$…$` to be a formula, it goes on a single line, with no space inside next to each `$` and with no letters or digits stuck to it outside. To write a `$` that opens nothing, use `\$`.

If a formula has an error, you see its text with a dotted underline. There are no commands that create links, load images or set styles by hand (`\href`, `\includegraphics`, `\style`). Each formula takes up to 4,000 characters, and each document up to 400 formulas.

# Diagrams

A ```` ```mermaid ```` block is drawn with [Mermaid](https://mermaid.js.org/intro/syntax-reference.html), with jighub's colors and theme.

````markdown
```mermaid
flowchart LR
  A[Working folder] -->|jig land| B[Trunk]
  B --> C{Green?}
  C -->|no| D[Revert the culprit]
```
````

**Result**

```mermaid
flowchart LR
  A[Working folder] -->|jig land| B[Trunk]
  B --> C{Green?}
  C -->|no| D[Revert the culprit]
```

The diagram is drawn in an isolated frame with no network: external images, links and `click` commands inside the diagram don't work. The renderer is downloaded only on pages that have a diagram, when you get close to it. Below it is "Show the diagram source". Without JavaScript, or if the diagram has an error, you see the text. A very wide one is shrunk and, if it still doesn't fit, scrolls sideways.

# What doesn't show

jighub cleans the HTML before showing it: only a list of tags and attributes gets through. Scripts, styles, frames (`iframe`), forms, hand-written SVG drawings, event attributes and classes other than those above are removed. An `<h1>` shows as `<h2>`. If the HTML is too complex (hundreds of unclosed or nested tags) or can't be prepared in time, the README shows without it: its text remains.

HTML is only interpreted in READMEs, `.md` files, release notes, the profile and this documentation. In comments, descriptions, issues and proposals it stays as text.

# The "Copy" button

Code blocks written in markdown (with ```` ``` ````, `~~~` or indented) have their button, and it copies what you see: long lines wrap on screen and invisible characters (control, direction or zero-width) show marked, such as `U+202E`, and aren't copied.

A block has no button if it is inside HTML you wrote yourself (a `<div>`, a table, a `jh-*` column or card, a link), except a `<details>`; if it is written with `<pre>`; if it has more than 20 empty lines in a row; if it stacks more than 4 marks on one letter, which would cover the neighboring line; or if its right-to-left letters (Arabic, Hebrew) visibly change the order: a digit after them or a sign between two. In markdown lists, quotes and alerts it does have it.

# Try it before publishing

The web editor opens the file from its "Edit" button (the address is `/{org}/{project}/editar/README.md`) and shows the changes before saving. You need an account that can propose or land changes in the project.

Related: [Getting started on jighub](empezar), [Code, history and line-by-line authorship](autoria).
