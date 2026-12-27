package vrevision

import (
	"time"

	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

// InicioVM es la primera página de quien tiene sesión.
type InicioVM struct {
	Page    vbase.Page
	Arriba  InicioArriba
	Pedidos []InicioPedido
	// Antiguos quedan plegados detrás de los primeros.
	Antiguos  []InicioPedido
	SinProbar bool // ninguno de sus proyectos ha pasado nunca las pruebas
	Uniones   []InboxWaiting
	Abiertas  []InicioAbierta // propuestas suyas y de sus agentes
	DosPasos  []string
	Welcome   *vcomunidad.WelcomeNotice
}

// InicioAbierta es una propuesta sin cerrar.
type InicioAbierta struct {
	Titulo, Href, Donde, Autor string
	Desde                      time.Time
}

// InicioArriba es lo que se refresca solo: la frase, lo que salió mal y lo que espera.
type InicioArriba struct {
	Roto             bool
	Deshechos        int  // si lo único que salió mal ya está deshecho, cuántos cambios fueron
	Todas            bool // se pidió todo lo que espera, no solo lo primero
	Mal, MasMal      []InicioMal
	Visto            time.Time // hasta dónde se marca como visto lo que salió mal
	Cosas            []InicioCosa
	Esperan, Paradas int
	Incompleto       bool
	Dejadas          []InicioCosa // lo dejado para después
	NDejadas         int
}

// inicioVolver es la dirección de Inicio que se está viendo.
func inicioVolver(todas bool) string {
	if todas {
		return "/?todas=1"
	}
	return "/"
}

// inicioTrozo es de dónde se vuelve a pedir lo de arriba.
func inicioTrozo(todas bool) string {
	if todas {
		return "/?todas=1&trozo=arriba"
	}
	return "/?trozo=arriba"
}

// InicioMal es algo que salió mal.
type InicioMal struct{ Donde, Que, Href string }

// InicioCosa es algo que espera por quien mira.
type InicioCosa struct {
	Ref, Que, Href, Donde string
	Desde                 time.Time
	SiNo                  string
	Respuestas            []InicioRespuesta
}

// InicioRespuesta es un formulario que ya existe (Escribir, el campo que rellena quien contesta) o un enlace.
type InicioRespuesta struct {
	Label, Action, Href, Escribir string
	Campos                        [][2]string
	Plegada                       bool   // hay opciones: el texto libre se abre aparte
	Abrir, Caja                   string // lo que dice el botón que la despliega y la caja vacía
}

// InicioPedido es un pedido en una línea.
type InicioPedido struct {
	Titulo, Href, Proyecto      string
	Cambios, SinVer, Revertidos int
	Agentes                     []string
	Hasta                       time.Time
}
