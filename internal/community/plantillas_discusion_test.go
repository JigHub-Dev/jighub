package community

import (
	"strings"
	"testing"

	"jighub/internal/issues"
)

func TestPlantillasDeDiscusion(t *testing.T) {
	files := map[string]string{
		".jighub/DISCUSSION_TEMPLATE/Preguntas.md": "---\r\nname: Pregunta\r\n---\r\n## Qué intentas\r\n",
		".jighub/DISCUSSION_TEMPLATE/ideas.md":     "## Qué propones\n",
		".jighub/DISCUSSION_TEMPLATE/vacia.md":     "---\nname: Nada\n---\n",
		".jighub/DISCUSSION_TEMPLATE/rota.md":      "",
		".jighub/DISCUSSION_TEMPLATE/mostrar.yml":  "body: []\n",
		".jighub/DISCUSSION_TEMPLATE/sub/otra.md":  "no cuenta",
		".jighub/ISSUE_TEMPLATE/fallo.md":          "no cuenta",
	}
	root := map[string]string{}
	for path := range files {
		root[strings.ToLower(path)] = path
	}
	list, warnings := DiscussionTemplates(root, func(path string) (string, bool) {
		return files[path], !strings.HasSuffix(path, "rota.md")
	})
	if len(list) != 2 || list[0].Category != "ideas" || list[1].Category != "preguntas" {
		t.Fatalf("plantillas: %+v", list)
	}
	if list[1].Body != "## Qué intentas\n" || list[1].Path != ".jighub/DISCUSSION_TEMPLATE/Preguntas.md" {
		t.Errorf("sin el encabezado y con su ruta: %+v", list[1])
	}
	if len(warnings) != 2 || warnings[0].Source != ".jighub/DISCUSSION_TEMPLATE/mostrar.yml" || warnings[1].Source != ".jighub/DISCUSSION_TEMPLATE/rota.md" {
		t.Errorf("avisos: %+v", warnings)
	}
}

func TestPlantillasDeDiscusionConTope(t *testing.T) {
	root := map[string]string{}
	for i := range issues.MaxTemplateFiles + 5 {
		path := DiscussionTemplateDir + "c" + string(rune('a'+i/26)) + string(rune('a'+i%26)) + ".md"
		root[path] = path
	}
	read := 0
	list, warnings := DiscussionTemplates(root, func(string) (string, bool) { read++; return "x", true })
	if read != issues.MaxTemplateFiles || len(list) != issues.MaxTemplateFiles || len(warnings) != 1 {
		t.Errorf("leídos %d, ofrecidos %d, avisos %d", read, len(list), len(warnings))
	}
	list, warnings = DiscussionTemplates(root, func(string) (string, bool) { return strings.Repeat("x", issues.MaxTemplateFile), true })
	if len(list) != issues.MaxTemplateBytes/issues.MaxTemplateFile || len(warnings) != 1 {
		t.Errorf("por tamaño: %d, avisos %d", len(list), len(warnings))
	}
}
