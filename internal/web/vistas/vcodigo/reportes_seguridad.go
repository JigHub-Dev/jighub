package vcodigo

import (
	"strconv"

	"jighub/internal/idioma"
	"jighub/internal/secreports"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// secTxValue es el valor del campo del cambio que arregla el fallo.
func secTxValue(tx int64) string {
	if tx <= 0 {
		return ""
	}
	return "@" + strconv.FormatInt(tx, 10)
}

// secState es cómo se enseña cada estado.
func secState(state string) (kind, icon string, text idioma.Texto) {
	switch state {
	case secreports.Accepted:
		return "aviso", "triangle-alert", textos.CodigoAnalisisAceptado
	case secreports.Dismissed:
		return "neutro", "x", textos.CodigoAnalisisDescartado
	case secreports.Published:
		return "ok", "check", textos.CodigoAnalisisPublicado
	}
	return "peligro", "triangle-alert", textos.CodigoAnalisisSinRevisar
}

type SecListVM struct {
	vbase.Page
	Base       string
	Rows       []secreports.Report
	Maintainer bool
	CanReport  bool
}

type SecNewVM struct {
	vbase.Page
	Base  string
	Error string
	In    secreports.Input
}

type SecShowVM struct {
	vbase.Page
	Base       string
	Report     secreports.Report
	Messages   []secreports.Message
	Maintainer bool
}

// TxHref es el cambio que arregla el fallo, o vacío.
func (vm SecShowVM) TxHref() string {
	if vm.Report.Advisory.FixedTx == 0 {
		return ""
	}
	return vm.Proj.Base() + "/cambio/" + strconv.FormatInt(vm.Report.Advisory.FixedTx, 10)
}
