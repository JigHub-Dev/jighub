package web

import (
	"context"
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"jighub/internal/webhooks"
)

// Los ejemplos de la referencia se copian tal cual en quien recibe: con una firma mal formada dicen que no, sin lanzar, y
// recién rotado el secreto (dos v1) aceptan la del nuevo.
func TestEjemplosDeFirmaDeLaReferencia(t *testing.T) {
	samples := apiSamples(context.Background(), "https://hub.example.com")
	body := `{"a":1}`
	now := time.Now()
	good := webhooks.Sign("nuevo", now, []byte(body))
	_, v1, _ := strings.Cut(webhooks.Sign("anterior", now, []byte(body)), ",")
	stamp, _, _ := strings.Cut(good, ",")
	headers := []string{good, good + "," + v1,
		"", "basura", "v1=abc", "t=x,v1=abc", stamp, stamp + ",v1=ñ", "t=1," + v1}
	want := []bool{true, true, false, false, false, false, false, false, false}
	in, _ := json.Marshal(map[string]any{"headers": headers, "body": body})

	for _, x := range []struct {
		cmd  string
		args []string
	}{
		{"python3", []string{"-c", samples["python"] + `

import json, sys
x = json.loads(sys.argv[1])
print(json.dumps([verify("nuevo", h, x["body"].encode()) for h in x["headers"]]))
`, string(in)}},
		{"node", []string{"--input-type=module", "-e", samples["node"] + `

const x = JSON.parse(process.argv[1])
console.log(JSON.stringify(x.headers.map((h) => verify("nuevo", h, x.body))))
`, string(in)}},
	} {
		t.Run(x.cmd, func(t *testing.T) {
			if _, err := exec.LookPath(x.cmd); err != nil {
				t.Skip(err)
			}
			out, err := exec.Command(x.cmd, x.args...).CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			var got []bool
			if err := json.Unmarshal(out, &got); err != nil || !slices.Equal(got, want) {
				t.Errorf("%s (esperado %v)", out, want)
			}
		})
	}
}
