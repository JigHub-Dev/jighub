package webhooks

import (
	"slices"
	"strings"
	"testing"
)

func TestLabelsMatch(t *testing.T) {
	for _, c := range []struct {
		name            string
		filter, subject []string
		want            bool
	}{
		{"sin filtro recibe todo", nil, []string{"bug"}, true},
		{"sin filtro y sin etiquetas", []string{}, nil, true},
		{"con filtro y sujeto sin etiquetas", []string{"bug"}, nil, false},
		{"una en común", []string{"bug", "seguridad"}, []string{"docs", "seguridad"}, true},
		{"ninguna en común", []string{"bug"}, []string{"docs", "mejora"}, false},
		{"sin distinguir mayúsculas", []string{"Seguridad"}, []string{"seguridad"}, true},
		{"ignora espacios de los bordes", []string{" bug "}, []string{"BUG"}, true},
		{"no es subcadena", []string{"bug"}, []string{"bugfix"}, false},
	} {
		if got := labelsMatch(c.filter, c.subject); got != c.want {
			t.Errorf("%s: labelsMatch(%q, %q) = %v, esperaba %v", c.name, c.filter, c.subject, got, c.want)
		}
	}
}

func TestLabelable(t *testing.T) {
	for _, typ := range []string{LandCreated, CheckReported, IssueOpened, IssueClosed, IssueReopened, CommentCreated, ProposalOpened, ProposalUpdated, ProposalMerged, ProposalClosed, ProposalReopened} {
		if !labelable(typ) {
			t.Errorf("%s lleva el filtro por etiqueta", typ)
		}
	}
	for _, typ := range []string{VerifyGreen, VerifyRed, IncidentOpened, IncidentClosed, Revert, ReviewConcern, ApprovalPending, ReleasePublished, Ping} {
		if labelable(typ) {
			t.Errorf("%s no tiene sujeto etiquetable", typ)
		}
	}
}

func TestCleanLabels(t *testing.T) {
	got, err := cleanLabels([]string{" bug ", "", "Bug", "seguridad"})
	if err != nil || !slices.Equal(got, []string{"bug", "seguridad"}) {
		t.Fatalf("recortar y quitar repetidas: %q %v", got, err)
	}
	if got, err := cleanLabels(nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("vacío es una lista vacía, no nil: %#v %v", got, err)
	}
	for _, bad := range [][]string{{"a,b"}, {"con \"comillas\""}, {"salto\nde línea"}, {strings.Repeat("x", 51)}} {
		if _, err := cleanLabels(bad); err != ErrLabels {
			t.Errorf("%q debía rechazarse: %v", bad, err)
		}
	}
	many := make([]string, MaxLabels+1)
	for i := range many {
		many[i] = "e" + strings.Repeat("x", i)
	}
	if _, err := cleanLabels(many); err != ErrLabels {
		t.Errorf("más de %d etiquetas debía rechazarse: %v", MaxLabels, err)
	}
}
