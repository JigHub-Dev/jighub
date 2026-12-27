package vcuentas

import (
	"context"

	"jighub/internal/accounts"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// AccessReviewVM es la página de revisión. Selected son los elegidos, a falta de confirmar; Results, lo que pasó.
type AccessReviewVM struct {
	vbase.OrgVM
	Review   accounts.AccessReview
	Selected []accounts.ReviewItem
	Results  []accounts.ReviewResult
}

func reviewLastUse(ctx context.Context, it accounts.ReviewItem) string {
	if it.LastUsed == nil {
		return textos.CuentasEmpresaSinUsoAnotado.T(ctx)
	}
	return it.LastUsed.UTC().Format(accounts.AccessDateLayout)
}

func reviewGiven(it accounts.ReviewItem) string {
	if it.Since == nil {
		return ""
	}
	return it.Since.UTC().Format(accounts.AccessDateLayout)
}

func reviewWhat(ctx context.Context, it accounts.ReviewItem) string {
	if l, ok := credentialLabels[it.Kind]; ok {
		return l.T(ctx)
	}
	if it.Agent {
		return textos.CuentasEmpresaRevisionAgente.T(ctx, it.RoleIn(ctx))
	}
	return textos.CuentasEmpresaRevisionPersona.T(ctx, it.RoleIn(ctx))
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
