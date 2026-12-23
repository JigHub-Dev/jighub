package vcodigo

import (
	"jighub/internal/secreports"
	"jighub/internal/web/vistas/vbase"
	"strconv"
)

// secTxValue es el valor del campo del cambio que arregla el fallo.
func secTxValue(tx int64) string {
	if tx <= 0 {
		return ""
	}
	return "@" + strconv.FormatInt(tx, 10)
}

// secState es cómo se enseña cada estado.
func secState(state string) (kind, icon, text string) {
	switch state {
	case secreports.Accepted:
		return "aviso", "triangle-alert", "Aceptado"
	case secreports.Dismissed:
		return "neutro", "x", "Descartado"
	case secreports.Published:
		return "ok", "check", "Publicado"
	}
	return "peligro", "triangle-alert", "Sin revisar"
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
