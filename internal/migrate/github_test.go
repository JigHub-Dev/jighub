package migrate_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/migrate"
)

func openGitHub(t *testing.T, f *fakeGitHub, repo, token string) migrate.Provider {
	t.Helper()
	p, err := migrate.Open("github", repo, token, f.url())
	if err != nil {
		t.Fatalf("Open(%q): %v", repo, err)
	}
	return p
}

func TestGitHubIdentidad(t *testing.T) {
	f := newFakeGitHub(t)
	for _, in := range []string{"acme/app", "github.com/Acme/App", "https://github.com/acme/app.git", "https://github.com/acme/app/issues"} {
		p := openGitHub(t, f, in, "")
		if p.Name() != "github" || p.Source() != "github.com/acme/app" || !strings.EqualFold(p.CloneURL(), "https://github.com/acme/app.git") {
			t.Errorf("%q: Name=%q Source=%q CloneURL=%q", in, p.Name(), p.Source(), p.CloneURL())
		}
	}
	found := false
	for _, n := range migrate.Providers() {
		found = found || n == "github"
	}
	if !found {
		t.Errorf("github no está registrado: %v", migrate.Providers())
	}
}

func TestOpenRechazaLoQueNoEntiende(t *testing.T) {
	f := newFakeGitHub(t)
	_, err := migrate.Open("github", "no es un repo", "", f.url())
	var pe *migrate.PermanentError
	if !errors.As(err, &pe) || pe.Code != migrate.CodeInvalid {
		t.Fatalf("un repositorio mal escrito debe ser un PermanentError invalid: %v", err)
	}
	if _, err := migrate.Open("svn", "acme/app", "", ""); err == nil {
		t.Fatal("un origen que no existe debe fallar")
	}
}

func TestGitHubDescribeYErroresPermanentes(t *testing.T) {
	f := newFakeGitHub(t)
	f.seed()
	repo, err := openGitHub(t, f, "acme/app", "").Describe(context.Background())
	if err != nil || repo.FullName != "acme/app" || repo.URL != "https://github.com/acme/app" || repo.Private {
		t.Fatalf("Describe: %+v, %v", repo, err)
	}
	var pe *migrate.PermanentError
	if _, err := openGitHub(t, f, "acme/privado", "").Describe(context.Background()); !errors.As(err, &pe) || pe.Code != migrate.CodeNotFound {
		t.Fatalf("un repositorio que no existe debe ser notfound: %v", err)
	}
	f.token = "bueno"
	pe = nil
	_, err = openGitHub(t, f, "acme/app", "secreto-malo").Describe(context.Background())
	if !errors.As(err, &pe) || pe.Code != migrate.CodeAuth {
		t.Fatalf("un token malo debe ser auth: %v", err)
	}
	if strings.Contains(err.Error(), "secreto-malo") {
		t.Errorf("el mensaje de error no puede llevar el token: %v", err)
	}
}

