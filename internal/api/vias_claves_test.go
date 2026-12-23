package api_test

// Las vías de la API (y con ella las de MCP y jh) del censo de internal/escritura/vias_claves_test.go, con una clave de mentira.

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
)

// claveDeMentira tiene la forma de una clave y no lo es; se arma aquí para que no esté escrita en ningún archivo.
func claveDeMentira() string { return "AKIA" + strings.Repeat("Z", 16) }

func TestViaClaveEscribirPorLaAPI(t *testing.T) {
	f := setup(t)
	var sent []map[string]any
	f.a.SetTools(api.Tools{JD: commitJig(t, &sent)})
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectPropose)
	body := `{"base_tx":5,"motive":"una clave","files":[{"path":"conf.txt","content":"` + claveDeMentira() + `"}]}`
	if code, o, _ := f.send("POST", commitsURL, tok, body); code != http.StatusUnprocessableEntity || errCode(o) != "possible_secret" {
		t.Fatalf("sin confirmar: %d %v", code, o)
	}
	if len(sent) != 0 {
		t.Fatalf("la clave llegó a jig: %v", sent)
	}
}

func TestViaClaveRestaurarPorLaAPI(t *testing.T) {
	f := setup(t)
	var sent []map[string]any
	f.a.SetTools(api.Tools{JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "ping":
			return map[string]any{"capabilities": []string{jigd.CapLandFilesBase}}, ""
		case "log":
			return map[string]any{"tip": 5}, ""
		case "cat":
			text := "limpio\n"
			if args["tx"] == float64(3) {
				text = claveDeMentira() + "\n"
			}
			return map[string]any{"tx": args["tx"], "path": "README.md", "kind": "file", "mode": "100644", "size": len(text),
				"eof": true, "encoding": "utf8", "content": text}, ""
		case "tree":
			if args["path"] == nil || args["path"] == "" {
				return map[string]any{"entries": []any{map[string]any{"name": "README.md", "path": "README.md", "kind": "file",
					"size": 7, "mode": "100644", "hash": "abc", "last_tx": 4}}}, ""
			}
			return nil, "NotFound"
		case "land":
			sent = append(sent, args)
			return map[string]any{"landed": true, "tx": 6}, ""
		}
		return nil, "InvalidArgument"
	})})
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectPropose)
	code, o, _ := f.send("POST", "/api/v1/projects/acme/cerrado/restore", tok, `{"path":"README.md","tx":3}`)
	if code != http.StatusUnprocessableEntity || errCode(o) != "possible_secret" {
		t.Fatalf("sin confirmar: %d %v", code, o)
	}
	if len(sent) != 0 {
		t.Fatalf("la clave llegó a jig: %v", sent)
	}
}

// llaveDeMentira es un archivo con un bloque de clave privada de mentira, armado aquí por trozos.
func llaveDeMentira(body string) string {
	return "nombre: x\n-----BEGIN RSA " + "PRIVATE KEY-----\n" + body + "\n-----END RSA " + "PRIVATE KEY-----\n"
}

type llaveJig struct{ *apiJig }

func (llaveJig) ReadFile(_ context.Context, _ string, _ uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	if path == "llave.yaml" {
		return []byte(llaveDeMentira(strings.Repeat("Ab1+", 16))), jigd.CatInfo{}, nil
	}
	return nil, jigd.CatInfo{}, &jigd.Error{Op: "cat", Code: "NotFound", Message: "no existe"}
}

// Un parche que cambia el cuerpo de una clave deja la cabecera en el contexto: solo se ve con el archivo de antes.
func TestViaClaveParcheCambiaElCuerpo(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, llaveJig{&apiJig{}}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose)
	const base = "/api/v1/projects/acme/abierto/proposals"
	patch := `--- a/llave.yaml\n+++ b/llave.yaml\n@@ -1,4 +1,4 @@\n nombre: x\n -----BEGIN RSA ` + `PRIVATE KEY-----\n-` +
		strings.Repeat("Ab1+", 16) + `\n+` + strings.Repeat("Cd2/", 16) + `\n -----END RSA ` + `PRIVATE KEY-----\n`
	body := `{"title":"x","base_tx":1,"patch":"` + patch + `"`
	if code, o, _ := f.send("POST", base, tok, body+`}`); code != http.StatusUnprocessableEntity || errCode(o) != "possible_secret" {
		t.Fatalf("sin confirmar: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base, tok, body+`,"allow_secrets":["llave.yaml"]}`); code != http.StatusCreated {
		t.Fatalf("confirmado: %d %v", code, o)
	}
}
