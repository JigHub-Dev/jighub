package api

// GET …/credits: el archivo Markdown de créditos (community/creditos.go).

import (
	"log/slog"
	"mime"
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/community"
)

func (a *API) registerCreditsFile() {
	a.handle("GET "+projectGroup+"/credits", a.any(a.creditsFile))
}

func init() {
	docs["GET "+projectGroup+"/credits"] = opDoc{Tag: tCommunity, Summary: "Créditos del proyecto en Markdown", Public: true, Perm: authz.ProjectRead, Download: "text/markdown",
		Desc: "Quién contribuye desde siempre, personas y agentes, con la ayuda reconocida a mano, y a quién se nombró en los avisos de seguridad publicados. Por orden alfabético y sin cifras. Lo oculto, bloqueado o privado no sale."}
}

func (a *API) creditsFile(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	com, good := a.community(w)
	if !good {
		return
	}
	md, err := com.CreditsMarkdown(r.Context(), c.actor, p, org.Slug+"/"+p.Slug)
	if err != nil {
		slog.ErrorContext(r.Context(), "api: créditos", "proyecto", p.ID, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron armar los créditos.")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/markdown; charset=utf-8")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": community.CreditsFileName(p.Slug)}))
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(md))
}
