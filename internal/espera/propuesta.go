package espera

// Lo que comparten «jh esperar propuesta» y wait_for con for=proposal para no esperar para siempre: cuándo una propuesta ya no
// puede quedar lista sola, y las dos esperas sueltas, de aquello de lo que depende y de la aprobación de sus pruebas.

import (
	"slices"
	"strconv"
	"strings"
)

// Por qué terminó (o sigue) la espera de una propuesta: es «wait.reason» en el --json de «jh esperar propuesta».
const (
	MotivoPendiente         = "pending"
	MotivoLista             = "ready"
	MotivoUnida             = "merged"
	MotivoCerrada           = "closed"
	MotivoVersionNueva      = "new_version"
	MotivoPidenCambios      = "changes_requested"
	MotivoFalla             = "checks_failed"
	MotivoBloqueada         = "blocked"
	MotivoChoca             = "conflict"
	MotivoDependenciaRota   = "dependency_broken"
	MotivoBorrador          = "draft"
	MotivoCadena            = "chain_update_failed"
	MotivoPruebasSinAprobar = "tests_need_approval"
	MotivoPruebasLibres     = "tests_approved"
	MotivoDependencias      = "dependencies_met"
	MotivoNovedades         = "news"
)

// Bloqueo da el motivo de los puntos «blocked» de la lista de lo que falta, por sus claves.
func Bloqueo(claves []string) string {
	switch {
	case slices.Contains(claves, "depends"), slices.Contains(claves, "chain"):
		return MotivoDependenciaRota
	case slices.Contains(claves, "applies"):
		return MotivoChoca
	}
	return MotivoBloqueada
}

// Abierta es lo que se mira de una propuesta abierta para saber si todavía puede quedar lista sin que se toque.
type Abierta struct {
	Borrador      bool
	SinAprobar    bool     // sus pruebas esperan que una persona apruebe correrlas
	CadenaFallida bool     // no se pudo poner al día sola con la de debajo
	Pendientes    []string // nombres de las comprobaciones sin acabar
	Faltan        int      // puntos sin cumplir que impiden unirla
}

// SinAvance dice por qué esperar ya no sirve; motivo vacío si todavía puede avanzar sola o con lo que hagan otros.
func SinAvance(a Abierta) (motivo, frase string) {
	switch {
	case a.Borrador:
		return MotivoBorrador, "es un borrador: no entra hasta que se marque «Lista para revisión»." // idioma: no (solo MCP y jh)
	case a.CadenaFallida:
		return MotivoCadena, "no se pudo poner al día sola con la de debajo: hay que ponerla al día a mano." // idioma: no (solo MCP y jh)
	case a.SinAprobar && a.Faltan == 0 && len(a.Pendientes) > 0 && !slices.ContainsFunc(a.Pendientes, func(n string) bool { return n != "verde" }):
		return MotivoPruebasSinAprobar, "sus pruebas no arrancan solas: una persona tiene que aprobar correrlas. Esa aprobación se espera aparte." // idioma: no (solo MCP y jh)
	}
	return "", ""
}

// Dependencia es lo que se mira de cada entrada de «depends_on» (GET …/proposals/{n}/dependencies).
type Dependencia struct {
	Number int    `json:"number"`
	State  string `json:"state"`
}

// Dependencias se cumple cuando entró todo aquello de lo que depende una propuesta; es imposible si algo se cerró sin entrar o
// se revirtió.
func Dependencias(lista []Dependencia) (Resultado, string) {
	var faltan []string
	for _, d := range lista {
		n := "#" + strconv.Itoa(d.Number)
		switch d.State {
		case "merged":
		case "closed":
			return Resultado{Imposible: n + ", de la que depende, se cerró sin entrar: hay que reabrirla o quitar la dependencia."}, MotivoDependenciaRota // idioma: no (solo MCP y jh)
		case "reverted":
			return Resultado{Imposible: n + ", de la que depende, se revirtió: hay que volver a meterla o quitar la dependencia."}, MotivoDependenciaRota // idioma: no (solo MCP y jh)
		default:
			faltan = append(faltan, n)
		}
	}
	switch {
	case len(faltan) > 0:
		return Resultado{Falta: "que entre " + strings.Join(faltan, ", ")}, MotivoPendiente // idioma: no (solo MCP y jh)
	case len(lista) == 0:
		return Resultado{Hecho: "no depende de ninguna propuesta."}, MotivoDependencias // idioma: no (solo MCP y jh)
	}
	return Resultado{Hecho: "ya entró aquello de lo que depende."}, MotivoDependencias // idioma: no (solo MCP y jh)
}

// Pruebas se cumple cuando las pruebas de una propuesta abierta ya no esperan la aprobación de una persona.
func Pruebas(sinAprobar bool) (Resultado, string) {
	if sinAprobar {
		return Resultado{Falta: "que una persona apruebe correr sus pruebas"}, MotivoPendiente // idioma: no (solo MCP y jh)
	}
	return Resultado{Hecho: "sus pruebas no esperan aprobación: ya pueden correr."}, MotivoPruebasLibres // idioma: no (solo MCP y jh)
}
