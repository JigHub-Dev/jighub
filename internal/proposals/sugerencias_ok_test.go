package proposals_test

import (
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/review"
	"jighub/internal/store"
)

// Quién puede dar el «ok» a un cambio hecho de sugerencias, sea una o varias: nunca quien escribió alguna, ni quien aplica si
// alguna es suya o de un agente del que responde. Si la escribió otra persona, quien la aplica es la segunda y puede darlo.
// Aplicar no es dar el «ok»: no deja ninguna revisión, así que la de quien aplica, cuando puede darla, es una sola y aparte.
func TestElOkDeUnCambioDeSugerencias(t *testing.T) {
	// Quien aplica es siempre carmen; «bot» es un agente del que responde.
	for name, c := range map[string]struct {
		by       []string // quién escribió cada sugerencia (una o dos)
		proposal bool     // aplicadas en una propuesta que luego se une, en vez de directas al tronco
		own      []string
		free     []string
	}{
		"una, de quien aplica":            {by: []string{"carmen"}, own: []string{"carmen", "bot"}, free: []string{"eva"}},
		"una, de otra persona":            {by: []string{"mara"}, own: []string{"mara"}, free: []string{"carmen", "eva"}},
		"una, del agente de quien aplica": {by: []string{"bot"}, own: []string{"carmen", "bot"}, free: []string{"eva"}},
		"varias, todas de otra persona":   {by: []string{"mara", "mara"}, own: []string{"mara"}, free: []string{"carmen", "eva"}},
		"varias, una de quien aplica":     {by: []string{"mara", "carmen"}, own: []string{"mara", "carmen"}, free: []string{"eva"}},
		"varias, una del agente de ella":  {by: []string{"mara", "bot"}, own: []string{"mara", "carmen", "bot"}, free: []string{"eva"}},
		// Más estricto que con una: de varias personas jig no puede nombrar una autora y consta quien aplica.
		"varias, de dos personas distintas":  {by: []string{"mara", "luis"}, own: []string{"mara", "luis", "carmen"}, free: []string{"eva"}},
		"una en una propuesta, ya unida":     {by: []string{"mara"}, proposal: true, own: []string{"mara", "carmen", "ana"}, free: []string{"eva"}},
		"varias en una propuesta, ya unidas": {by: []string{"mara", "luis"}, proposal: true, own: []string{"mara", "luis", "carmen", "ana"}, free: []string{"eva"}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
			q := store.New(pool)
			setRole(t, q, p, carmen, "maintainer")
			users := map[string]store.User{"ana": ana, "carmen": carmen}
			for _, handle := range []string{"mara", "luis", "eva"} {
				u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
				if err != nil {
					t.Fatal(err)
				}
				users[handle] = u
			}
			bot, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot", DisplayName: "bot", ResponsibleUserID: &carmen.ID})
			if err != nil {
				t.Fatal(err)
			}
			users["bot"] = bot

			o, err := q.GetOrgBySlug(ctx, "equipo")
			if err != nil {
				t.Fatal(err)
			}
			proj := conv.Project{ID: p.ID, OrgID: o.ID, OrgSlug: "equipo", Slug: "app"}
			cs := conv.New(pool, q)
			lines := []proposals.Suggestion{
				{Path: "README.md", Line: 1, Original: "# app", Lines: []string{"# App"}},
				{Path: "main.go", Line: 1, Original: "package main", Lines: []string{"package app"}},
			}
			if c.proposal {
				lines[1] = proposals.Suggestion{Path: "README.md", Line: 2, Original: "zona", Lines: []string{"mejor"}}
			}
			sgs := lines[:len(c.by)]
			for i := range sgs {
				sgs[i].By, sgs[i].At = c.by[i], 1
			}

			var tx uint64
			if c.proposal {
				pr, err := svc.Create(ctx, p, ana, readme("zona"))
				if err != nil {
					t.Fatal(err)
				}
				for i := range sgs {
					sgs[i].At = uint64(pr.Rev)
				}
				next, err := svc.ApplySuggestion(ctx, p, carmen, pr.Number, pr.Rev, sgs...)
				if err != nil {
					t.Fatal(err)
				}
				res, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, next.Rev)
				if err != nil || res.Tx == 0 {
					t.Fatalf("unir: %+v %v", res, err)
				}
				tx = res.Tx
			} else {
				// La autoría la da la cuenta que comentó, no el nombre.
				sub := conv.Subject{Project: proj, Kind: "land", Key: "1"}
				author := users[c.by[0]]
				actor := conv.User(author.ID, author.Handle)
				if author.Kind == "agent" {
					actor.Kind = "agent"
				}
				cm, err := cs.AddComment(ctx, sub, actor, conv.CommentInput{Body: "```suggestion\n# App\n```"})
				if err != nil {
					t.Fatal(err)
				}
				sgs[0].ID = cm.ID
				out, err := svc.ApplySuggestionToChange(ctx, p, carmen, sgs...)
				if err != nil || out.Tx == 0 {
					t.Fatalf("aplicar: %+v %v", out, err)
				}
				tx = out.Tx
			}

			// Como lo guarda jig: quien lo entra es el agente y, si se delegó la autoría, el autor es la persona.
			in := fj.lastLand
			human := in.Human
			if in.Author != "" {
				human = in.Author
			}
			if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: int64(tx), Parent: int64(tx) - 1, Kind: "land",
				Agent: in.Agent, Human: &human, Motive: in.Motive, Task: in.Task, Folder: "f", LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
				t.Fatal(err)
			}
			reviews, err := q.ListReviews(ctx, store.ListReviewsParams{ProjectID: p.ID, Tx: int64(tx)})
			if err != nil || len(reviews) != 0 {
				t.Fatalf("aplicar no deja ningún «ok»: %v %v", reviews, err)
			}
			rv := review.New(q, cs)
			ok := func(handle string) error {
				u := users[handle]
				actor := conv.User(u.ID, u.Handle)
				if u.Kind == "agent" {
					actor.Kind = "agent"
				}
				_, err := rv.Add(ctx, proj, p.JigdProject, tx, actor, "ok", "")
				return err
			}
			for _, handle := range c.own {
				if err := ok(handle); !errors.Is(err, review.ErrOwnChange) {
					t.Errorf("%s no puede dar el «ok»: %v (motivo %q)", handle, err, in.Motive)
				}
			}
			for _, handle := range c.free {
				if err := ok(handle); err != nil {
					t.Errorf("%s sí puede dar el «ok»: %v (motivo %q)", handle, err, in.Motive)
				}
			}
		})
	}
}
