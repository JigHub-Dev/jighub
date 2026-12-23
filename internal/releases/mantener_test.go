package releases_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/releases"
)

func TestAvisosDeMantenerUnaVersion(t *testing.T) {
	states := func(rel releases.Release, line releases.ReadyLine) map[string]string {
		got, err := releases.BeforePublishing(context.Background(), nil, conv.Project{}, rel, line)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, c := range got.Checks {
			out[c.Code] = c.State
		}
		return out
	}
	out := releases.Release{Tag: "v1.0.1", Trunk: "v1", Tx: 3}
	soon := releases.ReadyLine{Known: true, Tip: 5, ClosesAt: time.Now().Add(48 * time.Hour)}
	if got := states(out, soon); got["unreleased"] != releases.CheckInfo || got["trunk"] != releases.CheckWarn {
		t.Errorf("publicada con cambios después y el tronco por cerrarse: %v", got)
	}
	if got := states(out, releases.ReadyLine{Known: true, Tip: 3, ClosesAt: time.Now().Add(60 * 24 * time.Hour)}); got["unreleased"] != "" || got["trunk"] != releases.CheckInfo {
		t.Errorf("publicada al día y cierre lejano: %v", got)
	}
	if got := states(out, releases.ReadyLine{Known: true, Tip: 3, Closed: true}); got["trunk"] != releases.CheckInfo {
		t.Errorf("tronco cerrado: %v", got)
	}
	sin := releases.ReadyLine{Known: true, Tip: 3, PendingTo: "principal", Pending: []jigd.GraftRange{{From: 2, To: 4}}}
	if got := states(out, sin); got["pending"] != releases.CheckWarn {
		t.Errorf("lleva algo que principal no tiene: %v", got)
	}
	sin.Pending = []jigd.GraftRange{{From: 4, To: 4}}
	if got := states(out, sin); got["pending"] != "" {
		t.Errorf("lo posterior a la versión no es de ella: %v", got)
	}
	soon.Newer = true
	if got := states(out, soon); len(got) != 0 {
		t.Errorf("a la que ya siguió otra no se le dice nada: %v", got)
	}
	if got := states(releases.Release{Tag: "v1.0", Tx: 3}, soon); len(got) != 0 {
		t.Errorf("de principal no hay nada que mantener aquí: %v", got)
	}
}
