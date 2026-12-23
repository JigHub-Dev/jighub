package api_test

import (
	"strings"
	"testing"

	"jighub/internal/api"
)

// lines da solo ese tramo, con cuántas líneas tiene el archivo, también si pasa de 2 MiB.
func TestArchivoPorTramos(t *testing.T) {
	f := setup(t)
	content := "uno\ndos\ntres"
	jd := fakeJigd(t, func(op string, _ map[string]any) (any, string) {
		if op != "cat" {
			return nil, "InvalidArgument"
		}
		return map[string]any{"content": content, "encoding": "utf8", "offset": 0, "eof": true, "size": len(content), "kind": "file", "tx": 3, "path": "a.txt"}, ""
	})
	f.a.SetTools(api.Tools{JD: jd})
	url := "/api/v1/projects/acme/abierto/file?path=a.txt&lines="
	code, obj, _, _ := f.get(url+"2-9", "")
	if code != 200 || obj["content"] != "dos\ntres" || obj["from_line"] != float64(2) || obj["to_line"] != float64(3) || obj["total_lines"] != float64(3) {
		t.Fatalf("tramo: %d %v", code, obj)
	}
	content = "primera\n" + strings.Repeat("x\n", 1<<20+5)
	code, obj, _, _ = f.get(url+"1-2", "")
	if code != 200 || obj["content"] != "primera\nx\n" || obj["total_lines"] != float64(1<<20+6) {
		t.Fatalf("archivo grande: %d %v", code, obj["total_lines"])
	}
}
