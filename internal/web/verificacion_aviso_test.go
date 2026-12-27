package web

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/web/vistas/vcuentas"
	"jighub/internal/web/vistas/vrevision"
)

// El aviso del incidente dice en castellano qué pasó, quién tiene que moverse y si alguien volverá a probar.
func TestIncidentAdviceSaysWhatHappensNext(t *testing.T) {
	in := vcuentas.IncidentVM{Incident: jigd.Incident{Reason: "multiple_culprits"}}
	if got := in.Explain(); !strings.HasPrefix(got, "Más de un cambio rompe las pruebas") || !strings.Contains(got, "no revierte nada") {
		t.Errorf("explicación: %q", got)
	}
	if strings.Contains(vcuentas.ReasonLabel("motivo_nuevo"), "_") {
		t.Error("un motivo que jighub no conoce no puede salir en crudo")
	}
	for want, vm := range map[string]vcuentas.VerifyVM{
		"corrida en marcha": {Running: true, Mode: "manual"},
		"jig verify --now":  {Mode: "manual"},
		"por su cuenta":     {Mode: "idle"},
	} {
		if got := vm.NextRun(true); !strings.Contains(got, want) {
			t.Errorf("siguiente corrida: %q no dice %q", got, want)
		}
	}
	got := vcuentas.Failures([]string{"demo/pkg::TestRaro", "TestOtro"}, []jigd.TestFailure{{Test: "TestRaro", File: "pkg/raro_test.go", Line: 42}})
	if len(got) != 2 || got[0].Line != 42 || got[1].File != "" {
		t.Errorf("pruebas rotas: %+v", got)
	}
}

// El total de tiempo roto cuenta lo que lleva el incidente abierto.
func TestBrokenTimeCountsTheOpenIncident(t *testing.T) {
	v := jigd.VerifyFull{History: []jigd.IncidentHistory{{ID: 1, OpenedMs: 0, ClosedMs: 5}}}
	v.Incident = &jigd.Incident{ID: 2, OpenedMs: 100}
	v.Stats.MsBrokenTotal = 5
	if got := brokenMs(v, 130); got != 35 {
		t.Errorf("tiempo roto: %d, quiero 35", got)
	}
}

// Con muchas carpetas las paradas suben y las zonas calientes no listan cien nombres.
func TestSwarmScalesToManyFolders(t *testing.T) {
	got := vrevision.StalledFirst([]vrevision.SwarmCard{{Folder: "a"}, {Folder: "b", Stalled: true}, {Folder: "c"}, {Folder: "d", SubsStalled: 1}})
	if order := got[0].Folder + got[1].Folder + got[2].Folder + got[3].Folder; order != "bdac" {
		t.Errorf("orden: %s", order)
	}
	var hot []jigd.HotFolder
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		hot = append(hot, jigd.HotFolder{Folder: "carpeta-" + n, Agent: n})
	}
	if got := vrevision.HotNames(context.Background(), hot); got != "a, b, c, d, e, f y 2 más" {
		t.Errorf("nombres: %q", got)
	}
}
