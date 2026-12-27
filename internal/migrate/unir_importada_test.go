package migrate_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/migrate"
	"jighub/internal/proposals"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

var openRepo = map[string]string{
	"README.md": "# app\n",
	"main.go":   "package main\n\n// uno\n// dos\n// tres\n// cuatro\n// cinco\nfunc main() {\n\tprintln(\"hola\")\n}\n",
}

type openPR struct {
	number       int
	author, path string
	content      string
}

// serveOpenPulls deja en el GitHub de prueba los pull requests abiertos, cada uno cambiando un archivo desde el @1.
func (e *env) serveOpenPulls(viewer string, pulls ...openPR) {
	base := strings.Repeat("b", 40)
	e.gh.api = map[string]any{}
	for _, p := range pulls {
		head, blob := fmt.Sprintf("%040x", 0xa000+p.number), fmt.Sprintf("%040x", 0xc000+p.number)
		status := "modified"
		if _, ok := openRepo[p.path]; !ok {
			status = "added"
		}
		e.gh.open = append(e.gh.open, map[string]any{"number": p.number, "title": "Cambio de " + p.author, "body": "Texto.", "state": "open",
			"user": map[string]any{"login": p.author}, "html_url": fmt.Sprintf("https://github.com/acme/app/pull/%d", p.number),
			"labels":     []any{map[string]any{"name": "good first issue", "color": "7057ff"}},
			"created_at": "2025-01-02T03:04:05Z", "updated_at": "2025-01-02T03:04:05Z",
			"head": map[string]any{"ref": "cambio", "sha": head}, "base": map[string]any{"ref": "main", "sha": base}})
		e.gh.api["/compare/"+base+"..."+head] = map[string]any{"merge_base_commit": map[string]any{"sha": shaPull1},
			"files": []any{map[string]any{"filename": p.path, "status": status, "sha": blob}}}
		e.gh.api["/git/trees/"+head] = map[string]any{"tree": []any{map[string]any{"path": p.path, "mode": "100644"}}}
		e.gh.api["/git/blobs/"+blob] = map[string]any{"encoding": "base64", "size": len(p.content), "content": base64.StdEncoding.EncodeToString([]byte(p.content))}
	}
	e.gh.graphql = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"viewer":{"login":"` + viewer + `"}}}`))
	}
}

// Una propuesta traída de fuera se une con jig de verdad: entra con «github:usuario» como autor, sin cuenta, y las reglas de
// revisión se cumplen también al unir. La que choca no entra, y quien mantiene la puede poner al día.
func TestUnirUnaPropuestaImportada(t *testing.T) {
	jd := jigdtest.Start(t)
	name := jd.NewProject(openRepo)
	e := newEnv(t)
	proj, err := e.q.CreateProject(e.ctx, store.CreateProjectParams{OrgID: e.org.ID, Slug: "unir", Name: "unir", JigdProject: name, Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	e.proj, e.cp = proj, conv.Project{ID: proj.ID, OrgID: e.org.ID, OrgSlug: "equipo", Slug: "unir"}
	e.mirror.tip, e.mirror.shas = 1, map[uint64]string{1: shaPull1}
	member := func(handle string) store.User {
		u, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.AddOrgMember(e.ctx, store.AddOrgMemberParams{OrgID: e.org.ID, UserID: u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
		return u
	}
	carmen, beto := member("carmen"), member("beto")
	jc := jigd.New(jd.Socket)
	cs := conv.New(e.pool, e.q)
	svc := proposals.New(e.pool, e.q, jc, cs, trunks.New(e.q, jc))
	svc.SetAccess(e.svc.Authz)
	cs.Register(svc.Kind())
	svc.SetTrunkSyncInline(true)
	e.svc.Proposals = svc

	long := "octocat-" + strings.Repeat("x", 31) // 39, el tope de GitHub
	hola := strings.Replace(openRepo["main.go"], `"hola"`, `"hola, mundo"`, 1)
	other := strings.Replace(openRepo["main.go"], `"hola"`, `"adiós"`, 1)
	// «admin» migra con token y es «beto» en el origen: lo suyo (#14) no lo puede dar por visto ni unir como otra persona.
	e.serveOpenPulls("Beto-gh",
		openPR{11, long, "main.go", hola},
		openPR{12, "dependabot[bot]", "docs/guia.md", "# Guía\n"},
		openPR{13, "a-b--c", "main.go", other},
		openPR{14, "beto-gh", "README.md", "# app\n\nhola\n"})
	req := e.existing(migrate.PiecePulls)
	req.Token = "tk"
	m := e.start(req)
	e.run(m.ID)

	ctx := rls.WithOrg(context.Background(), e.org.ID)
	get := func(source int) proposals.Proposal {
		t.Helper()
		pi, err := e.q.GetPullImport(e.ctx, store.GetPullImportParams{ProjectID: proj.ID, Source: "github.com/acme/app", SourceNumber: int32(source)})
		if err != nil || pi.Proposal == nil {
			t.Fatalf("#%d no entró como propuesta: %+v %v", source, pi, err)
		}
		pr, err := svc.Get(ctx, e.proj, int(*pi.Proposal))
		if err != nil {
			t.Fatal(err)
		}
		return pr
	}
	approve := func(u store.User, pr proposals.Proposal) {
		t.Helper()
		if _, err := svc.SubmitVerdict(ctx, e.proj, u, pr.Number, proposals.VerdictInput{Version: pr.Rev, Verdict: proposals.VerdictApprove}); err != nil {
			t.Fatal(err)
		}
	}
	type card struct {
		MergedBy *string `json:"merged_by"`
		Motive   string  `json:"motive"`
		Says     struct {
			Author string `json:"author"`
			Notes  struct {
				Text string `json:"text"`
			} `json:"notes"`
		} `json:"agent_says"`
	}
	merged := func(pr proposals.Proposal, by store.User) card {
		t.Helper()
		res, err := svc.Merge(ctx, e.proj, "https://jighub.example", by, pr.Number, pr.Rev)
		if err != nil || res.Tx == 0 {
			t.Fatalf("unir #%d de %s: %+v %v", pr.Number, pr.Author.Handle, res, err)
		}
		raw := jd.Call("show", map[string]any{"project": name, "tx": res.Tx})
		var c card
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		after, err := svc.Get(ctx, e.proj, pr.Number)
		if err != nil || after.State != proposals.StateMerged || after.MergedTx != res.Tx {
			t.Fatalf("tras unir: %+v %v", after, err)
		}
		if c.Says.Author != pr.Author.Handle || c.MergedBy == nil {
			t.Errorf("autoría de @%d: autor %q, merged_by %v", res.Tx, c.Says.Author, c.MergedBy)
		}
		// «@github:x» en el motivo o en las notas nombraría a la cuenta «github» de aquí.
		if strings.Contains(c.Motive+c.Says.Notes.Text, "@github") {
			t.Errorf("menciona a una cuenta por el nombre de fuera: %q %q", c.Motive, c.Says.Notes.Text)
		}
		return c
	}

	// Sin reglas: una mantenedora la une, con su nombre largo entero.
	one := get(11)
	if one.Author.Handle != "github:"+long {
		t.Fatalf("autor = %q", one.Author.Handle)
	}
	merged(one, carmen)

	// La que choca no entra, y quien mantiene la pone al día; el autor sigue siendo el de fuera.
	three := get(13)
	checks, err := svc.Checks(ctx, e.proj, three)
	if err != nil {
		t.Fatal(err)
	}
	need, err := svc.ToMerge(ctx, e.proj, three, proposals.Asker{}, checks)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range need.Items {
		if strings.Contains(n.Who, "github") { // no tiene cuenta: no puede arreglarla
			t.Errorf("lo resuelve quien no puede: %q", n.Who)
		}
	}
	var clash *proposals.ErrNeedsUpdate
	if _, err := svc.Merge(ctx, e.proj, "", carmen, three.Number, three.Rev); !errors.As(err, &clash) || len(clash.Clashes) != 1 {
		t.Fatalf("la que choca: %v", err)
	}
	fixed, err := svc.AddRevision(ctx, e.proj, carmen, three.Number, proposals.Input{BaseTx: clash.Tip, Files: []proposals.FileInput{{Path: "main.go", Content: []byte(other)}}})
	if err != nil {
		t.Fatalf("ponerla al día: %v", err)
	}
	if fixed.Author.Handle != "github:a-b--c" {
		t.Errorf("autor tras ponerla al día = %q", fixed.Author.Handle)
	}
	merged(fixed, beto)

	// Con revisión exigida y un visto bueno pedido.
	if err := e.q.UpsertProposalReviewSettings(e.ctx, store.UpsertProposalReviewSettingsParams{ProjectID: proj.ID, ReviewRequired: true, ReviewMin: 1}); err != nil {
		t.Fatal(err)
	}
	two := get(12)
	if _, err := svc.Merge(ctx, e.proj, "", carmen, two.Number, two.Rev); !proposals.IsUserError(err) {
		t.Fatalf("sin visto bueno: %v", err)
	}
	approve(beto, two)
	merged(two, carmen)

	// Lo de quien migra: su visto bueno no basta, y con la revisión de la organización tampoco la une.
	four := get(14)
	if _, err := svc.SubmitVerdict(ctx, e.proj, e.admin, four.Number, proposals.VerdictInput{Version: four.Rev, Verdict: proposals.VerdictApprove}); !proposals.IsUserError(err) {
		t.Fatalf("quien la escribió la da por vista: %v", err)
	}
	if _, err := svc.Merge(ctx, e.proj, "", carmen, four.Number, four.Rev); !proposals.IsUserError(err) {
		t.Fatalf("sin el visto bueno de otra persona: %v", err)
	}
	approve(beto, four)
	if _, err := e.pool.Exec(e.ctx, "INSERT INTO project_rules (project_id, require_review) VALUES ($1, true)", proj.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Merge(ctx, e.proj, "", e.admin, four.Number, four.Rev); !proposals.IsUserError(err) {
		t.Fatalf("la une quien la escribió: %v", err)
	}
	merged(four, carmen)
}
