package web

import (
	"context"
	"net/http"
	"sort"
	"strings"

	"jighub/internal/textos"
	"jighub/internal/web/vistas/vapi"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/webhooks"
)

func (s *Server) apiDocs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	spec := s.api.Build()
	vm := vapi.APIDocsVM{Page: vbase.Page{Title: textos.ProyectoAjustesAPITitulo.T(ctx), Active: "api", Crumbs: []vbase.Crumb{{Label: textos.ProyectoAjustesAPITitulo.T(ctx)}}}, Spec: spec, BaseURL: strings.TrimRight(s.cfg.BaseURL, "/"),
		Types: webhooks.Types, Samples: apiSamples(ctx, strings.TrimRight(s.cfg.BaseURL, "/"))}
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
	s.render(w, r, http.StatusOK, vapi.ApiDocsPage(vm))
}

func apiSamples(ctx context.Context, base string) map[string]string {
	return map[string]string{
		"curl": "curl -H \"Authorization: Bearer $JIGHUB_TOKEN\" \\\n  " + base + "/api/v1/projects/" + textos.ProyectoAjustesAPIEjOrg.T(ctx) + "/" + textos.ProyectoAjustesAPIEjProyecto.T(ctx) + "/changes?limit=5",
		"node": `import crypto from "node:crypto"

// ` + textos.ProyectoAjustesAPIEjCuerpo.T(ctx) + `
export function verify(secret, header, body, toleranceSeconds = 300) {
  const parts = Object.fromEntries(header.split(",").map((p) => p.trim().split("=")))
  if (Math.abs(Date.now() / 1000 - Number(parts.t)) > toleranceSeconds) return false
  const mine = crypto.createHmac("sha256", secret).update(parts.t + ".").update(body).digest("hex")
  const [a, b] = [Buffer.from(mine), Buffer.from(parts.v1 ?? "")]
  return a.length === b.length && crypto.timingSafeEqual(a, b)
}`,
		"python": `import hashlib, hmac, time

def verify(secret: str, header: str, body: bytes, tolerance: int = 300) -> bool:
    parts = dict(p.strip().split("=", 1) for p in header.split(","))
    if abs(time.time() - int(parts["t"])) > tolerance:
        return False
    mine = hmac.new(secret.encode(), parts["t"].encode() + b"." + body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(mine, parts.get("v1", ""))`,
		"go": `import "github.com/jighub-dev/jighub/sdk/go/jighub/webhooks"

err := webhooks.Verify(secret, r.Header.Get("Jighub-Signature"), body, time.Now(), 5*time.Minute)`,
		"badge": "[![" + textos.ProyectoAjustesAPIEjTronco.T(ctx) + "](" + base + "/" + textos.ProyectoAjustesAPIEjOrg.T(ctx) + "/" + textos.ProyectoAjustesAPIEjProyecto.T(ctx) + "/insignia/verde.svg)](" + base + "/" + textos.ProyectoAjustesAPIEjOrg.T(ctx) + "/" + textos.ProyectoAjustesAPIEjProyecto.T(ctx) + ")",
		"payload": `{
  "id": "0b5c0e2e-4a53-4c73-9f35-7d0f0c9d8a11",
  "type": "land.created",
  "created_at": "2026-12-21T18:04:11Z",
  "org": "acme",
  "project": { "slug": "api", "name": "API", "url": "` + base + `/acme/api" },
  "actor": "claude-ana",
  "data": { "tx": 412, "agent": "claude-ana", "motive": "` + textos.ProyectoAjustesAPIEjMotivo.T(ctx) + `", "task": "login", "url": "` + base + `/acme/api/cambio/412" }
}`,
	}
}
