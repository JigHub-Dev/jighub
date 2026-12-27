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
  const parts = header.split(",").map((p) => p.trim().split("="))
  const t = parts.find(([k]) => k === "t")?.[1]
  if (!t || !(Math.abs(Date.now() / 1000 - Number(t)) <= toleranceSeconds)) return false
  const mine = Buffer.from(crypto.createHmac("sha256", secret).update(t + ".").update(body).digest("hex"))
  return parts.some(([k, v = ""]) => {
    const sent = Buffer.from(v)
    return k === "v1" && sent.length === mine.length && crypto.timingSafeEqual(mine, sent)
  })
}`,
		"python": `import hashlib, hmac, time

def verify(secret: str, header: str, body: bytes, tolerance: int = 300) -> bool:
    parts = [p.strip().partition("=") for p in header.split(",")]
    t = next((v for k, _, v in parts if k == "t"), "")
    if not t.isdecimal() or abs(time.time() - int(t)) > tolerance:
        return False
    mine = hmac.new(secret.encode(), t.encode() + b"." + body, hashlib.sha256).hexdigest().encode()
    return any(k == "v1" and hmac.compare_digest(mine, v.encode()) for k, _, v in parts)`,
		// Los dos ejemplos son los de los README de cada SDK (sdk/*/README.md), con la dirección de esta instalación.
		"sdk_ts": `import { Client, JighubError } from "./sdk/typescript/src/index.ts"; // ` + textos.ProyectoAjustesAPIEjNode.T(ctx) + `

const client = new Client("` + base + `", { token: process.env.JIGHUB_TOKEN });

try {
  // ` + textos.ProyectoAjustesAPIEjUnaPagina.T(ctx) + `
  const page = await client.issues.list("acme", "web", { q: "is:open", limit: 20 });
  console.log(page.data.length, page.next_cursor);

  // ` + textos.ProyectoAjustesAPIEjTodas.T(ctx) + `
  for await (const issue of client.issues.listAll("acme", "web")) {
    console.log(issue.number, issue.title);
  }
} catch (error) {
  if (error instanceof JighubError) console.error(error.status, error.code, error.detail, error.requestId);
  else throw error;
}`,
		"sdk_py": `import os

from jighub import Client, JighubError

client = Client("` + base + `", os.environ.get("JIGHUB_TOKEN"))

try:
    # ` + textos.ProyectoAjustesAPIEjUnaPagina.T(ctx) + `
    page = client.issues.list("acme", "web", q="is:open", limit=20)
    print(len(page.data), page.next_cursor)

    # ` + textos.ProyectoAjustesAPIEjTodas.T(ctx) + `
    for issue in client.issues.list_all("acme", "web"):
        print(issue["number"], issue["title"])
except JighubError as error:
    print(error.status, error.code, error.message, error.request_id)`,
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
