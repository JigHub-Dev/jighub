package vbase

import (
	"context"
	"time"
)

type CtxProjMod struct{}

func projModBadgeOf(ctx context.Context) int {
	n, _ := ctx.Value(CtxProjMod{}).(int)
	return n
}

// SanctionView es una sanción lista para pintar.
type SanctionView struct {
	ID        string
	Level     string
	Label     string
	Note      string
	By        string
	At        time.Time
	Until     *time.Time
	State     string // vigente | vencida | levantada | aviso
	Why       string // por qué se levantó
	Appeal    *AppealView
	CanAppeal bool
}

// AppealView es una apelación en una página.
type AppealView struct {
	State      string
	Body       string
	Note       string
	ResolvedBy string
}

// SanctionRowVM es una sanción en la cola del proyecto.
type SanctionRowVM struct {
	SanctionView
	Target, TargetName string
	AppealState        string
	Active             bool
}

// AppealRowVM es una apelación en la cola del proyecto.
type AppealRowVM struct {
	ID, Handle, Name, Body, State, Note, ResolvedBy string
	At                                              time.Time
	Level, LevelLabel, SanctionNote, SanctionBy     string
	SanctionAt                                      time.Time
	CanResolve                                      bool
	OwnSanction                                     bool   // la puso quien mira: la resuelve otra persona
	Alone                                           bool   // no hay nadie más: la resuelve quien la puso
	Project, ProjectHref                            string // en la cola de la instalación: de qué proyecto es
}
