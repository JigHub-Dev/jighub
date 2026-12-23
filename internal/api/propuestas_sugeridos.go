package api

import (
	"log/slog"
	"net/http"

	"jighub/internal/authz"
)

type suggestedReviewerJSON struct {
	User   string   `json:"user"` // persona u «org/equipo»
	Team   bool     `json:"team"`
	Paths  []string `json:"paths"`
	Status string   `json:"status,omitempty"` // autor | pedida | revisó | sin-cuenta; vacío: se le puede pedir
}

type suggestedAuthorJSON struct {
	User    string `json:"user"`
	Kind    string `json:"kind"`
	Via     string `json:"via,omitempty"` // el agente por el que responde, si las líneas las escribió él
	Path    string `json:"path"`          // donde más líneas tiene
	Percent int    `json:"percent"`
	Files   int    `json:"files"`
	Of      string `json:"of"` // cambia | rodea | entero
	Reason  string `json:"reason"`
}

type suggestedReviewersJSON struct {
	Suggested  []suggestedReviewerJSON `json:"suggested"`
	Codeowners bool                    `json:"has_codeowners"`
	Unread     string                  `json:"unread_reason,omitempty"`
	Unowned    int                     `json:"unowned_paths"`
	Partial    bool                    `json:"partial"`
	// Por autoría, después de los de CODEOWNERS y sin repetirlos: solo cuentas a las que se les puede pedir.
	Authors       []suggestedAuthorJSON `json:"by_authorship"`
	AuthorPartial bool                  `json:"authorship_partial"`
}

// propSuggestedReviewers es GET …/proposals/{number}/suggested-reviewers: a quién pedírsela según CODEOWNERS y la autoría. Lo ve
// quien puede pedir revisión.
func (a *API) propSuggestedReviewers(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, pr, good := a.reviewerProp(w, r, c, false)
	if !good {
		return
	}
	if !a.mayAskReview(r.Context(), c, p, pr) {
		a.deny(w, r, c, authz.ProjectLand, "proposal", r.PathValue("number"))
		return
	}
	s, err := a.prop.Props.SuggestedOwners(r.Context(), p, pr)
	if err != nil {
		a.failProp(w, err)
		return
	}
	out := suggestedReviewersJSON{Suggested: []suggestedReviewerJSON{}, Codeowners: s.HasFile, Unread: s.Unread, Unowned: s.Unowned, Partial: s.Partial}
	for _, o := range s.Owners {
		out.Suggested = append(out.Suggested, suggestedReviewerJSON{User: o.Owner, Team: o.Team, Paths: o.Paths, Status: o.Status})
	}
	out.Authors = []suggestedAuthorJSON{}
	found, err := a.prop.Props.SuggestedAuthors(r.Context(), p, pr, s)
	if err != nil { // los de CODEOWNERS se dan igual
		slog.WarnContext(r.Context(), "api: revisores por autoría", "proyecto", p.Slug, "propuesta", pr.Number, "error", err)
		found.Partial = true
	}
	out.AuthorPartial = found.Partial
	for _, x := range found.Authors {
		out.Authors = append(out.Authors, suggestedAuthorJSON{User: x.User, Kind: x.Kind, Via: x.Via, Path: x.Path, Percent: x.Percent, Files: x.Files, Of: x.Of, Reason: x.Why()})
	}
	ok(w, out)
}
