package espacio_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/espacio"
)

// El desglose de un proyecto suma cada clase una vez y, sin jig, enseña la última medida del código.
func TestDesgloseDeUnProyecto(t *testing.T) {
	e := newEnv(t, 50)
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	app, other := e.project(org, "app"), e.project(org, "lib")
	e.jig.bytes["ana-app"] = 3 * mb
	if err := e.attach(org, e.release(app), mb); err != nil {
		t.Fatal(err)
	}
	e.run(app, 2*mb, 100)
	e.run(other, mb, 0)
	e.balance(espacio.Person(ana.ID))

	b, err := e.svc.Breakdown(context.Background(), app)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, p := range b.Parts {
		got[p.Key] = p.Bytes
	}
	if b.Total != 6*mb+100 || got[espacio.PartCode] != 3*mb || got[espacio.PartReleases] != mb ||
		got[espacio.PartRunFiles] != 2*mb || got[espacio.PartRunLogs] != 100 || len(got) != 4 || b.Parts[0].Key != espacio.PartCode {
		t.Fatalf("desglose: %d %v", b.Total, got)
	}

	e.jig.usageErr = errors.New("sin conexión")
	b, err = e.svc.Breakdown(context.Background(), app)
	if err != nil || !b.Stale || b.Total != 6*mb+100 {
		t.Fatalf("sin jig: %+v %v", b, err)
	}
}
