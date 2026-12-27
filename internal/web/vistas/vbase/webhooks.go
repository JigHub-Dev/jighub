package vbase

import (
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

func HookURLHint(private bool) string {
	if private {
		return textos.OrgAHookPrivate.En(idioma.ES)
	}
	return textos.OrgAHookPublic.En(idioma.ES)
}
