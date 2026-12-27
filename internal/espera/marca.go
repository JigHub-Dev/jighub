package espera

// Lo que comparten «jh esperar version» y «jh esperar marcador» con wait_for (for=release y for=marker): que una versión quede
// publicada con sus archivos, también la programada, y que un marcador se mueva.

import (
	"fmt"
	"time"
)

// Por qué terminó la espera de una versión o de un marcador.
const (
	MotivoPublicada    = "published"
	MotivoSinHora      = "draft_unscheduled"
	MotivoNoSalio      = "publish_failed"
	MotivoRetirada     = "withdrawn"
	MotivoArchivosMal  = "assets_failed"
	MotivoMovido       = "marker_moved"
	MotivoMarcadorFijo = "fixed_marker"
)

// Version es lo que se mira de GET …/releases/{tag}.
type Version struct {
	Tag          string    `json:"tag"`
	State        string    `json:"state"` // draft | published
	PublishAt    time.Time `json:"publish_at"`
	PublishError string    `json:"publish_error"`
	WithdrawnAt  time.Time `json:"withdrawn_at"`
	Assets       []struct {
		Name  string `json:"name"`
		State string `json:"state"`
		Error string `json:"error"`
	} `json:"assets"`
}

// Publicacion se cumple cuando la versión está publicada y sus archivos, listos. Un borrador programado se espera; sin hora,
// no sale solo. Los errores de los archivos y de la publicación van en Ajeno.
func Publicacion(v Version) (Resultado, string) {
	switch {
	case !v.WithdrawnAt.IsZero():
		return Resultado{Imposible: "la versión se retiró."}, MotivoRetirada // idioma: no
	case v.State == "draft" && v.PublishError != "":
		return Resultado{Imposible: "la publicación programada no salió: hay que arreglarlo y programarla o publicarla otra vez.", Ajeno: v.PublishError}, MotivoNoSalio // idioma: no
	case v.State == "draft" && !v.PublishAt.IsZero():
		return Resultado{Falta: "que se publique (programada para " + v.PublishAt.UTC().Format(time.RFC3339) + ")"}, MotivoPendiente // idioma: no
	case v.State == "draft":
		return Resultado{Imposible: "la versión es un borrador: sus archivos se preparan al publicarla."}, MotivoSinHora // idioma: no
	}
	pendientes, fallidos, porque := 0, 0, ""
	for _, a := range v.Assets {
		switch a.State {
		case "pending":
			pendientes++
		case "failed":
			fallidos++
			if porque != "" {
				porque += "; "
			}
			porque += a.Name + ": " + a.Error
		}
	}
	switch {
	case pendientes > 0:
		return Resultado{Falta: fmt.Sprintf("que se preparen los archivos (quedan %d)", pendientes), Ajeno: porque}, MotivoPendiente // idioma: no
	case fallidos > 0:
		return Resultado{Imposible: fmt.Sprintf("%d archivos de la versión fallaron; hay que volver a pedirlos.", fallidos), Ajeno: porque}, MotivoArchivosMal // idioma: no
	}
	return Resultado{Hecho: "los archivos de la versión están listos."}, MotivoPublicada // idioma: no
}

// HastaPublicar es cuánto conviene dejar antes de volver a mirar un borrador programado: lo que falta, entre minimo y diez
// minutos (la hora se puede cambiar o quitar entretanto).
func HastaPublicar(publishAt, ahora time.Time, minimo time.Duration) time.Duration {
	if publishAt.IsZero() {
		return minimo
	}
	return max(minimo, min(publishAt.Sub(ahora), 10*time.Minute))
}

// Marcador es lo que se mira de GET …/markers/{name}/history.
type Marcador struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"` // fixed | moving | server
	Tx     uint64 `json:"tx"`
	Events []struct {
		Tx     uint64 `json:"tx"`
		Reason string `json:"reason"`
	} `json:"events"`
}

// Movido se cumple cuando el marcador ya no está en @desde. Uno fijo no se mueve: no hay qué esperar. El motivo del último
// movimiento va en Ajeno. Si lo borran, la API deja de encontrarlo y la espera acaba con ese error.
func Movido(m Marcador, desde uint64) (Resultado, string) {
	switch {
	case m.Tx != desde:
		r := Resultado{Hecho: fmt.Sprintf("el marcador pasó de @%d a @%d.", desde, m.Tx)} // idioma: no
		if len(m.Events) > 0 && m.Events[0].Tx == m.Tx {
			r.Ajeno = m.Events[0].Reason
		}
		return r, MotivoMovido
	case m.Kind == "fixed":
		return Resultado{Imposible: fmt.Sprintf("es un marcador fijo: se queda en @%d.", m.Tx)}, MotivoMarcadorFijo // idioma: no
	}
	return Resultado{Falta: fmt.Sprintf("que el marcador se mueva de @%d", m.Tx)}, MotivoPendiente // idioma: no
}
