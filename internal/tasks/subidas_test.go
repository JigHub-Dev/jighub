package tasks

import (
	"testing"

	"github.com/google/uuid"
)

// El tope de subidas a la vez es por organización: una no deja sin sitio a otra.
func TestSubidasPorOrganizacion(t *testing.T) {
	s := NewRuns(RunsConfig{})
	a, b := uuid.New(), uuid.New()
	var done []func()
	for range maxOrgUploads {
		d, ok := s.takeUpload(a)
		if !ok {
			t.Fatal("sin sitio antes del tope")
		}
		done = append(done, d)
	}
	if _, ok := s.takeUpload(a); ok {
		t.Fatal("la organización pasó de su tope")
	}
	d, ok := s.takeUpload(b)
	if !ok {
		t.Fatal("otra organización se quedó sin sitio")
	}
	d()
	for _, d := range done {
		d()
	}
	if len(s.uploads) != 0 || s.uploading != 0 {
		t.Fatalf("no se liberó: %v %d", s.uploads, s.uploading)
	}
}
