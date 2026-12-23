package vbase

import (
	"jighub/internal/lenguajes"
	"jighub/internal/licencia"
	"strconv"
	"strings"
	"time"
)

// AcercaVM es el dato del panel.
type AcercaVM struct {
	Base        string
	Trunk       string // "" es principal
	TroncoHref  string // la lista de cambios del tronco que se mira
	HrefPrimero string
	HrefUltimo  string
	Contados    int64 // si no es 0, «Quién más aportó» solo cuenta estos últimos cambios
	Descripcion string
	Licencia    LicenciaVM
	Guias       []GuiaAgentes // guías para agentes de la raíz (AGENTS.md, CLAUDE.md…)
	Cambios     int64
	Primero     uint64
	Ultimo      uint64
	Desde       time.Time
	Hasta       time.Time
	Agentes     []AgenteAporte
	MasAgentes  int64 // agentes que no caben en la lista
	Lenguajes   LenguajesVM
}

// LicenciaVM es la licencia que se detectó en la raíz.
type LicenciaVM struct {
	Hay      bool // hay un archivo de licencia
	Archivo  string
	Href     string
	Etiqueta string // «MIT», «parecida a MIT», «personalizada», «vacía»
	Nombre   string // nombre completo de la licencia más cercana, si hay
	Parecido int    // 0 a 100
	Nivel    licencia.Nivel
}

// GuiaAgentes es un archivo de la raíz escrito para los agentes.
type GuiaAgentes struct{ Nombre, Href string }

// AgenteAporte es un agente de la lista de quienes más cambios entraron.
type AgenteAporte struct {
	Agent   string
	Cambios int64
	Ultimo  uint64
	Href    string // su trabajo en el tronco
	HrefTx  string // su último cambio
}

// LenguajesVM es la barra y la lista de lenguajes, o el estado en que va su cálculo.
type LenguajesVM struct {
	Estado  string // "lista", "calculando", "error", "vacia"
	Partes  []ParteLenguaje
	Parcial bool   // el árbol era demasiado grande y solo se contó una parte
	Poll    string // dirección que se vuelve a pedir mientras se calcula
	Nota    string
	Ancho   int // ancho del dibujo de la barra, en unidades
	Tx      uint64
}

// ParteLenguaje es un lenguaje con lo necesario para dibujarlo.
type ParteLenguaje struct {
	lenguajes.Parte
	Clase    string // lg-0..lg-5 o lg-otros: el color
	Trama    string // relleno que se suma al color para no depender solo de él ("" = sólido)
	X, Ancho float64
	Texto    string // «Go 62,1 %»
}

// porcentajeTexto escribe un porcentaje con coma decimal: «62,1 %», «<0,1 %».
func PorcentajeTexto(p float64) string {
	if p < 0.05 {
		return "<0,1 %"
	}
	return strings.Replace(strconv.FormatFloat(p, 'f', 1, 64), ".", ",", 1) + " %"
}

// copiable dice si la vista ofrece «Copiar contenido»: texto (se pinte como código o con un visor) de hasta maxViewBytes, que es lo
// que el navegador va a pedir a /crudo y poner en el portapapeles.
func (vm FileVM) Copiable() bool {
	if vm.Encoding != "" { // lo que se copiaría son los bytes originales leídos como UTF-8
		return false
	}
	switch vm.Kind {
	case KindText, KindHuge, KindMarkdown, KindTable, KindNotebook, KindSVG, KindJSON, KindGeo:
		return vm.Size <= MaxViewBytes
	}
	return false
}
