package jigd_test

import (
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/jigd"
)

// La cola llena de jig llega como QuotaExceeded: ni es falta de disco ni se enseñan sus cifras.
func TestColaDeTareasLlena(t *testing.T) {
	for _, reason := range []string{"jobs_waiting_per_identity", "jobs_waiting_per_project", "jobs_waiting_total", "jobs_waiting_bytes_total"} {
		err := &jigd.Error{Op: "job_submit", Code: "QuotaExceeded", Message: "tope 20", Details: json.RawMessage(`{"reason":"` + reason + `","limit":20}`)}
		if !jigd.QueueFull(err) {
			t.Errorf("%s: no se reconoce la cola llena", reason)
		}
		if got := jigd.Plain(err); !strings.Contains(got, "cola de tareas está llena") || strings.Contains(got, "espacio") || strings.Contains(got, "20") {
			t.Errorf("%s: %q", reason, got)
		}
	}
	for _, err := range []error{
		&jigd.Error{Code: "QuotaExceeded"},
		&jigd.Error{Code: "QuotaExceeded", Details: json.RawMessage(`{"reason":"project_bytes"}`)},
		&jigd.Error{Code: "Busy", Details: json.RawMessage(`{"reason":"jobs_waiting_total"}`)},
		jigd.ErrUnavailable,
	} {
		if jigd.QueueFull(err) {
			t.Errorf("%v no es la cola llena", err)
		}
	}
}

// El tope de proyectos de jig se dice como lo que es: ni falta de espacio ni un fallo sin explicación.
func TestElTopeDeProyectosDiceLaVerdad(t *testing.T) {
	for _, reason := range []string{"projects_per_identity", "projects_total", "projects_per_org", "unbounded_project"} {
		err := &jigd.Error{Op: "project_create", Code: "QuotaExceeded", Details: json.RawMessage(`{"reason":"` + reason + `"}`)}
		if !jigd.TooManyProjects(err) || jigd.Plain(err) != jigd.TooManyProjectsMessage {
			t.Errorf("%s: %q", reason, jigd.Plain(err))
		}
	}
	if jigd.TooManyProjects(&jigd.Error{Code: "QuotaExceeded", Details: json.RawMessage(`{"reason":"project_bytes"}`)}) {
		t.Error("la falta de espacio no es el tope de proyectos")
	}
}
