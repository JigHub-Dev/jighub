package escritura

import (
	"slices"
	"strings"
	"testing"

	"jighub/internal/reglaclaves"
)

func TestProposalSecrets(t *testing.T) {
	const key = "AKIA" + "Q7RXM2PL9KD4WZTN"
	w := func(p, c string) Change { return Change{Path: p, Content: []byte(c)} }

	no := ProposalSecrets(reglaclaves.Rule{}, []Change{w("a.go", "x\nclave = "+key+"\n"), w("secrets.json", "{}"), {Path: "id_rsa", Delete: true}, w(".env", "A=1")}, "", nil)
	if no == nil || no.Code != "possible_secret" || !slices.Equal(no.Paths, []string{"a.go", "secrets.json"}) {
		t.Fatalf("archivos: %+v", no)
	}
	if !strings.Contains(no.Msg, "a.go, línea 2") || strings.Contains(no.Msg, key) {
		t.Fatalf("mensaje: %s", no.Msg)
	}
	if no := ProposalSecrets(reglaclaves.Rule{}, []Change{w("a.go", key)}, "", []string{"a.go"}); no != nil {
		t.Fatalf("confirmado: %+v", no)
	}

	patch := "--- a/a.go\n+++ b/a.go\n@@ -10,2 +10,4 @@\n uno\n+dos\n+clave = " + key + "\n tres\n"
	no = ProposalSecrets(reglaclaves.Rule{}, nil, patch, nil)
	if no == nil || !slices.Equal(no.Paths, []string{"a.go"}) || !strings.Contains(no.Msg, "a.go, línea 12") {
		t.Fatalf("parche: %+v", no)
	}
	// Lo que el parche quita o ya estaba no frena.
	gone := "--- a/a.go\n+++ b/a.go\n@@ -1,2 +1,2 @@\n " + key + "\n-" + key + "\n+limpio\n"
	if no := ProposalSecrets(reglaclaves.Rule{}, nil, gone, nil); no != nil {
		t.Fatalf("solo quita: %+v", no)
	}
}

// El freno reconoce lo mismo que la revisión de claves (internal/secretos).
func TestElFrenoReconoceLoQueElEscaner(t *testing.T) {
	token := "glp" + "at-" + "a1B2c3D4e5F6g7H8i9J0k1L2"
	if ProposalSecrets(reglaclaves.Rule{}, []Change{{Path: "a.go", Content: []byte("t = " + token)}}, "", nil) == nil {
		t.Error("un token de GitLab entró sin confirmar")
	}
	head := "-----BEGIN RSA " + "PRIVATE KEY-----"
	if no := ProposalSecrets(reglaclaves.Rule{}, []Change{{Path: "a.go", Content: []byte(`h := "` + head + `"`)}}, "", nil); no != nil {
		t.Errorf("la cabecera sola: %+v", no)
	}
	// La cabecera está en el contexto del parche y lo que se añade es el cuerpo.
	patch := "--- a/llave.yaml\n+++ b/llave.yaml\n@@ -1,3 +1,3 @@\n nombre: x\n " + head + "\n-viejo\n+" + strings.Repeat("Cd2/", 16) + "\n"
	no := ProposalSecrets(reglaclaves.Rule{}, nil, patch, nil)
	if no == nil || !strings.Contains(no.Msg, "llave.yaml, línea 2") {
		t.Errorf("cuerpo añadido: %+v", no)
	}
}

// Con una clave que el archivo ya traía, cambiar otra cosa no vuelve a preguntar; añadir otra, sí.
func TestLaClaveQueYaEstabaNoSeVuelveAPreguntar(t *testing.T) {
	// Inventada y partida para que no la confunda ningún detector: no vale para nada.
	key := func(c string) string { return "AKIA" + c + "Q7R2M9X4" }
	old := []byte("k = \"" + key("JHGFDSAQ") + "\"\n")
	rule := reglaclaves.Today().Since(func(string) []byte { return old })
	if where := KeyIn(rule, "a.go", append(old, "// otra línea\n"...)); where != "" {
		t.Errorf("la de antes: %q", where)
	}
	if where := KeyIn(rule, "a.go", append(old, "j = \""+key("MNBVCXZL")+"\"\n"...)); !strings.Contains(where, "línea 2") {
		t.Errorf("la nueva: %q", where)
	}
}
