package api_test

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
)

// Lo que devuelve una reversión es de quien lo había escrito, en la API, en MCP y en jh, también en un tronco de versión, que
// numera sus @N desde 1. Es lo que sale sin pedir nada.
func TestLaAutoriaDeLoRevertidoEsDeQuienLoHabiaEscrito(t *testing.T) {
	f := setup(t)
	jd := jigdtest.Start(t)
	jd.Create("abierto", map[string]string{"README.md": "# demo\n"})
	file := func(iva string) map[string]string { return map[string]string{"a.go": "uno\niva = " + iva + "\ntres\n"} }
	revert := func(trunk string, tx uint64) uint64 {
		t.Helper()
		args := map[string]any{"project": "abierto", "tx": tx, "motive": "mejor no", "agent": "leo"}
		if trunk != "" {
			args["trunk"] = trunk
		}
		var out struct{ Tx uint64 }
		if err := json.Unmarshal(jd.Call("revert", args), &out); err != nil || out.Tx == 0 {
			t.Fatalf("revertir @%d: %v", tx, err)
		}
		return out.Tx
	}
	wrote := jd.Land("abierto", "", "pone el iva", file("19"))
	broke := jd.Land("abierto", "", "baja el iva", file("5"))
	back := revert("", broke)
	jd.Call("trunk_create", map[string]any{"project": "abierto", "name": "v1", "purpose": "prueba"})
	raised := jd.Land("abierto", "v1", "sube el iva", file("21"))
	backV1 := revert("v1", raised)
	f.a.SetTools(api.Tools{JD: jigd.New(jd.Socket)})

	const blame = "/api/v1/projects/acme/abierto/blame?path=a.go"
	line2 := func(query string) map[string]any {
		t.Helper()
		code, obj, _, _ := f.get(blame+query, "")
		if code != 200 {
			t.Fatalf("blame%s: %d %v", query, code, obj)
		}
		for _, r := range obj["ranges"].([]any) {
			if r := r.(map[string]any); r["from"].(float64) <= 2 && r["to"].(float64) >= 2 {
				return r
			}
		}
		t.Fatalf("sin la línea 2: %v", obj)
		return nil
	}
	n := func(tx uint64) any { return float64(tx) }
	if r := line2(""); r["tx"] != n(wrote) || r["restored_in"] != n(back) || r["reverted_change"] != n(broke) || r["motive"] != "pone el iva" || r["moved_in"] != nil {
		t.Errorf("principal: %v", r)
	}
	if r := line2("&trunk=v1"); r["tx"] != n(1) || r["restored_in"] != n(backV1) || r["reverted_change"] != n(raised) {
		t.Errorf("tronco de versión: %v", r)
	}

	token := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead)
	want := "volvió con la reversión @" + strconv.FormatUint(back, 10) + " (deshizo @" + strconv.FormatUint(broke, 10) + ")"
	out, failed := f.mcpReal(t, token)("line_authors", map[string]any{"project": "acme/abierto", "path": "a.go"})
	if failed || !strings.Contains(out, "pone el iva") || !strings.Contains(out, want) {
		t.Errorf("MCP: %v %s", failed, out)
	}
	code, out := jhDe(t, f.servidor(t), token)("autoria", "acme/abierto", "a.go")
	if code != 0 || !strings.Contains(out, "pone el iva") || !strings.Contains(out, want) {
		t.Errorf("jh: %d %s", code, out)
	}
}
