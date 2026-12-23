package api_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/store"
)

// Un archivo de más de 2 MiB: en JSON se dice cómo conseguirlo; con format=raw lo manda la web por trozos, hasta 64 MiB.
func TestArchivoGrandeSaleEnBruto(t *testing.T) {
	f := setup(t)
	size := 3 << 20
	content := strings.Repeat("a", 2<<20+2)
	jd := fakeJigd(t, func(op string, _ map[string]any) (any, string) {
		if op != "cat" {
			return nil, "InvalidArgument"
		}
		return map[string]any{"content": content, "encoding": "utf8", "offset": 0, "eof": false, "total": size, "size": size, "kind": "file", "tx": 3, "path": "grande.bin"}, ""
	})
	f.a.SetTools(api.Tools{JD: jd})
	var asked string
	f.a.SetArchive(api.ArchiveTools{Raw: func(_ http.ResponseWriter, _ *http.Request, _ store.Project, _ uint64, rel string, no api.ArchiveReply) {
		asked = rel
		_, _ = io.WriteString(no.Stream(), "bytes")
	}})
	url := "/api/v1/projects/acme/abierto/file?path=grande.bin"
	code, obj, _, _ := f.get(url, "")
	if code != 422 || errCode(obj) != "too_large" || asked != "" || !strings.Contains(obj["error"].(map[string]any)["message"].(string), "format=raw") {
		t.Fatalf("en JSON: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get(url+"&format=raw", ""); code != 200 || obj != nil || asked != "grande.bin" {
		t.Fatalf("en bruto: %d %v %q", code, obj, asked)
	}
	size, asked = 70<<20, ""
	if code, obj, _, _ := f.get(url+"&format=raw", ""); code != 422 || errCode(obj) != "too_large" || asked != "" {
		t.Fatalf("de más de 64 MiB: %d %v", code, obj)
	}
}
