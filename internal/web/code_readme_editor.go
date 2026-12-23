package web

import (
	"context"
	"embed"
	"path"
	"strings"
)

// Escribir un README (docs/README-RICOS.md, «Editor»): plantillas y bloques. La vista previa, que comparte con tablas,
// mapas y cuadernos, está en code_vista_previa.go.

//go:embed plantillas_readme/*.md
var readmeTemplateFS embed.FS

// readmeOption es un botón del editor: un bloque que se inserta o una plantilla de partida.
type readmeOption struct{ ID, Label, Text string }

var readmeTemplates = []readmeOption{
	{ID: "biblioteca", Label: "Biblioteca"},
	{ID: "aplicacion", Label: "Aplicación"},
	{ID: "herramienta", Label: "Herramienta de línea de comandos"},
}

// readmeBlocks son los ejemplos que insertan los botones. Las líneas en blanco dentro de los <div> hacen que el markdown de
// dentro se interprete, aquí y en GitHub.
var readmeBlocks = []readmeOption{
	{ID: "portada", Label: "Portada", Text: `<div class="jh-hero" align="center">

<!-- Logo: quita estas líneas de comentario y pon la ruta de tu imagen.
<img src="docs/logo.png" alt="Logo del proyecto" width="96">
-->

# Nombre del proyecto

<p>Un lema de una frase: qué resuelve y para quién.</p>

<div class="jh-buttons">

[Empezar](#empezar) [Saber más](#saber-mas)

</div>

</div>`},
	{ID: "botones", Label: "Botones", Text: `<div class="jh-buttons">

[Empezar](#empezar) [Saber más](#saber-mas)

</div>`},
	{ID: "columnas", Label: "Columnas", Text: `<div class="jh-columns">
<div>

### Primera columna

Texto de la primera columna.

</div>
<div>

### Segunda columna

Texto de la segunda columna.

</div>
</div>`},
	{ID: "tarjetas", Label: "Tarjetas", Text: `<div class="jh-cards">
<div>

### Primera tarjeta

Qué es, en dos líneas.

</div>
<div>

### Segunda tarjeta

Qué es, en dos líneas.

</div>
</div>`},
	{ID: "galeria", Label: "Galería", Text: `<div class="jh-gallery">

[![Pantalla principal](docs/captura-1.png)](docs/captura-1.png)
[![Ajustes](docs/captura-2.png)](docs/captura-2.png)

</div>`},
	{ID: "desplegable", Label: "Desplegable", Text: `<details>
<summary>Ver los detalles</summary>

Lo que solo interesa a quien quiera profundizar.

</details>`},
	{ID: "alerta", Label: "Alerta", Text: `> [!NOTE]
> Algo que conviene saber antes de seguir. Otros tipos: TIP, IMPORTANT, WARNING y CAUTION.`},
	{ID: "tabla", Label: "Tabla", Text: `| Nombre | Para qué sirve |
| --- | --- |
| Primera fila | Su explicación |
| Segunda fila | Su explicación |`},
	{ID: "imagen-tema", Label: "Imagen por tema", Text: `<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/captura-oscuro.png">
  <img src="docs/captura-claro.png" alt="Describe lo que se ve en la imagen">
</picture>`},
}

func readmeTemplate(id, name string) (string, bool) {
	for _, t := range readmeTemplates {
		if t.ID != id {
			continue
		}
		b, err := readmeTemplateFS.ReadFile("plantillas_readme/" + id + ".md")
		if err != nil {
			return "", false
		}
		return strings.ReplaceAll(string(b), "{{nombre}}", name), true
	}
	return "", false
}

// applyReadmeTemplate llena el formulario con una plantilla. Nunca pisa texto. Devuelve el problema, o "".
func applyReadmeTemplate(f *editForm, id, name string) string {
	text, ok := readmeTemplate(id, name)
	switch {
	case !ok:
		return "Esa plantilla no existe."
	case strings.TrimSpace(f.Content) != "":
		return "El archivo ya tiene texto: bórralo si quieres partir de una plantilla."
	}
	if f.Path == "" || strings.HasSuffix(f.Path, "/") {
		f.Path += "README.md"
	}
	if !isMarkdown(f.Path) {
		return "Las plantillas son para archivos .md: cambia la ruta."
	}
	f.Content = text
	return ""
}

// PreviewPanel dice si el editor lleva el panel de la vista previa. Al crear se pinta aunque la ruta aún no tenga vista: la
// isla lo enciende cuando se escribe.
func (vm EditVM) PreviewPanel() bool {
	return vm.Tab == "editar" && (vm.Mode == "crear" || previewKind(vm.Path) != "")
}

// PreviewActive dice si la ruta actual tiene vista previa.
func (vm EditVM) PreviewActive() bool { return vm.Tab == "editar" && previewKind(vm.Path) != "" }

// MarkdownActive dice si la ruta actual es de markdown: lleva bloques y el texto se parte.
func (vm EditVM) MarkdownActive() bool { return vm.Tab == "editar" && isMarkdown(vm.Path) }

// ShowTemplates: las plantillas solo se ofrecen con el cuadro vacío, en un README o al crear un archivo sin nombre todavía.
func (vm EditVM) ShowTemplates() bool {
	if strings.TrimSpace(vm.Content) != "" {
		return false
	}
	switch strings.ToLower(path.Base(vm.Path)) {
	case "readme.md", "readme.markdown":
		return true
	}
	return vm.Mode == "crear" && (vm.Path == "" || strings.HasSuffix(vm.Path, "/"))
}

// Preview es el HTML saneado de lo que hay en el cuadro y, si no se puede pintar, por qué.
func (vm EditVM) Preview(ctx context.Context) (html, problem string) {
	rel, err := checkEditPath(vm.Path)
	if err != nil || previewKind(rel) == "" {
		return "", ""
	}
	html, bad := renderPreview(ctx, vm.RefBase, vm.Base, rel, vm.Content)
	if bad != nil {
		return "", bad.Msg
	}
	if vm.markMissing != nil {
		html = vm.markMissing(vm.Base, html)
	}
	return html, ""
}
