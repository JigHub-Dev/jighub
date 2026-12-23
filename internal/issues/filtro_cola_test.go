package issues_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

func TestParseQueueQualifier(t *testing.T) {
	for in, want := range map[string]string{"cola:si": "si", "queued:no": "no", "sin:cola": "no", "cola:quizá": ""} {
		if got := issues.ParseQuery(in).Queued; got != want {
			t.Errorf("%q: %q, quería %q", in, got, want)
		}
	}
	if got := issues.ParseQuery("is:open cola:si").String(); got != "is:open cola:si" {
		t.Errorf("forma canónica: %q", got)
	}
}

// Sin saber de qué proyectos es miembro quien busca, `cola:` no encuentra nada en ninguno de los dos sentidos.
func TestQueueQualifierOnlyForMembers(t *testing.T) {
	e := setup(t)
	e.queued(t, 2)
	ctx := context.Background()
	if _, err := e.svc.Create(ctx, e.cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Fuera de la cola"}); err != nil {
		t.Fatal(err)
	}
	member := conv.WithMember(ctx, func(context.Context, uuid.UUID) bool { return true })
	for _, x := range []struct {
		ctx   context.Context
		query string
		want  int
	}{{member, "cola:si", 2}, {member, "cola:no", 1}, {ctx, "cola:si", 0}, {ctx, "cola:no", 0}} {
		res, err := e.svc.List(x.ctx, e.cp, issues.ParseQuery("is:open "+x.query))
		if err != nil {
			t.Fatal(err)
		}
		if res.Total != x.want || len(res.Items) != x.want {
			t.Errorf("%s: %d, quería %d", x.query, res.Total, x.want)
		}
	}
}
