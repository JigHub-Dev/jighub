package vbase

import (
	"jighub/internal/community"
	"time"
)

// LimitRow es un límite de interacción listo para pintar.
type LimitRow struct {
	Kind, Label string
	NewDays     int
	Reason      string
	By          string
	At, Until   time.Time
	Lifted      string // «quitado por @x», si se quitó antes de vencer
	Expired     bool
}

// AdvVM reúne lo de la moderación avanzada que se pinta en la cola del proyecto.
type AdvVM struct {
	Action         string
	ForOrg         bool      // el panel de límites es el de una organización
	Limit          *LimitRow // el vigente
	LimitHistory   []LimitRow
	LimitKinds     []community.LimitKind
	LimitDurations []community.LimitDuration
	DefaultNewDays int
	Policy         community.Policy // el interruptor general
	Caps           community.OpenCaps
	Claims         community.ClaimSettings // apartar tareas para empezar (apartar.go)
	ClaimList      []community.TaskClaim
	Outside        community.OutsideQueue // lo abierto por cuentas sin rol
	ProjectBase    string
	WhoOptions     []community.WhoOption
	Conduct        community.Conduct // los pasos de sanción que usa el proyecto y su nota
	Steps          []community.Step
	Sanctions      []SanctionRowVM
	Appeals        []AppealRowVM
	OpenAppeals    int
	HoldOn         bool // retener primeras contribuciones (primeras.go)
	HoldOrg        bool // la organización lo tiene puesto: el proyecto no puede quitarlo
	HeldWaiting    int
	HeldHref       string
}
