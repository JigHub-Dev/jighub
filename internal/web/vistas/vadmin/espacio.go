package vadmin

import (
	"jighub/internal/quota"
	"jighub/internal/web/vistas/vbase"
)

// EspacioVM es la pantalla: el espacio de la persona y, aparte, el de las organizaciones que posee y gastan de otro tope.
type EspacioVM struct {
	vbase.Page
	Cuentas []EspacioCuenta
}

// EspacioCuenta es un tope con lo que lo gasta.
type EspacioCuenta struct {
	ID, Title, Note string
	// Total es «1,2 GB de 5 GB», o solo lo que ocupa si no hay tope.
	Total          string
	HasLimit       bool
	Percent        int
	Kind, Aviso    string // aviso o peligro al acercarse al tope
	Stale, NoRepos bool
	Filas          []EspacioFila
	// Otros es lo que gasta del mismo tope y quien mira no puede abrir.
	Otros string
	// Unidas dice cuánto de lo que entró con propuestas unidas no cuenta.
	Unidas string
	// Lower son las clases que ocupan y cómo bajar cada una, cerca del tope o pasado.
	Lower []string
}

// Bar es el valor de la barra, de 0 a 100.
func (c EspacioCuenta) Bar() int { return min(c.Percent, 100) }

// State es la clase de la barra (facturacion.css).
func (c EspacioCuenta) State() string {
	switch {
	case c.Percent >= 95:
		return "sobre"
	case c.Percent >= 80:
		return "cerca"
	}
	return ""
}

// EspacioFila es un proyecto (código e historial), una versión (sus adjuntos) u otra clase de archivos (sin enlace).
type EspacioFila struct {
	Name, Detail, Href string
	Bytes              int64
	Action, ActionHref string
	// PurgeID es la propuesta cuyo contenido puede borrar quien mira. Con Earlier está unida y solo se borra lo que no entró.
	PurgeID string
	Earlier bool
	// EnteredID es la unida de la que quien mira puede borrar además la copia de lo que entró.
	EnteredID string
	// Class es de qué clase es, para el resumen de Lower.
	Class quota.Class
}

// Size escribe lo que ocupa.
func (f EspacioFila) Size() string { return quota.Size(f.Bytes) }
