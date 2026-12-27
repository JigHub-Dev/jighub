package terminal

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// Lo que jig dice con una frase va también en un campo, y jh decide por el campo: las frases pueden cambiar de idioma. La 313
// daba solo la frase en lo de aquí abajo (motivo313, sinProyecto313 y puntaDelInforme); se borra al dejar de entenderse con ella.

const (
	jigSinSesion    = "not_signed_in"
	jigSinLeer      = "rehearsal_unread"
	jigNoSabe       = "unknown_command"
	jigNoEsEspejo   = "not_a_mirror"
	jigPuntaTapada  = "tip_blocked"
	jigFueraAlcance = "scope"
)

// motivoDeJig es el motivo con que jig dijo que no; vacío si el error no es suyo o no lo trae.
func motivoDeJig(err error) string {
	var e *errorDeJig
	if errors.As(err, &e) {
		return e.motivo
	}
	return ""
}

// sinProyecto dice si jig contestó que el proyecto no está o que la sesión, que vale, no llega a él. Con la cuenta recién hecha y
// ningún rol, jigd dice que al token le falta all:read: tampoco es que falte entrar.
func sinProyecto(err error) bool {
	var e *errorDeJig
	return errors.As(err, &e) &&
		(e.codigo == "NotFound" || e.motivo == jigFueraAlcance || e.causa == jigFueraAlcance || e.causa == "" && sinProyecto313.MatchString(e.msg))
}

var sinProyecto313 = regexp.MustCompile(`no existe el proyecto |el proyecto \S+ no existe|no tiene el alcance all:read`)

func motivo313(msg string) string {
	for _, x := range [][2]string{
		{"no ha entrado en", jigSinSesion},
		{"haber leído el ensayo", jigSinLeer},
		{"comando desconocido", jigNoSabe},
		{"no es un espejo", jigNoEsEspejo},
	} {
		if strings.Contains(msg, x[0]) {
			return x[1]
		}
	}
	return ""
}

// rutaDeLaPunta es un archivo de la versión actual que no puede salir tal cual, como lo da el ensayo de «jig push».
type rutaDeLaPunta struct {
	Path  string `json:"path"`
	Fate  string `json:"fate"`
	Class string `json:"class"`
}

func (r rutaDeLaPunta) texto() string {
	que := map[string]string{"replaced": "reemplazo", "omitted": "omisión", "link": "enlace simbólico", "unclassified": "sin clasificar"}[r.Fate]
	if que == "" {
		que = r.Fate
	}
	if r.Class != "" && r.Fate == "omitted" {
		que += " (" + r.Class + ")"
	}
	return que + ": " + r.Path
}

// loQueNoSale son las líneas que dicen qué archivos de la versión actual no pueden salir; informe es lo que escribió el ensayo.
func loQueNoSale(err error, informe string) []string {
	var e *errorDeJig
	if !errors.As(err, &e) || e.punta == nil {
		return puntaDelInforme(informe)
	}
	if len(e.punta) == 0 {
		return nil
	}
	out := []string{"No puede salir:"}
	for _, r := range e.punta[:min(len(e.punta), 20)] {
		out = append(out, "  "+r.texto())
	}
	return out
}

// versionDicha es el @N que un programa de jig da con «--version --json»; nil si no lo da así.
func versionDicha(out string) []uint64 {
	var x struct {
		TrunkTx   *uint64 `json:"trunk_tx"`
		BuiltFrom *uint64 `json:"built_from"` // la 313
	}
	if json.Unmarshal([]byte(out), &x) != nil {
		return nil
	}
	if x.TrunkTx == nil {
		x.TrunkTx = x.BuiltFrom
	}
	if x.TrunkTx == nil {
		return nil
	}
	return []uint64{*x.TrunkTx, 0}
}

// versionEnMarcha es la del jigd que está en marcha según «jig --version --json»; nil si no hay ninguno o no la dice.
func versionEnMarcha(out string) []uint64 {
	var x struct {
		Server struct {
			BuiltFrom string `json:"built_from"`
		} `json:"server"`
	}
	if json.Unmarshal([]byte(out), &x) != nil {
		return nil
	}
	return numerosDeJig(strings.TrimPrefix(x.Server.BuiltFrom, "@"), "")
}
