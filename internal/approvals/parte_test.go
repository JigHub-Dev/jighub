package approvals_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Ataque en tabla: «es parte» se responde igual por cualquier vía y con cualquier agente de la persona. El hueco era que quien
// lanzó al agente que sugirió, editó o subió algo (de una organización o de otro responsable) podía aprobar la zona.
func TestEsParteQuienPusoAlgoPorSiOPorUnAgenteSuyo(t *testing.T) {
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app-parte", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	user := func(h, role string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
		return u
	}
	pia, otro := user("pia", "maintainer"), user("otro", "contributor")
	agent := func(h string, person, orgID bool, launcher store.User) store.User {
		in := store.CreateAgentParams{Handle: h, DisplayName: h}
		switch {
		case orgID:
			in.ResponsibleOrgID = &org.ID
		case person:
			in.ResponsibleUserID = &pia.ID
		default:
			in.ResponsibleUserID = &otro.ID
		}
		a, err := q.CreateAgent(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := q.CreateToken(ctx, store.CreateTokenParams{UserID: a.ID, Name: "t", Prefix: "jh_" + h, TokenHash: []byte(h),
			Permissions: []string{string(authz.ProjectLand)}, CreatedBy: &launcher.ID, ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}}); err != nil {
			t.Fatal(err)
		}
		return a
	}
	who := []struct {
		name string
		u    store.User
		part bool
	}{
		{"ella misma", pia, true},
		{"agente propio", agent("propio", true, false, pia), true},
		{"agente ajeno que ella lanzó", agent("lanzado", false, false, pia), true},
		{"agente de organización que ella lanzó", agent("de-org", false, true, pia), true},
		{"agente ajeno", agent("ajeno", false, false, otro), false},
	}
	type via struct {
		rev           string // quién sube la segunda versión
		note          string
		contributors  []string
		agent, author string // lo que dice jig
		motive        string
	}
	ways := map[string]func(store.User) via{
		"creó":           func(u store.User) via { return via{author: u.Handle} },
		"subió versión":  func(u store.User) via { return via{rev: u.Handle} },
		"anotada por id": func(u store.User) via { return via{contributors: []string{"user:" + u.ID.String()}} },
		"sugirió":        func(u store.User) via { return via{note: "Sugerencia de @" + u.Handle + " en a.txt:1"} },
		"editó sugerida": func(u store.User) via { return via{contributors: []string{u.Handle}} },
		"puso al día":    func(u store.User) via { return via{rev: u.Handle, note: "Puesta al día sobre @2"} },
		"unió":           func(u store.User) via { return via{agent: u.Handle} },
		"sugirió directo": func(u store.User) via {
			return via{author: u.Handle, motive: "Aplica la sugerencia de @" + u.Handle + " en a.txt:1 (comentada en @1, aplicada por @otro)"}
		},
		"editó directo": func(u store.User) via {
			return via{motive: "Aplica la sugerencia de @otro en a.txt:1 (comentada en @1, aplicada por @otro), editada por @" + u.Handle}
		},
	}
	rule := approvals.Service{Q: q, Authz: authz.New(q)}
	number := int32(0)
	for wayName, way := range ways {
		for _, w := range who {
			v := way(w.u)
			number++
			pr, err := q.InsertProposal(ctx, store.InsertProposalParams{ProjectID: p.ID, Number: number, Title: "t", Trunk: "principal", BaseTx: 1,
				AuthorKind: "user", AuthorID: &otro.ID, AuthorName: "otro", AuthorDisplay: "otro"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := q.InsertProposalRevision(ctx, store.InsertProposalRevisionParams{ProposalID: pr.ID, Rev: 1, BaseTx: 1, Note: v.note, ByName: orOtro(v.rev)}); err != nil {
				t.Fatal(err)
			}
			if len(v.contributors) > 0 {
				if err := q.AddProposalContributors(ctx, store.AddProposalContributorsParams{ID: pr.ID, Names: v.contributors}); err != nil {
					t.Fatal(err)
				}
			}
			if v.motive == "" {
				v.motive = fmt.Sprintf("t (propuesta #%d de @otro, unida por @otro)", number)
			}
			fields := map[string]any{"agent": orOtro(v.agent), "author": v.author, "motive": v.motive, "created_unix_ms": time.Now().UnixMilli()}
			held := jigd.Approval{ID: "A1", State: "pending", Agent: orOtro(v.agent), Author: v.author, Motive: v.motive, CreatedMs: time.Now().UnixMilli()}
			cell := wayName + " × " + w.name

			// Contar (lo que la web pinta como propio) y retirar.
			st, err := rule.Standing(ctx, p, authz.ActorOf(pia), held)
			if err != nil || st.Own != w.part {
				t.Errorf("%s: parte %v (%v), se esperaba %v", cell, st.Own, err, w.part)
			}
			if got, err := rule.CanWithdraw(ctx, p, authz.ActorOf(pia), held); err != nil || got != w.part {
				t.Errorf("%s: retirar %v (%v), se esperaba %v", cell, got, err, w.part)
			}
			// Aprobar y rechazar.
			for _, approve := range []bool{true, false} {
				fj := &jigUnaAprobacion{state: "pending", fields: fields}
				svc := approvals.Service{Q: q, Authz: authz.New(q), JD: fj.client(t)}
				_, err := svc.Decide(ctx, authz.ActorOf(pia), p, "A1", approve, "motivo", "")
				if refused := errors.Is(err, approvals.ErrOwnChange); refused != w.part || (!w.part && err != nil) || (w.part && len(fj.decided) != 0) {
					t.Errorf("%s: aprobar=%v: %v, jig recibió %v", cell, approve, err, fj.decided)
				}
			}
		}
	}
}

func orOtro(name string) string {
	if name == "" {
		return "otro"
	}
	return name
}
