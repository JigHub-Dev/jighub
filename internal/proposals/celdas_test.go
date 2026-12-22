package proposals_test

import (
	"testing"

	"jighub/internal/proposals"
)

func TestLadosDeUnArchivoDeUnaPropuesta(t *testing.T) {
	ctx, svc, p, _, ana, _, _ := newEnv(t)
	pr, err := svc.Create(ctx, p, ana, proposals.Input{Title: "Datos", Files: []proposals.FileInput{
		{Path: "README.md", Content: []byte("# app\notro\n")},
		{Path: "t.csv", Content: []byte("a,b\n1,2\n")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	s, found, err := svc.FileSides(ctx, p, pr, "t.csv", 1<<20)
	if err != nil || !found || s.Why != "" || s.Before != nil || string(s.After) != "a,b\n1,2\n" {
		t.Errorf("archivo nuevo: %+v %v %v", s, found, err)
	}
	s, _, err = svc.FileSides(ctx, p, pr, "README.md", 1<<20)
	if err != nil || s.Why != "" || s.Before == nil || string(s.After) != "# app\notro\n" {
		t.Errorf("archivo cambiado: %+v %v", s, err)
	}
	if s, _, err = svc.FileSides(ctx, p, pr, "t.csv", 3); err != nil || s.Why == "" || s.After != nil {
		t.Errorf("por encima del tope: %+v %v", s, err)
	}
	if _, found, err = svc.FileSides(ctx, p, pr, "no.csv", 1<<20); err != nil || found {
		t.Errorf("un archivo que no toca: %v %v", found, err)
	}
}
