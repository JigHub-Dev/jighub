package vbase

import (
	"context"
	"jighub/internal/codeowners"
	"jighub/internal/review"
	"jighub/internal/textos"
)

const (
	pathsPerOwner   = 4 // rutas que se ven de cada responsable antes de «y N más»
	CodeownersLimit = 256 << 10
)

// OwnerPath es una ruta del cambio con la zona delicada que la cubre, si hay una.
type OwnerPath struct {
	Path    string
	Zone    string
	Unknown bool // no se pudo saber si está en una zona
}

// SuggestedOwner es un responsable que CODEOWNERS asigna a rutas de este cambio.
type SuggestedOwner struct {
	Name   string
	Kind   string // user | agent; vacío si no es nadie del proyecto
	Paths  []OwnerPath
	Status string // "" (se puede pedir) | pendiente | revisó | tu (eres tú) | parte (no puede dar el visto bueno) | sin-cuenta
	Resp   string // quien responde por el agente
}

// Shown son las rutas que se ven; Rest las que quedan tras «y N más».
func (o SuggestedOwner) Shown() []OwnerPath {
	if len(o.Paths) <= pathsPerOwner+1 {
		return o.Paths
	}
	return o.Paths[:pathsPerOwner]
}

func (o SuggestedOwner) Rest() []OwnerPath {
	if len(o.Paths) <= pathsPerOwner+1 {
		return nil
	}
	return o.Paths[pathsPerOwner:]
}

// SolicitudesVM es lo que la página de un cambio pinta de solicitudes de revisión y revisores sugeridos.
type SolicitudesVM struct {
	Pending   []review.Request
	People    []review.Person  // a quien aún se puede pedir (quien puede pedir ve el selector)
	Suggested []SuggestedOwner // responsables de CODEOWNERS de las rutas tocadas
	Unowned   int              // rutas del cambio sin responsable
	HasFile   bool             // el proyecto tiene CODEOWNERS
	Partial   bool             // el cambio pasa de los topes: las sugerencias salen de una parte
	// CODEOWNERS no se leyó entero: no se sugiere a nadie y se dice por qué (CutWhy) y, si se sabe, en qué línea.
	CutWhy  string
	CutLine int
	LeftCut *codeowners.File // este cambio toca CODEOWNERS y lo deja sin poder leerse entero
	Zoned   []OwnerPath      // rutas del cambio que caen en una zona delicada de jig
	// ZonesUnknown son las rutas de las que no se pudo saber si caen en una zona (ZonesWhy): se revisan como si cayeran.
	ZonesUnknown int
	ZonesWhy     string
	CanAsk       bool
	NoOne        bool // todos los que quedan tienen parte en el cambio: no hay a quién pedírsela
}

// cutText dice dónde y por qué no se leyó entero un CODEOWNERS.
func cutText(ctx context.Context, line int, why string) string {
	why = codeownersWhy(ctx, why)
	if line == 0 {
		return why
	}
	return textos.OrgGSePasaLinea.T(ctx, why, line)
}

// codeownersWhy escribe en el idioma de ctx un motivo de los que pone el servidor, que se guardan en español (van a una caché
// sin idioma); el que no conoce vuelve como está.
func codeownersWhy(ctx context.Context, why string) string {
	es := textos.EntregaAES()
	switch why {
	case textos.OrgGCodeownersPesa.T(es, CodeownersLimit>>10):
		return textos.OrgGCodeownersPesa.T(ctx, CodeownersLimit>>10)
	case textos.OrgGCodeownersIncompleto.T(es):
		return textos.OrgGCodeownersIncompleto.T(ctx)
	case textos.OrgGCodeownersNoLeido.T(es):
		return textos.OrgGCodeownersNoLeido.T(ctx)
	case textos.OrgGJigNoDioLista.T(es):
		return textos.OrgGJigNoDioLista.T(ctx)
	}
	return why
}

// PendingNames son los nombres de quienes tienen una solicitud pendiente.
func (v SolicitudesVM) PendingNames() []string {
	out := make([]string, len(v.Pending))
	for i, r := range v.Pending {
		out[i] = r.Name
	}
	return out
}
