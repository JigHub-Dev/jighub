package api_test

import "testing"

// Las listas dicen cuáles esperan para unirse solas, sin decir quién lo pidió.

func TestUnirCuandoPaseAPIEnLasListas(t *testing.T) {
	a := newAutoAPI(t)
	row := func(path, token string) map[string]any {
		t.Helper()
		code, o, _ := a.send("GET", path, token, "")
		rows, _ := o["data"].([]any)
		if code != 200 || len(rows) != 1 {
			t.Fatalf("%s: %d %v", path, code, o)
		}
		return rows[0].(map[string]any)
	}
	const global = "/api/v1/proposals?ver=todas"
	for _, path := range []string{autoBase, global} {
		if got := row(path, a.landTok)["auto_merge_pending"]; got != nil {
			t.Fatalf("%s sin pedir: %v", path, got)
		}
	}
	a.mustAsk()
	for _, path := range []string{autoBase, global} {
		for _, token := range []string{a.landTok, a.betoTok, ""} {
			r := row(path, token)
			if r["auto_merge_pending"] != true {
				t.Fatalf("%s no la marca: %v", path, r)
			}
			if r["auto_merge"] != nil {
				t.Fatalf("%s: la lista no dice quién lo pidió: %v", path, r)
			}
		}
	}
	if code, o, _ := a.send("GET", autoBase+"/1", a.landTok, ""); code != 200 || o["auto_merge_pending"] != true || o["auto_merge"] == nil {
		t.Fatalf("detalle: %d %v", code, o)
	}
	a.green()
	a.run()
	code, o, _ := a.send("GET", autoBase+"?state=all", a.landTok, "")
	rows, _ := o["data"].([]any)
	if code != 200 || len(rows) != 1 || rows[0].(map[string]any)["auto_merge_pending"] != nil {
		t.Fatalf("ya unida sigue marcada: %d %v", code, o)
	}
}
