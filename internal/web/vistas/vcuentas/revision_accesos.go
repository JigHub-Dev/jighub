package vcuentas

import (
	"jighub/internal/accounts"
	"jighub/internal/web/vistas/vbase"
)

// AccessReviewVM es la página de revisión. Selected son los elegidos, a falta de confirmar; Results, lo que pasó.
type AccessReviewVM struct {
	vbase.OrgVM
	Review   accounts.AccessReview
	Selected []accounts.ReviewItem
	Results  []accounts.ReviewResult
}

func reviewLastUse(it accounts.ReviewItem) string {
	if it.LastUsed == nil {
		return "Sin uso anotado"
	}
	return it.LastUsed.UTC().Format(accounts.AccessDateLayout)
}

func reviewGiven(it accounts.ReviewItem) string {
	if it.Since == nil {
		return ""
	}
	return it.Since.UTC().Format(accounts.AccessDateLayout)
}

func reviewWhat(it accounts.ReviewItem) string {
	if l, ok := credentialLabels[it.Kind]; ok {
		return l
	}
	if it.Agent {
		return "Agente, " + it.Role
	}
	return "Persona, " + it.Role
}

func reviewName(it accounts.ReviewItem) string {
	if _, credential := credentialLabels[it.Kind]; !credential {
		return "@" + it.Account
	}
	if it.Account != "" {
		return it.Name + " (@" + it.Account + ")"
	}
	return it.Name
}