func TestGitHubEnviaElTokenSoloSiHay(t *testing.T) {
	f := newFakeGitHub(t)
	f.seed()
	if _, err := openGitHub(t, f, "acme/app", "").Describe(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := openGitHub(t, f, "acme/app", "  tok-123 ").Describe(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := f.authHeaders()
	if len(got) != 2 || got[0] != "" || got[1] != "Bearer tok-123" {
		t.Errorf("cabeceras Authorization = %q", got)
	}
}

func TestGitHubPaginaPorLink(t *testing.T) {
	f := newFakeGitHub(t)
	f.seed()
	p := openGitHub(t, f, "acme/app", "")
	var names []string
	err := p.Labels(context.Background(), func(l migrate.Label) error {
		names = append(names, l.Name)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(names, "|") != "bug|Área: web|documentación" {
		t.Errorf("etiquetas = %q", names)
	}
	if p.Requests() != 2 { // 3 etiquetas a 2 por página
		t.Errorf("peticiones = %d, quería 2 (dos páginas)", p.Requests())
	}
	// El primer error de fn corta la lista sin pedir más páginas.
	p = openGitHub(t, f, "acme/app", "")
	stop := errors.New("basta")
	if err := p.Labels(context.Background(), func(migrate.Label) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("el error de fn debe llegar tal cual: %v", err)
	}
	if p.Requests() != 1 {
		t.Errorf("peticiones tras cortar = %d, quería 1", p.Requests())
	}
}

func TestGitHubHitos(t *testing.T) {
	f := newFakeGitHub(t)
	f.seed()
	var got []migrate.Milestone
	err := openGitHub(t, f, "acme/app", "").Milestones(context.Background(), func(m migrate.Milestone) error {
		got = append(got, m)
		return nil
	})
	if err != nil || len(got) != 2 {
		t.Fatalf("hitos: %v, %v", got, err)
	}
	if got[0].Title != "v0.9" || !got[0].Closed || got[0].Due != nil {
		t.Errorf("v0.9 = %+v", got[0])
	}
	if got[1].Title != "v1.0" || got[1].Closed || got[1].Due == nil || got[1].Due.Format("2006-01-02") != "2024-06-30" || got[1].Description != "Primera estable" {
		t.Errorf("v1.0 = %+v", got[1])
	}
	if q := f.requested(); !strings.Contains(strings.Join(q, " "), "state=all") {
		t.Errorf("los hitos deben pedirse con state=all (también los cerrados): %v", q)
	}
}

func TestGitHubVersionesConSuCommitYEnOrdenDeHistoria(t *testing.T) {
	f := newFakeGitHub(t)
	f.seed()
	var got []migrate.Release
	err := openGitHub(t, f, "acme/app", "").Releases(context.Background(), func(r migrate.Release) error {
		got = append(got, r)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var tags []string
	for _, r := range got {
		tags = append(tags, r.Tag)
	}
	// GitHub las da de la más nueva a la más antigua; el motor las recibe de la más antigua a la más nueva.
	if strings.Join(tags, "|") != "v0.9|sin-tag|v1.1.0-rc1|V1.0.0" {
		t.Fatalf("orden de versiones = %q", tags)
	}
	byTag := map[string]migrate.Release{}
	for _, r := range got {
		byTag[r.Tag] = r
	}
	one := byTag["V1.0.0"]
	if one.CommitSHA != shaRelOne || one.Title != "Primera estable" || one.Author != "maint" || one.Draft || one.Prerelease || one.PublishedAt.IsZero() {
		t.Errorf("V1.0.0 = %+v", one)
	}
	if r := byTag["v0.9"]; r.CommitSHA != shaRelOld || !r.Prerelease {
		t.Errorf("v0.9 = %+v", r)
	}
	if r := byTag["v1.1.0-rc1"]; !r.Draft || r.CommitSHA != "" || !r.PublishedAt.IsZero() {
		t.Errorf("el borrador no tiene fecha de publicación ni commit: %+v", r)
	}
	if r := byTag["sin-tag"]; r.CommitSHA != "" || r.Author != "" {
		t.Errorf("sin-tag no está en /tags y no tiene autor: %+v", r)
	}
}

func TestGitHubPullRequestsCerrados(t *testing.T) {
	f := newFakeGitHub(t)
	f.seed()
	var got []migrate.PullRequest
	p := openGitHub(t, f, "acme/app", "")
	if err := p.PullRequests(context.Background(), func(x migrate.PullRequest) error {
		got = append(got, x)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Number != 1 || got[1].Number != 2 || got[2].Number != 3 {
		t.Fatalf("pull requests = %+v", got)
	}
	if !strings.Contains(strings.Join(f.requested(), " "), "state=closed") {
		t.Errorf("debe pedir solo los cerrados: %v", f.requested())
	}
	one := got[0]
	if !one.Merged || one.MergeSHA != shaPull1 || one.Author != "octo-cat" || one.Milestone != "v1.0" || len(one.Labels) != 1 || one.Labels[0].Name != "bug" ||
		one.HeadRef != "feature-1" || one.BaseRef != "main" || one.MergedAt.IsZero() {
		t.Errorf("#1 = %+v", one)
	}
	// GitHub da un merge_commit_sha de prueba también a los que no se unieron: no es un commit del repositorio.
	if two := got[1]; two.Merged || two.MergeSHA != "" || two.ClosedAt.IsZero() || !two.MergedAt.IsZero() {
		t.Errorf("#2 cerrado sin unir = %+v", two)
	}
}

func TestGitHubConversacionDeUnPullRequest(t *testing.T) {
	f := newFakeGitHub(t)
	f.seed()
	p := openGitHub(t, f, "acme/app", "")
	got, err := p.Conversation(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	// La reseña sin texto («aprobado» a secas) no dice nada que guardar; el resto va por fecha.
	var kinds []string
	for _, c := range got {
		kinds = append(kinds, c.Kind)
	}
	if strings.Join(kinds, "|") != "issue|review|line" {
		t.Fatalf("conversación = %q (%+v)", kinds, got)
	}
	if got[0].ID != 101 || got[0].Author != "revisora" || !strings.Contains(got[0].Body, "#4") {
		t.Errorf("comentario = %+v", got[0])
	}
	if got[1].ID != 202 || got[1].Verdict != "changes_requested" || got[1].CreatedAt.IsZero() {
		t.Errorf("reseña = %+v", got[1])
	}
	if got[2].ID != 301 || got[2].Path != "auth/login.go" || got[2].Line != 12 {
		t.Errorf("comentario de línea (sin `line`, usa `original_line`) = %+v", got[2])
	}
	if p.Requests() != 3 {
		t.Errorf("peticiones = %d, quería 3 (comentarios, reseñas y comentarios de línea)", p.Requests())
	}
}

func TestGitHubLimiteDePeticionesEsUnaEspera(t *testing.T) {
	f := newFakeGitHub(t)
	f.seed()
	f.budget = 1
	p := openGitHub(t, f, "acme/app", "")
	// Etiquetas a 2 por página: la segunda página ya no cabe en el presupuesto.
	err := p.Labels(context.Background(), func(migrate.Label) error { return nil })
	var we *migrate.WaitError
	if !errors.As(err, &we) {
		t.Fatalf("un límite agotado debe ser un WaitError: %v", err)
	}
	if we.Until.Unix() != f.reset.Unix() {
		t.Errorf("Until = %v, quería %v (X-RateLimit-Reset)", we.Until, f.reset)
	}
	if !strings.Contains(we.Message, "límite") {
		t.Errorf("el mensaje debe hablar del límite de peticiones: %q", we.Message)
	}
	// Mientras el límite siga agotado el cliente ni siquiera pregunta: gasta cero peticiones.
	before := len(f.requested())
	if err := p.Milestones(context.Background(), func(migrate.Milestone) error { return nil }); !errors.As(err, &we) {
		t.Fatalf("seguía el límite: %v", err)
	}
	if after := len(f.requested()); after != before {
		t.Errorf("con el límite agotado se hicieron %d peticiones más", after-before)
	}
}

func TestGitHubImportIssuesSinGestorFalla(t *testing.T) {
	f := newFakeGitHub(t)
	f.seed()
	p := openGitHub(t, f, "acme/app", "")
	ii, ok := p.(migrate.IssueImporter)
	if !ok {
		t.Fatal("el provider de GitHub debe poder traer issues")
	}
	_, err := ii.ImportIssues(context.Background(), migrate.IssueEnv{}, nil)
	var pe *migrate.PermanentError
	if !errors.As(err, &pe) || pe.Code != migrate.CodeInvalid {
		t.Fatalf("sin gestor de issues debe fallar con un PermanentError invalid: %v", err)
	}
}

// Un token sin un permiso no es un fallo raro que se reintenta: se dice cuáles pedir.
func TestGitHubTokenSinPermisoDiceCuales(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"Resource not accessible by personal access token"}`))
	}))
	defer srv.Close()
	p, err := migrate.Open("github", "acme/app", "tok-123", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Describe(context.Background())
	var pe *migrate.PermanentError
	if !errors.As(err, &pe) || pe.Code != migrate.CodeAuth || !strings.Contains(pe.Msg, "Pull requests") || strings.Contains(pe.Msg, "tok-123") {
		t.Fatalf("un 403 por permiso debe ser auth y nombrar los permisos: %v", err)
	}
}
