package tope

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Las rutas del motor que publica el Caddyfile de ejemplo son las mismas en la guía y en el Ingress de Helm: si se separan, una
// orden de jig funciona en unas instalaciones y en otras no.
func TestLasRutasDelMotorSonLasMismasEnTodosLosProxys(t *testing.T) {
	read := func(path string) string {
		b, err := os.ReadFile("../../" + path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	route := regexp.MustCompile(`/v1/([a-z_-]+)`)
	caddy := func(text string) []string {
		var out []string
		for _, line := range strings.Split(text, "\n") {
			if f := strings.Fields(line); len(f) < 2 || f[0] != "path" {
				continue
			}
			for _, m := range route.FindAllStringSubmatch(line, -1) {
				out = append(out, m[1])
			}
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	example := caddy(read("deploy/Caddyfile.ejemplo"))
	if guide := caddy(read("docs/DESPLIEGUE.md")); !slices.Equal(guide, example) {
		t.Errorf("la guía publica %v y el ejemplo %v", guide, example)
	}
	list := regexp.MustCompile(`range list ("health"[^}]*)}}`).FindStringSubmatch(read("deploy/helm/jighub/templates/jighub.yaml"))
	if list == nil {
		t.Fatal("no encuentro la lista del Ingress")
	}
	helm := strings.Fields(strings.ReplaceAll(list[1], `"`, " "))
	// Las de `jig verify`: leer, leer y pedir. Las de administrar la verificación no se publican.
	for _, op := range []string{"verify_status", "runs", "verify_now"} {
		if !slices.Contains(example, op) || !slices.Contains(helm, op) {
			t.Errorf("falta %s", op)
		}
	}
	for _, op := range []string{"verify_cancel", "verify_dismiss", "verify_accept_rules", "verify_forget"} {
		if slices.Contains(example, op) || slices.Contains(helm, op) {
			t.Errorf("sobra %s", op)
		}
	}
	for _, op := range helm {
		if !slices.Contains(example, op) {
			t.Errorf("Helm publica %s y el ejemplo no", op)
		}
	}
	for _, op := range example {
		if !slices.Contains(helm, op) && op != "presence" { // esa va aparte, solo con jighubd
			t.Errorf("el ejemplo publica %s y Helm no", op)
		}
	}
}
