package vcodigo

import (
	"context"
	"path"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// readmeOption es un botón del editor: un bloque que se inserta o una plantilla de partida.
type readmeOption struct {
	ID    string
	Label idioma.Texto
	Text  string
}

var ReadmeTemplates = []readmeOption{
	{ID: "biblioteca", Label: textos.CodigoEditarBiblioteca},
	{ID: "aplicacion", Label: textos.CodigoEditarAplicacion},
	{ID: "herramienta", Label: textos.CodigoEditarHerramientaCLI},
}

// readmeBlocks son los ejemplos que insertan los botones. Las líneas en blanco dentro de los <div> hacen que el markdown de
// dentro se interprete, aquí y en GitHub.
var readmeBlocks = []readmeOption{
	{ID: "portada", Label: textos.CodigoEditarBloquePortada, Text: `<div class="jh-hero" align="center">

<!-- Logo: quita estas líneas de comentario y pon la ruta de tu imagen.
<img src="docs/logo.png" alt="Logo del proyecto" width="96">
-->

# Nombre del proyecto

<p>Un lema de una frase: qué resuelve y para quién.</p>

<div class="jh-buttons">

[Empezar](#empezar) [Saber más](#saber-mas)

</div>

</div>`},
	{ID: "botones", Label: textos.CodigoEditarBloqueBotones, Text: `<div class="jh-buttons">

[Empezar](#empezar) [Saber más](#saber-mas)

</div>`},
	{ID: "columnas", Label: textos.CodigoEditarBloqueColumnas, Text: `<div class="jh-columns">
<div>

### Primera columna

Texto de la primera columna.

</div>
<div>

### Segunda columna

Texto de la segunda columna.

</div>
</div>`},
	{ID: "tarjetas", Label: textos.CodigoEditarBloqueTarjetas, Text: `<div class="jh-cards">
<div>

### Primera tarjeta

Qué es, en dos líneas.

</div>
<div>

### Segunda tarjeta

Qué es, en dos líneas.

</div>
</div>`},
	{ID: "galeria", Label: textos.CodigoEditarBloqueGaleria, Text: `<div class="jh-gallery">

[![Pantalla principal](docs/captura-1.png)](docs/captura-1.png)
[![Ajustes](docs/captura-2.png)](docs/captura-2.png)

</div>`},
	{ID: "desplegable", Label: textos.CodigoEditarBloqueDesplega, Text: `<details>
<summary>Ver los detalles</summary>

Lo que solo interesa a quien quiera profundizar.

</details>`},
	{ID: "alerta", Label: textos.CodigoEditarBloqueAlerta, Text: `> [!NOTE]
> Algo que conviene saber antes de seguir. Otros tipos: TIP, IMPORTANT, WARNING y CAUTION.`},
	{ID: "tabla", Label: textos.CodigoEditarBloqueTabla, Text: `| Nombre | Para qué sirve |
| --- | --- |
| Primera fila | Su explicación |
| Segunda fila | Su explicación |`},
	{ID: "imagen-tema", Label: textos.CodigoEditarBloqueImagenTem, Text: `<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/captura-oscuro.png">
  <img src="docs/captura-claro.png" alt="Describe lo que se ve en la imagen">
</picture>`},
}

// PreviewPanel dice si el editor lleva el panel de la vista previa. Al crear se pinta aunque la ruta aún no tenga vista: la
// isla lo enciende cuando se escribe.
func (vm EditVM) PreviewPanel() bool {
	return vm.Tab == "editar" && (vm.Mode == "crear" || PreviewKind(vm.Path) != "")
}

// PreviewActive dice si la ruta actual tiene vista previa.
func (vm EditVM) PreviewActive() bool { return vm.Tab == "editar" && PreviewKind(vm.Path) != "" }

// MarkdownActive dice si la ruta actual es de markdown: lleva bloques y el texto se parte.
func (vm EditVM) MarkdownActive() bool { return vm.Tab == "editar" && vbase.IsMarkdown(vm.Path) }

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
	rel, err := CheckEditPath(vm.Path)
	if err != nil || PreviewKind(rel) == "" {
		return "", ""
	}
	html, bad := RenderPreview(ctx, vm.RefBase, vm.Base, rel, vm.Content)
	if bad != nil {
		return "", bad.Msg
	}
	if vm.MarkMissing != nil {
		html = vm.MarkMissing(vm.Base, html)
	}
	return html, ""
}
