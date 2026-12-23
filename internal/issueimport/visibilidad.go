package issueimport

import "context"

type ghRepoVisibility struct {
	Private    *bool  `json:"private"`
	Visibility string `json:"visibility"`
}

// visibility solo dice público o interno cuando GitHub lo dice sin contradecirse.
func (r ghRepoVisibility) visibility() string {
	switch {
	case r.Visibility == "public" && r.Private != nil && !*r.Private:
		return "public"
	case r.Visibility == "internal":
		return "internal"
	}
	return "private"
}

// Visibility lee la visibilidad que tiene ahora el repositorio del cliente.
func (g *GitHub) Visibility(ctx context.Context) (string, error) {
	var r ghRepoVisibility
	if err := g.GetJSON(ctx, "", nil, &r); err != nil {
		return "private", err
	}
	return r.visibility(), nil
}
