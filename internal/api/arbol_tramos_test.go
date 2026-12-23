package api_test

import (
	"encoding/json"
	"testing"

	"jighub/internal/api"
)

// Una carpeta grande se pide por tramos: limit y after llegan a jig, y la respuesta dice cuántas hay y por dónde seguir.
func TestArbolPorTramos(t *testing.T) {
	f := setup(t)
	var limit, after any
	jd := fakeJigd(t, func(op string, args map[string]any) (any, string) {
		if op != "tree" {
			return nil, "InvalidArgument"
		}
		limit, after = args["limit"], args["after"]
		return json.RawMessage(`{"project":"abierto","tx":4,"path":"","total":900,"next":"b.go","entries":[{"name":"b.go","path":"b.go","kind":"file","size":1,"last_tx":4}]}`), ""
	})
	f.a.SetTools(api.Tools{JD: jd})
	base := "/api/v1/projects/acme/abierto"
	code, obj, _, _ := f.get(base+"/tree?limit=1&after=a.go", "")
	if code != 200 || obj["total"] != float64(900) || obj["next"] != "b.go" || limit != float64(1) || after != "a.go" {
		t.Fatalf("tramo: %d %v, a jig: %v %v", code, obj, limit, after)
	}
	for _, q := range []string{"?limit=0", "?limit=10001", "?limit=x", "?after=a/b"} {
		if code, obj, _, _ := f.get(base+"/tree"+q, ""); code != 400 || errCode(obj) != "invalid_request" {
			t.Fatalf("%s: %d %v", q, code, obj)
		}
	}
}
