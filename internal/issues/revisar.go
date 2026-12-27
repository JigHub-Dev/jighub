package issues

import (
	"context"
	"strings"

	"jighub/internal/textos"
)

// Problems dice por qué jighub no usará tal cual un archivo de .jighub/ISSUE_TEMPLATE/ (un formulario con errores, un
// config.yml que no se entiende); nil si vale o si path no es una plantilla. Es lo mismo que avisa la página de issue nuevo,
// dicho sobre el propio archivo.
func Problems(path string, src []byte) []string {
	return ProblemsIn(textos.IssuesEEspanol(), path, src)
}

// ProblemsIn es Problems en el idioma de ctx.
func ProblemsIn(ctx context.Context, path string, src []byte) []string {
	name, ok := strings.CutPrefix(path, templateDir+"/")
	if !ok || strings.Contains(name, "/") || !isTemplateFile(name) {
		return nil
	}
	if len(src) > maxTemplateFile {
		return []string{textos.IssuesEArchivoGrande.T(ctx)}
	}
	build := newCatalogBuilder()
	build.add(path, src)
	var out []string
	for _, w := range build.catalog().Warnings {
		out = append(out, w.ProblemsIn(ctx)...)
	}
	return out
}
