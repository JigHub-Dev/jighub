package vbase

import (
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/md"
	"jighub/internal/review"
	"jighub/internal/trunks"
	"jighub/internal/web/ui"
	"time"
)

// JigNote es una nota de revisión que ya está en jig (`jig note @N`), leída tal cual de la ficha.
type JigNote struct {
	ID       string
	Kind     string
	Text     string
	By       string
	At       time.Time
	Resolved bool
}

// ChangeConv reúne lo de jighub que se pinta en la página de un cambio.
type ChangeConv struct {
	Conv        conv.Conversation
	Labels      []labels.Label // puestas a este cambio
	Available   []labels.Label // las que se pueden poner todavía
	Review      []review.Item
	ReviewGaps  []review.Gap // revisiones sin cargar (review.LoadPage)
	RevSummary  review.Summary
	JigNotes    []JigNote
	Links       []conv.Link
	Grafts      []trunks.Graft     // injertos que entraron como este @N (por ejemplo una propuesta unida)
	GraftsOut   []trunks.Graft     // injertos que salieron de este @N hacia otro tronco
	Also        []trunks.Graft     // troncos injertados que hoy lo tienen, con el @K que lo trajo (llevar.go)
	Gone        map[string]bool    // troncos a los que se injertó y ya no lo tienen
	Issues      []issues.LandIssue // issues que este cambio nombra (issues.go)
	Solic       SolicitudesVM      // solicitudes de revisión y revisores sugeridos (solicitudes.go)
	CanComment  bool
	CanWrite    bool // contribuidor: descripción, etiquetas y revisión
	OwnChange   bool // es en parte de quien mira: puede dejar un reparo, no el visto bueno
	CanDescribe bool // propuesta: quien la propuso o puede unir cambia su título y descripción
	CanSettings bool
	Emojis      []conv.Emoji
	Viewed      int // archivos que quien mira marcó como vistos (vistos.go)
	// Relaciones dice qué es del proyecto cada quien firma (relacion.go).
	Relaciones *community.Relations
	// Purge son los textos de revisión que quien mira puede eliminar, por objetivo (borrado_revisiones.go).
	Purge map[string]PurgeButton
}

// TrunkExtra es lo que jighub añade a cada fila del tronco y al filtro de la página.
type TrunkExtra struct {
	Labels   map[uint64][]labels.Label
	Comments map[uint64]int
	Review   map[uint64]review.Summary
	Query    string   // lo que escribió la persona
	Wanted   []string // etiquetas del filtro
	Unknown  []string // etiquetas del filtro que no existen
	Problem  string   // por qué no se pudo leer la búsqueda
	Cut      uint64   // no nulo: esta página solo miró los cambios posteriores a este @N
	All      []labels.Label
	Requests map[uint64]string          // a dónde lleva al pedido de cada @N
	Markers  map[uint64][]ui.MarkerChip // marcadores que apuntan a cada @N (troncos.go)
	Refs     []md.Autolink              // referencias automáticas de los motivos
}
