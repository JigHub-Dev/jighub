package issues

import "strings"

// Problems dice por qué jighub no usará tal cual un archivo de .jighub/ISSUE_TEMPLATE/ (un formulario con errores, un
// config.yml que no se entiende); nil si vale o si path no es una plantilla. Es lo mismo que avisa la página de issue nuevo,
// dicho sobre el propio archivo.
func Problems(path string, src []byte) []string {
	name, ok := strings.CutPrefix(path, templateDir+"/")
	if !ok || strings.Contains(name, "/") || !isTemplateFile(name) {
		return nil
	}
	if len(src) > maxTemplateFile {
		return []string{"el archivo pesa más de 64 KiB: no se usa"}
	}
	build := newCatalogBuilder()
	build.add(path, src)
	var out []string
	for _, w := range build.catalog().Warnings {
		out = append(out, w.Problems...)
	}
	return out
}
