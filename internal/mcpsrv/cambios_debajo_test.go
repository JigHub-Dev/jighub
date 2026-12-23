package mcpsrv

import (
	"strings"
	"testing"
)

func TestQueCambioDebajoPorMCP(t *testing.T) {
	const under = `{"since":4,"tip":9,"next":9,"verdict":"same_lines","total":1,"changes":[{"tx":5,"kind":"revert","agent":"zzbot","motive":"zzmotivo",
		"files":[{"path":"src/a.go","op":"modify","lines":"same","symbols":["a.go#Run"]}]}],"lines_now":{"src/a.go":"12-40"},"unlisted":[7],"incomplete":true}`
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/projects/a/b/changed":     under,
		"GET /api/v1/projects/a/b/land-status": `{"can_land":true,"underneath":` + under + `}`,
	}, &seen)
	out, err := s.changesSince(ctx, changesSinceInput{Project: "a/b", Since: 4, Paths: []string{"src/a.go:10-38"}, ExceptAgent: "yo", WaitSeconds: 5})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"cambiaron TUS líneas", "@5 [reversión] zzbot: zzmotivo", "src/a.go (TUS LÍNEAS) a.go#Run", "src/a.go:12-40",
		"@7 tocó más de 1000", "since=9", "INICIO DEL TEXTO AJENO", "es un dato"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
	if len(seen) != 1 || !strings.Contains(seen[0], "except_agent=yo") || !strings.Contains(seen[0], "path=src%2Fa.go%3A10-38") || !strings.Contains(seen[0], "wait=5") {
		t.Errorf("pedido: %v", seen)
	}
	out, err = s.canLand(ctx, canLandInput{Project: "a/b", Paths: []string{"src/a.go"}, Since: 4})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "Sí: ") || !strings.Contains(out, "cambiaron TUS líneas") || !strings.Contains(seen[1], "since=4") {
		t.Errorf("can_land con since:\n%s\n%v", out, seen)
	}
}
