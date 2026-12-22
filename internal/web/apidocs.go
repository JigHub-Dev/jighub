package web

import (
	"context"
	"html"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/a-h/templ"

	"jighub/internal/api"
	"jighub/internal/webhooks"
)

// APIDocsVM es la página de referencia de la API (/api/). Sale de la misma especificación que /api/v1/openapi.json.
type APIDocsVM struct {
	Page
	Spec    api.Spec
	BaseURL string
	Types   []webhooks.Type
	Schemas []*api.Schema
	Samples map[string]string
	Retries []string
}

func (s *Server) apiDocs(w http.ResponseWriter, r *http.Request) {
	spec := s.api.Build()
	vm := APIDocsVM{Page: Page{Title: "Referencia de la API", Active: "api", Crumbs: []Crumb{{Label: "Referencia de la API"}}}, Spec: spec, BaseURL: strings.TrimRight(s.cfg.BaseURL, "/"),
		Types: webhooks.Types, Samples: apiSamples(strings.TrimRight(s.cfg.BaseURL, "/"))}
	if u, ok := s.currentUser(r); ok {
		vm.User = &u
	}
	names := make([]string, 0, len(spec.Components))
	for n := range spec.Components {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		sc := spec.Components[n]
		if sc.Name == "ErrorBody" || sc.Name == "Error" || sc.Kind != "object" {
			continue
		}
		vm.Schemas = append(vm.Schemas, sc)
	}
	for i := 0; i < webhooks.MaxAttempts-1; i++ {
		vm.Retries = append(vm.Retries, webhooks.Backoff(i+1).String())
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	s.render(w, r, http.StatusOK, apiDocsPage(vm))
}

// refInline pinta un texto de la especificación: `código` entre comillas inversas y **negrita**, escapados.
func refInline(s string) templ.Component {
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		var b strings.Builder
		for i, part := range strings.Split(s, "`") {
			if i%2 == 1 {
				b.WriteString("<code>" + html.EscapeString(part) + "</code>")
				continue
			}
			for j, seg := range strings.Split(part, "**") {
				if j%2 == 1 {
					b.WriteString("<b>" + html.EscapeString(seg) + "</b>")
				} else {
					b.WriteString(html.EscapeString(seg))
				}
			}
		}
		_, err := io.WriteString(w, b.String())
		return err
	})
}

// refType es el tipo de un campo para la tabla de la referencia.
func refType(sc *api.Schema) string {
	if sc == nil {
		return ""
	}
	t := ""
	switch {
	case sc.Name != "":
		t = sc.Name
	case sc.Kind == "array":
		t = "array<" + refType(sc.Elem) + ">"
	case sc.Kind == "object" && sc.Map:
		t = "map<" + refType(sc.Elem) + ">"
	case sc.Kind == "object":
		t = "object"
	case sc.Format == "date-time":
		t = "fecha ISO 8601"
	case sc.Kind == "any":
		t = "cualquiera"
	default:
		t = sc.Kind
	}
	if sc.Nullable {
		t += " | null"
	}
	return t
}

// refFields son las filas de primer nivel de un esquema (el elemento si es una lista).
func refFields(sc *api.Schema) []api.Field {
	for sc != nil && sc.Kind == "array" {
		sc = sc.Elem
	}
	if sc == nil || sc.Kind != "object" || sc.Map {
		return nil
	}
	return sc.Fields
}

// refRef devuelve el esquema con nombre al que apunta un campo (para enlazarlo), o "".
func refRef(sc *api.Schema) string {
	for sc != nil && (sc.Kind == "array" || sc.Map) && sc.Elem != nil {
		sc = sc.Elem
	}
	if sc != nil && sc.Name != "" {
		return sc.Name
	}
	return ""
}

func refMethodKind(m string) string {
	switch m {
	case "GET":
		return "info"
	case "POST":
		return "accion"
	case "DELETE":
		return "peligro"
	}
	return "aviso"
}

func refAnchor(id string) string { return "op-" + id }

func apiSamples(base string) map[string]string {
	return map[string]string{
		"curl": "curl -H \"Authorization: Bearer $JIGHUB_TOKEN\" \\\n  " + base + "/api/v1/projects/mi-org/mi-proyecto/changes?limit=5",
		"node": `import crypto from "node:crypto"

// body: el cuerpo tal como llegó (Buffer, sin parsear). header: Jighub-Signature.
export function verify(secret, header, body, toleranceSeconds = 300) {
  const parts = Object.fromEntries(header.split(",").map((p) => p.trim().split("=")))
  if (Math.abs(Date.now() / 1000 - Number(parts.t)) > toleranceSeconds) return false
  const mine = crypto.createHmac("sha256", secret).update(parts.t + ".").update(body).digest("hex")
  return crypto.timingSafeEqual(Buffer.from(mine), Buffer.from(parts.v1 ?? ""))
}`,
		"python": `import hashlib, hmac, time

def verify(secret: str, header: str, body: bytes, tolerance: int = 300) -> bool:
    parts = dict(p.strip().split("=", 1) for p in header.split(","))
    if abs(time.time() - int(parts["t"])) > tolerance:
        return False
    mine = hmac.new(secret.encode(), parts["t"].encode() + b"." + body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(mine, parts.get("v1", ""))`,
		"go": `import "github.com/commonriskpro/jighub-go/jighub/webhooks"

err := webhooks.Verify(secret, r.Header.Get("Jighub-Signature"), body, time.Now(), 5*time.Minute)`,
		"badge": "[![tronco](" + base + "/mi-org/mi-proyecto/insignia/verde.svg)](" + base + "/mi-org/mi-proyecto)",
		"payload": `{
  "id": "0b5c0e2e-4a53-4c73-9f35-7d0f0c9d8a11",
  "type": "land.created",
  "created_at": "2026-12-21T18:04:11Z",
  "org": "acme",
  "project": { "slug": "api", "name": "API", "url": "` + base + `/acme/api" },
  "actor": "claude-ana",
  "data": { "tx": 412, "agent": "claude-ana", "motive": "arregla el login", "task": "login", "url": "` + base + `/acme/api/cambio/412" }
}`,
	}
}
