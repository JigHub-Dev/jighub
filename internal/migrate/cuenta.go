package migrate

// Traer una cuenta u organización entera (docs/diseno/traer-cuenta.md). Una tanda es la lista de repositorios de la cuenta;
// un trabajo de la cola la lleva, un repositorio cada vez, y cada uno es una migración normal (Start): no hay otra vía de
// importación. La tanda, con sus nombres de repositorios privados, solo la ve y la maneja quien la pidió.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/issueimport"
	"jighub/internal/motivo"
	"jighub/internal/onboarding"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/secretbox"
	"jighub/internal/store"
)

// Estados de una tanda y de cada uno de sus repositorios.
const (
	BatchDraft    = "draft"
	BatchRunning  = "running"
	BatchDone     = "done"
	BatchCanceled = "canceled"

	ItemPending  = "pending"
	ItemRunning  = "running"
	ItemDone     = "done"
	ItemFailed   = "failed"
	ItemCanceled = "canceled"
)

const (
	ActBatchStarted  = "account_import.started"
	ActBatchFinished = "account_import.finished"
	ActBatchCanceled = "account_import.canceled"
	ActBatchResumed  = "account_import.resumed"
)

const (
	// draftTTL es cuánto se guarda el token de una lista que no se empezó.
	draftTTL = time.Hour
	// batchPoll es cada cuánto se mira el repositorio en marcha; batchBusy, el reintento si la persona tiene otra cosa en marcha;
	// batchSnooze, lo más que duerme el trabajo de una tanda, para que una reanudación no quede esperando horas.
	batchPoll   = 10 * time.Second
	batchBusy   = time.Minute
	batchSnooze = 10 * time.Minute
)

func (s *Service) sealBatch(id uuid.UUID, token string) ([]byte, error) {
	if len(s.MasterKey) != 32 {
		return nil, errors.New("falta la clave maestra (JIGHUB_SECRET_KEY)")
	}
	return secretbox.Seal(s.MasterKey, "tanda:"+id.String(), []byte(token))
}

func (s *Service) openBatch(id uuid.UUID, sealed []byte) (string, error) {
	b, err := secretbox.Open(s.MasterKey, "tanda:"+id.String(), sealed)
	return string(b), err
}

// batchToken es el token vigente de la tanda; vacío si nunca lo hubo, se borró o venció.
func (s *Service) batchToken(b store.AccountImport) (string, error) {
	if b.TokenSealed == nil || !b.TokenExpiresAt.Valid || !s.now().Before(b.TokenExpiresAt.Time) {
		return "", nil
	}
	return s.openBatch(b.ID, b.TokenSealed)
}

// mayBatch es la puerta de listar, empezar y reanudar: los interruptores y poder crear proyectos en la organización.
func (s *Service) mayBatch(ctx context.Context, c accounts.Caller, org store.Organization) error {
	switch {
	case s.Off:
		return forbidden(Soon)
	case !onboarding.GitImportOpen():
		return forbidden(onboarding.GitImportSoon)
	case authz.DiskFull():
		return forbidden(authz.DiskFullMessage)
	case c.Actor.IsAnonymous() || !c.Actor.IsHuman():
		return forbidden("Traer una cuenta entera lo hace una persona con sesión.")
	case !s.Authz.Can(ctx, c.Actor, authz.OrgProjectCreate, authz.OrgRes(org.ID)):
		return forbidden("Crear proyectos en " + org.Name + " pide ser mantenedor de la organización.")
	}
	return nil
}

// ---- el origen ----

// gitlabClient arma el cliente de un servidor de GitLab con la política de red: el de una instalación propia solo conecta con
// direcciones públicas salvo que la instalación admita la red interna.
func (s *Service) gitlabClient(ctx context.Context, token string, p issueimport.GitLabProject) (*issueimport.GitLab, error) {
	gl := issueimport.NewGitLab(token, p)
	if base := s.Bases["gitlab"]; base != "" {
		gl.Base = base
		return gl, nil
	}
	if !s.Policy.AllowPrivate {
		gl.BlockPrivate()
	}
	if p.Server != issueimport.DefaultGitLabServer {
		if _, err := s.Policy.Check(ctx, p.Server+"/"+p.Path); err != nil {
			return nil, err
		}
	}
	return gl, nil
}

// giteaClient es gitlabClient para Gitea y Forgejo: ahí no hay servicio público por omisión, así que la dirección se
// comprueba siempre.
func (s *Service) giteaClient(ctx context.Context, token string, p issueimport.GiteaProject) (*issueimport.Gitea, error) {
	gt := issueimport.NewGitea(token, p)
	if base := s.Bases["gitea"]; base != "" {
		gt.Base = base
		return gt, nil
	}
	if !s.Policy.AllowPrivate {
		gt.BlockPrivate()
	}
	if _, err := s.Policy.Check(ctx, p.URL()); err != nil {
		return nil, err
	}
	return gt, nil
}

func (s *Service) githubClient(token string, repo issueimport.Repo) *issueimport.GitHub {
	gh := issueimport.NewGitHub(token, repo)
	if base := s.Bases["github"]; base != "" {
		gh.Base = base
	}
	return gh
}

// bitbucketClient es githubClient para Bitbucket Cloud, que también es un servicio fijo.
func (s *Service) bitbucketClient(token string, repo issueimport.BitbucketRepo) *issueimport.Bitbucket {
	bb := issueimport.NewBitbucket(token, repo)
	if base := s.Bases["bitbucket"]; base != "" {
		bb.Base = base
	}
	return bb
}

type originAccount struct {
	server, account string // server vacío: el servicio público
	repos           []issueimport.AccountRepo
	truncated       bool
}

func (s *Service) listOrigin(ctx context.Context, provider, server, account, token string) (originAccount, error) {
	var out originAccount
	switch provider {
	case "github":
		name, err := issueimport.ParseGitHubAccount(account)
		if err != nil {
			return out, err
		}
		out.account = name
		out.repos, out.truncated, err = s.githubClient(token, issueimport.Repo{}).AccountRepos(ctx, name)
		return out, err
	case "gitlab":
		p, err := issueimport.ParseGitLabAccount(server, account)
		if err != nil {
			return out, err
		}
		gl, err := s.gitlabClient(ctx, token, p)
		if err != nil {
			return out, err
		}
		out.account = p.Path
		if p.Server != issueimport.DefaultGitLabServer {
			out.server = p.Server
		}
		out.repos, out.truncated, err = gl.AccountRepos(ctx)
		return out, err
	case "gitea":
		p, err := issueimport.ParseGiteaAccount(server, account)
		if err != nil {
			return out, err
		}
		gt, err := s.giteaClient(ctx, token, p)
		if err != nil {
			return out, err
		}
		out.account, out.server = p.Path, p.Server
		out.repos, out.truncated, err = gt.AccountRepos(ctx)
		return out, err
	case "bitbucket":
		workspace, err := issueimport.ParseBitbucketWorkspace(account)
		if err != nil {
			return out, err
		}
		out.account = workspace
		out.repos, out.truncated, err = s.bitbucketClient(token, issueimport.BitbucketRepo{Workspace: workspace}).AccountRepos(ctx)
		return out, err
	}
	return out, invalid("Elige GitHub, GitLab, Gitea/Forgejo o Bitbucket.")
}

// originVisibility vuelve a leer en el origen la visibilidad de un repositorio, justo antes de traerlo.
func (s *Service) originVisibility(ctx context.Context, b store.AccountImport, path, token string) (string, error) {
	switch b.Provider {
	case "github":
		r, err := issueimport.ParseRepo(path)
		if err != nil {
			return "", err
		}
		return s.githubClient(token, r).Visibility(ctx)
	case "gitlab":
		p, err := issueimport.ParseGitLab(b.Server, path)
		if err != nil {
			return "", err
		}
		gl, err := s.gitlabClient(ctx, token, p)
		if err != nil {
			return "", err
		}
		return gl.Visibility(ctx)
	case "gitea":
		p, err := issueimport.ParseGitea(b.Server, path)
		if err != nil {
			return "", err
		}
		gt, err := s.giteaClient(ctx, token, p)
		if err != nil {
			return "", err
		}
		return gt.Visibility(ctx)
	case "bitbucket":
		r, err := issueimport.ParseBitbucket(path)
		if err != nil {
			return "", err
		}
		return s.bitbucketClient(token, r).Visibility(ctx)
	}
	return "", invalid("Origen desconocido.")
}

// sourceKey es la clave del origen con la que Start guarda la migración de ese repositorio.
func (s *Service) sourceKey(b store.AccountImport, path, token string) (string, error) {
	repo := path
	if b.Server != "" {
		q, ok := qualifiers[b.Provider]
		if !ok {
			return "", invalid("Ese origen no admite un servidor propio.")
		}
		var err error
		if repo, err = q(b.Server, path); err != nil {
			return "", err
		}
	}
	prov, err := s.openProvider(b.Provider, repo, token)
	if err != nil {
		return "", err
	}
	return prov.Source(), nil
}

// ---- listar ----

// AccountRequest pide la lista de repositorios de una cuenta u organización para traerlos a Org.
type AccountRequest struct {
	Provider, Server, Account, Token string
	Org                              store.Organization
}

// projectNames propone el nombre en jighub de cada repositorio: su ruta dentro de la cuenta («sub/api» es «sub-api»), sin
// repetir.
func projectNames(account string, repos []issueimport.AccountRepo) []string {
	used := map[string]bool{}
	out := make([]string, len(repos))
	for i, r := range repos {
		rel := r.Path
		if len(rel) > len(account) && strings.EqualFold(rel[:len(account)], account) && rel[len(account)] == '/' {
			rel = rel[len(account)+1:]
		}
		name := onboarding.Suggest(strings.ReplaceAll(rel, "/", "-"))
		if _, err := onboarding.ValidateName(name); err != nil {
			name = "repo-" + itoa(i+1)
		}
		cand := name
		for n := 2; used[cand]; n++ {
			suffix := "-" + itoa(n)
			cand = strings.TrimRight(name[:min(len(name), onboarding.MaxNameLen-len(suffix))], "-._") + suffix
		}
		used[cand] = true
		out[i] = cand
	}
	return out
}

// ListAccount lista los repositorios del origen y guarda la tanda como borrador: nada se trae todavía. El borrador anterior de
// la persona se borra.
func (s *Service) ListAccount(ctx context.Context, c accounts.Caller, in AccountRequest) (store.AccountImport, error) {
	var none store.AccountImport
	if err := s.mayBatch(ctx, c, in.Org); err != nil {
		return none, err
	}
	token, err := cleanToken(in.Token)
	if err != nil {
		return none, err
	}
	origin, err := s.listOrigin(ctx, in.Provider, in.Server, in.Account, token)
	if err != nil {
		var ae *accounts.Error
		var rl *issueimport.RateLimitError
		switch {
		case errors.As(err, &ae):
			return none, ae
		case errors.As(err, &rl):
			return none, &accounts.Error{Kind: accounts.KindRate, Msg: rl.Error(), Retry: max(rl.Reset.Sub(s.now()), time.Minute)}
		}
		return none, invalid("%s", issueimport.Reason(err))
	}
	if len(origin.repos) == 0 {
		return none, invalid("No hay repositorios que se puedan ver en «%s». Si son privados, pega un token.", origin.account)
	}
	by := c.Actor.ID
	row := store.CreateAccountImportParams{ID: uuid.New(), OrgID: in.Org.ID, RequestedBy: &by, Provider: in.Provider, Server: origin.server,
		Account: origin.account, HadToken: token != "", Truncated: origin.truncated}
	if token != "" {
		if row.TokenSealed, err = s.sealBatch(row.ID, token); err != nil {
			return none, err
		}
		row.TokenExpiresAt = pgtype.Timestamptz{Time: s.now().Add(draftTTL), Valid: true}
	}
	if err := s.Q.DeleteDraftAccountImports(rls.Maintenance(ctx, "tandas: se borra el borrador anterior de la persona, esté en la organización que esté"), &by); err != nil {
		return none, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return none, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", in.Org.ID.String()); err != nil {
		return none, err
	}
	q := store.New(tx)
	b, err := q.CreateAccountImport(ctx, row)
	if err != nil {
		return none, err
	}
	names := projectNames(origin.account, origin.repos)
	for i, r := range origin.repos {
		item := store.CreateAccountImportRepoParams{ID: uuid.New(), BatchID: b.ID, Position: int32(i), Path: r.Path, Name: names[i],
			Description: r.Description, Visibility: r.Visibility, IsArchived: r.Archived, IsFork: r.Fork, IsEmpty: r.Empty}
		if r.Size >= 0 {
			size := r.Size
			item.SizeBytes = &size
		}
		if err := q.CreateAccountImportRepo(ctx, item); err != nil {
			return none, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return none, err
	}
	return b, nil
}

// ---- ver ----

func (s *Service) loadBatch(ctx context.Context, c accounts.Caller, id uuid.UUID) (store.AccountImport, error) {
	b, err := s.Q.GetAccountImport(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (c.Actor.IsAnonymous() || b.RequestedBy == nil || *b.RequestedBy != c.Actor.ID) {
		return store.AccountImport{}, &accounts.Error{Kind: accounts.KindNotFound, Msg: "Esa lista no existe."}
	}
	return b, err
}

// BatchView es una tanda con sus repositorios, para quien la pidió.
type BatchView struct {
	Batch store.AccountImport
	Org   store.Organization
	Items []store.AccountImportRepo
	// Taken son los nombres que ya usa un proyecto de la organización.
	Taken   map[string]bool
	Free    int64
	Limited bool // hay un tope de espacio, y Free es lo que queda
}

// Account es la tanda que ve quien la pidió.
func (s *Service) Account(ctx context.Context, c accounts.Caller, id uuid.UUID) (BatchView, error) {
	var v BatchView
	b, err := s.loadBatch(ctx, c, id)
	if err != nil {
		return v, err
	}
	v.Batch = b
	if v.Org, err = s.Q.GetOrg(ctx, b.OrgID); err != nil {
		return v, err
	}
	if v.Items, err = s.Q.ListAccountImportRepos(ctx, b.ID); err != nil {
		return v, err
	}
	// Quien dejó de poder crear en la organización no averigua con esto sus proyectos ni su espacio.
	if !s.Authz.Can(ctx, c.Actor, authz.OrgProjectCreate, authz.OrgRes(b.OrgID)) {
		return v, nil
	}
	if b.State == BatchDraft {
		names := make([]string, len(v.Items))
		for i, it := range v.Items {
			names[i] = it.Name
		}
		taken, err := s.Q.ListTakenProjectSlugs(ctx, store.ListTakenProjectSlugsParams{OrgID: b.OrgID, Slugs: names})
		if err != nil {
			return v, err
		}
		v.Taken = map[string]bool{}
		for _, t := range taken {
			v.Taken[t] = true
		}
		if s.Space != nil {
			if v.Free, v.Limited, err = s.Space.Free(ctx, b.OrgID); err != nil {
				return v, err
			}
		}
	}
	return v, nil
}

// MyAccounts son las últimas tandas de la persona.
func (s *Service) MyAccounts(ctx context.Context, c accounts.Caller) ([]store.AccountImport, error) {
	by := c.Actor.ID
	return s.Q.ListMyAccountImports(rls.Maintenance(ctx, "tandas: las de la persona, en cualquier organización"), &by)
}

// ---- empezar ----

// AccountChoice es lo elegido de una lista.
type AccountChoice struct {
	Selected      []uuid.UUID
	Visibility    string // la máxima: private, internal o public
	Pieces        []string
	IncludeClosed bool
}

// AccountSize es cuánto ocupa lo elegido y si cabe.
type AccountSize struct {
	Repos   int
	Known   int64 // bytes de los que el origen dice cuánto ocupan
	Unknown int   // cuántos no lo dicen
	Free    int64
	Limited bool
}

// Fits dice si lo que se sabe que ocupa cabe.
func (a AccountSize) Fits() bool { return !a.Limited || a.Known <= a.Free }

// Text lo dice en una frase.
func (a AccountSize) Text() string {
	out := fmt.Sprintf("%d %s que ocupan %s", a.Repos, pluralWord(a.Repos, "repositorio", "repositorios"), quota.Size(a.Known))
	if a.Unknown > 0 {
		out += fmt.Sprintf(" (más %d sin tamaño conocido)", a.Unknown)
	}
	if a.Limited {
		out += ". Quedan libres " + quota.Size(max(a.Free, 0))
	}
	return out + "."
}

func chosen(items []store.AccountImportRepo, ids []uuid.UUID) []store.AccountImportRepo {
	want := map[uuid.UUID]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var out []store.AccountImportRepo
	for _, it := range items {
		if want[it.ID] {
			out = append(out, it)
		}
	}
	return out
}

// checkChoice valida lo elegido de una tanda sin empezar y dice cuánto ocupa. No escribe nada.
func (s *Service) checkChoice(ctx context.Context, c accounts.Caller, id uuid.UUID, in AccountChoice) (store.AccountImport, []string, []store.AccountImportRepo, AccountSize, error) {
	var size AccountSize
	b, err := s.loadBatch(ctx, c, id)
	if err != nil {
		return b, nil, nil, size, err
	}
	org, err := s.Q.GetOrg(ctx, b.OrgID)
	if err != nil {
		return b, nil, nil, size, err
	}
	if err := s.mayBatch(ctx, c, org); err != nil {
		return b, nil, nil, size, err
	}
	if b.State != BatchDraft {
		return b, nil, nil, size, conflict("Esa lista ya se usó: vuelve a pedirla.")
	}
	if token, err := s.batchToken(b); err != nil || b.HadToken && token == "" {
		return b, nil, nil, size, conflict("Pasó más de una hora y el token se borró: vuelve a pedir la lista.")
	}
	switch in.Visibility {
	case authz.VisPrivate, authz.VisInternal, authz.VisPublic:
	default:
		return b, nil, nil, size, invalid("Elige la visibilidad máxima.")
	}
	pieces, err := normPieces(in.Pieces, TargetNew)
	if err != nil {
		return b, nil, nil, size, err
	}
	items, err := s.Q.ListAccountImportRepos(ctx, b.ID)
	if err != nil {
		return b, nil, nil, size, err
	}
	picked := chosen(items, in.Selected)
	if len(picked) == 0 {
		return b, nil, nil, size, invalid("Elige al menos un repositorio.")
	}
	size.Repos = len(picked)
	for _, it := range picked {
		if it.SizeBytes == nil {
			size.Unknown++
		} else {
			size.Known += *it.SizeBytes
		}
	}
	if s.Space != nil {
		if size.Free, size.Limited, err = s.Space.Free(ctx, org.ID); err != nil {
			return b, nil, nil, size, err
		}
	}
	if !size.Fits() {
		return b, nil, nil, size, conflict("No cabe: %s Elige menos o haz sitio en Ajustes → Espacio.", size.Text())
	}
	return b, pieces, picked, size, nil
}

// SizeAccount dice cuánto ocupará lo elegido y si cabe, antes de empezar.
func (s *Service) SizeAccount(ctx context.Context, c accounts.Caller, id uuid.UUID, in AccountChoice) (AccountSize, error) {
	_, _, _, size, err := s.checkChoice(ctx, c, id, in)
	return size, err
}

// StartAccount pone en la cola la tanda con lo elegido.
func (s *Service) StartAccount(ctx context.Context, c accounts.Caller, id uuid.UUID, in AccountChoice) (store.AccountImport, error) {
	b, pieces, picked, _, err := s.checkChoice(ctx, c, id, in)
	if err != nil {
		return b, err
	}
	if s.EnqueueAccount == nil {
		return b, errors.New("la cola de trabajos no está conectada")
	}
	var expires pgtype.Timestamptz
	if b.TokenSealed != nil {
		expires = pgtype.Timestamptz{Time: s.now().Add(tokenTTL), Valid: true}
	}
	ids := make([]uuid.UUID, len(picked))
	for i, it := range picked {
		ids[i] = it.ID
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return b, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", b.OrgID.String()); err != nil {
		return b, err
	}
	q := store.New(tx)
	row, err := q.StartAccountImport(ctx, store.StartAccountImportParams{ID: b.ID, Visibility: in.Visibility, Pieces: pieces,
		IncludeClosed: in.IncludeClosed, TokenExpiresAt: expires})
	switch {
	case isUnique(err):
		return b, conflict("Ya tienes una cuenta trayéndose: espera a que termine o cancélala.")
	case errors.Is(err, pgx.ErrNoRows):
		return b, conflict("Esa lista ya se usó: vuelve a pedirla.")
	case err != nil:
		return b, err
	}
	if _, err := q.SelectAccountImportRepos(ctx, store.SelectAccountImportReposParams{BatchID: b.ID, Ids: ids}); err != nil {
		return b, err
	}
	if err := audit.Write(ctx, q, audit.Event{OrgID: &row.OrgID, Action: ActBatchStarted, ResourceKind: "account_import", ResourceID: row.ID.String(), IP: c.IP,
		Detail: map[string]any{"origen": row.Provider + ":" + row.Account, "repositorios": len(ids), "visibilidad": row.Visibility, "con_token": row.TokenSealed != nil}}.By(c.Actor)); err != nil {
		return b, err
	}
	if err := s.EnqueueAccount(ctx, tx, row.ID); err != nil {
		return b, fmt.Errorf("no se pudo poner la tanda en la cola: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return b, err
	}
	return row, nil
}

// ---- cancelar y reanudar ----

// CancelAccount cancela lo que falte. Lo ya traído se queda.
func (s *Service) CancelAccount(ctx context.Context, c accounts.Caller, id uuid.UUID) error {
	b, err := s.loadBatch(ctx, c, id)
	if err != nil {
		return err
	}
	if b.State == BatchDraft {
		_, err := s.Q.DeleteDraftAccountImport(ctx, b.ID)
		return err
	}
	if b.State != BatchRunning {
		return conflict("Esa tanda ya terminó.")
	}
	items, err := s.Q.ListAccountImportRepos(ctx, b.ID)
	if err != nil {
		return err
	}
	n, err := s.Q.FinishAccountImport(ctx, store.FinishAccountImportParams{ID: b.ID, State: BatchCanceled, Detail: "Cancelada. Lo ya traído se queda."})
	if err != nil {
		return err
	}
	if n == 0 {
		return conflict("Esa tanda ya terminó.")
	}
	if err := s.Q.CancelAccountImportRepos(ctx, b.ID); err != nil {
		return err
	}
	for _, it := range items {
		if it.State != ItemRunning || it.MigrationID == nil {
			continue
		}
		var ae *accounts.Error
		if err := s.Cancel(ctx, c, *it.MigrationID); err != nil && !errors.As(err, &ae) {
			slog.WarnContext(ctx, "traer cuenta: no se pudo cancelar la migración en marcha", "tanda", b.ID, "migración", *it.MigrationID, "error", err)
		}
	}
	_ = audit.Record(ctx, s.Q, audit.Event{OrgID: &b.OrgID, Action: ActBatchCanceled, ResourceKind: "account_import", ResourceID: b.ID.String(), IP: c.IP}.By(c.Actor))
	return nil
}

// ResumeAccount vuelve a poner en la cola los repositorios fallidos y cancelados de una tanda terminada. El token se borró al
// terminar: si la tanda se pidió con uno, hay que pegarlo otra vez.
func (s *Service) ResumeAccount(ctx context.Context, c accounts.Caller, id uuid.UUID, token string) error {
	b, err := s.loadBatch(ctx, c, id)
	if err != nil {
		return err
	}
	org, err := s.Q.GetOrg(ctx, b.OrgID)
	if err != nil {
		return err
	}
	if err := s.mayBatch(ctx, c, org); err != nil {
		return err
	}
	if b.State != BatchDone && b.State != BatchCanceled {
		return conflict("Solo se reanuda una tanda que ya terminó.")
	}
	if s.EnqueueAccount == nil {
		return errors.New("la cola de trabajos no está conectada")
	}
	if token, err = cleanToken(token); err != nil {
		return err
	}
	if b.HadToken && token == "" {
		return invalid("Pega el token otra vez: se borró al terminar.")
	}
	var sealed []byte
	var expires pgtype.Timestamptz
	if token != "" {
		if sealed, err = s.sealBatch(b.ID, token); err != nil {
			return err
		}
		expires = pgtype.Timestamptz{Time: s.now().Add(tokenTTL), Valid: true}
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", b.OrgID.String()); err != nil {
		return err
	}
	q := store.New(tx)
	_, err = q.ResumeAccountImport(ctx, store.ResumeAccountImportParams{ID: b.ID, TokenSealed: sealed, TokenExpiresAt: expires})
	switch {
	case isUnique(err):
		return conflict("Ya tienes una cuenta trayéndose: espera a que termine o cancélala.")
	case errors.Is(err, pgx.ErrNoRows):
		return conflict("Solo se reanuda una tanda que ya terminó.")
	case err != nil:
		return err
	}
	n, err := q.RetryAccountImportRepos(ctx, b.ID)
	if err != nil {
		return err
	}
	if n == 0 {
		return conflict("No queda nada por reanudar.")
	}
	if err := audit.Write(ctx, q, audit.Event{OrgID: &b.OrgID, Action: ActBatchResumed, ResourceKind: "account_import", ResourceID: b.ID.String(), IP: c.IP,
		Detail: map[string]any{"repositorios": n}}.By(c.Actor)); err != nil {
		return err
	}
	if err := s.EnqueueAccount(ctx, tx, b.ID); err != nil {
		return fmt.Errorf("no se pudo poner la tanda en la cola: %w", err)
	}
	return tx.Commit(ctx)
}

// ---- el trabajo ----

// endBatch cierra la tanda; why, si no está vacío, es el fallo de todo lo que faltaba.
func (s *Service) endBatch(ctx context.Context, b store.AccountImport, why string) error {
	if why != "" {
		if err := s.Q.FailAccountImportRepos(ctx, store.FailAccountImportReposParams{BatchID: b.ID, Error: why}); err != nil {
			return err
		}
	}
	items, err := s.Q.ListAccountImportRepos(ctx, b.ID)
	if err != nil {
		return err
	}
	var done, failed, canceled int
	for _, it := range items {
		if !it.Selected {
			continue
		}
		switch it.State {
		case ItemDone:
			done++
		case ItemFailed:
			failed++
		case ItemCanceled:
			canceled++
		}
	}
	detail := fmt.Sprintf("Terminada. Traídos: %d. Fallidos: %d. Cancelados: %d.", done, failed, canceled)
	if why != "" {
		detail = why + " " + detail
	}
	n, err := s.Q.FinishAccountImport(ctx, store.FinishAccountImportParams{ID: b.ID, State: BatchDone, Detail: detail})
	if err != nil || n == 0 {
		return err
	}
	_ = audit.Record(ctx, s.Q, audit.Event{OrgID: &b.OrgID, Action: ActBatchFinished, ResourceKind: "account_import", ResourceID: b.ID.String(),
		Detail: map[string]any{"traídos": done, "fallidos": failed, "cancelados": canceled}})
	return nil
}

// RunAccount adelanta una tanda: trae los repositorios de uno en uno. Devuelve cuánto esperar antes de volver a llamarla (cero:
// terminó) y un error cuando conviene reintentar. `final` es el último intento que concede la cola.
func (s *Service) RunAccount(ctx context.Context, id uuid.UUID, final bool) (time.Duration, error) {
	b, err := s.Q.GetAccountImport(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil || b.State != BatchRunning {
		return 0, err
	}
	wait, err := s.advanceAccount(ctx, b)
	if err != nil && final {
		slog.ErrorContext(ctx, "traer cuenta: la tanda se cierra tras el último intento", "tanda", b.ID, "error", motivo.Limpio(err.Error()))
		return 0, s.endBatch(context.WithoutCancel(ctx), b, "Falló algo en jighub. Reanúdala en un momento.")
	}
	return wait, err
}

func (s *Service) advanceAccount(ctx context.Context, b store.AccountImport) (time.Duration, error) {
	switch {
	case s.Off:
		return 0, s.endBatch(ctx, b, Soon)
	case !onboarding.GitImportOpen():
		return 0, s.endBatch(ctx, b, onboarding.GitImportSoon)
	case authz.DiskFull():
		return batchBusy, nil
	case b.RequestedBy == nil:
		return 0, s.endBatch(ctx, b, "La cuenta que la pidió ya no existe.")
	}
	u, err := s.Q.GetUser(ctx, *b.RequestedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, s.endBatch(ctx, b, "La cuenta que la pidió ya no existe.")
	}
	if err != nil {
		return 0, err
	}
	actor := authz.ActorOf(u)
	reach, err := authz.CheckReachJigd(ctx, actor)
	if err != nil {
		return 0, err
	}
	if !reach {
		return 0, s.endBatch(ctx, b, onboarding.CreationClosedMessage)
	}
	ctx = authz.WithActor(ctx, func() authz.Actor { return actor })
	org, err := s.Q.GetOrg(ctx, b.OrgID)
	if err != nil {
		return 0, err
	}
	c := accounts.Caller{Actor: actor}
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		// Antes de cada repositorio se vuelve a mirar que nadie haya cancelado.
		cur, err := s.Q.GetAccountImport(ctx, b.ID)
		if err != nil {
			return 0, err
		}
		if cur.State != BatchRunning {
			return 0, nil
		}
		b = cur
		it, err := s.Q.NextAccountImportRepo(ctx, b.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, s.endBatch(ctx, b, "")
		}
		if err != nil {
			return 0, err
		}
		var wait time.Duration
		var why string
		if it.State == ItemRunning {
			wait, why, err = s.followItem(ctx, it) // solo mira: la migración en marcha comprueba su propio permiso
		} else {
			// Antes de pedir otro se vuelve a mirar el permiso.
			if err := s.Authz.Recheck(ctx, b.RequestedBy, authz.OrgProjectCreate, authz.OrgRes(b.OrgID)); err != nil {
				if errors.Is(err, authz.ErrRevoked) {
					return 0, s.endBatch(ctx, b, err.Error())
				}
				return 0, err
			}
			wait, why, err = s.startItem(ctx, c, b, org, it)
		}
		if err != nil {
			return 0, err
		}
		if wait > 0 {
			if err := s.Q.SetAccountImportDetail(ctx, store.SetAccountImportDetailParams{ID: b.ID, Detail: why}); err != nil {
				return 0, err
			}
			return min(wait, batchSnooze), nil
		}
	}
}

func (s *Service) setItem(ctx context.Context, it store.AccountImportRepo, state string, migration *uuid.UUID, why string) error {
	return s.Q.SetAccountImportRepo(ctx, store.SetAccountImportRepoParams{ID: it.ID, State: state, MigrationID: migration, Error: motivo.Limpio(why)})
}

// followItem mira la migración del repositorio en marcha.
func (s *Service) followItem(ctx context.Context, it store.AccountImportRepo) (time.Duration, string, error) {
	if it.MigrationID == nil {
		return 0, "", s.setItem(ctx, it, ItemPending, nil, "")
	}
	m, err := s.Q.GetMigration(ctx, *it.MigrationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, "", s.setItem(ctx, it, ItemPending, nil, "")
	}
	if err != nil {
		return 0, "", err
	}
	switch {
	case Live(m.State):
		return batchPoll, "Trayendo " + it.Path, nil
	case m.State == StDone:
		return 0, "", s.setItem(ctx, it, ItemDone, it.MigrationID, "")
	case m.State == StCanceled:
		return 0, "", s.setItem(ctx, it, ItemCanceled, it.MigrationID, "")
	}
	return 0, "", s.setItem(ctx, it, ItemFailed, it.MigrationID, m.Error)
}

func visibilityRank(v string) int {
	switch v {
	case authz.VisPublic:
		return 2
	case authz.VisInternal:
		return 1
	}
	return 0 // privado, y también lo que no se conozca
}

// importVisibility es la visibilidad con la que entra un repositorio: la menor de las del origen y el máximo elegido, rebajada
// hasta que la organización la admita.
func (s *Service) importVisibility(ctx context.Context, org store.Organization, seen ...string) (string, error) {
	top := 2
	for _, v := range seen {
		top = min(top, visibilityRank(v))
	}
	rules, err := accounts.RulesOfOrg(ctx, s.Q, org.ID)
	if err != nil {
		return "", err
	}
	for _, v := range []string{authz.VisPublic, authz.VisInternal} {
		if visibilityRank(v) <= top && accounts.CheckOrgAllows(org, v) == nil && accounts.VisibilityAllowed(rules, v) {
			return v, nil
		}
	}
	return authz.VisPrivate, nil
}

// startItem pide la migración del repositorio. Devuelve una espera si hay que volver más tarde; un fallo del repositorio queda
// anotado en él y no es un error de la tanda.
func (s *Service) startItem(ctx context.Context, c accounts.Caller, b store.AccountImport, org store.Organization, it store.AccountImportRepo) (time.Duration, string, error) {
	fail := func(err error) (time.Duration, string, error) {
		if ctx.Err() != nil {
			return 0, "", ctx.Err()
		}
		return 0, "", s.setItem(ctx, it, ItemFailed, it.MigrationID, oneLine(issueimport.Reason(err)))
	}
	token, err := s.batchToken(b)
	if err != nil || b.HadToken && token == "" {
		return 0, "", s.endBatch(ctx, b, "El token se borró (dura 24 horas). Reanuda con un token nuevo.")
	}
	idle, err := s.idle(ctx, *b.RequestedBy)
	if err != nil {
		return 0, "", err
	}
	if !idle {
		return batchBusy, "Esperando a que termine otra migración o importación tuya.", nil
	}
	// Lo que ya se había pedido para este repositorio (una reanudación).
	var project *store.Project
	if it.MigrationID != nil {
		m, err := s.Q.GetMigration(ctx, *it.MigrationID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return 0, "", err
		case Live(m.State) || m.State == StDone:
			return 0, "", s.setItem(ctx, it, ItemRunning, it.MigrationID, "")
		case m.State == StFailed:
			if _, err := s.Resume(ctx, c, m.ID, token); err != nil {
				return fail(err)
			}
			return 0, "", s.setItem(ctx, it, ItemRunning, it.MigrationID, "")
		case m.ProjectID != nil: // cancelada con el proyecto ya creado: se sigue sobre él
			p, err := s.Q.GetProjectByID(ctx, *m.ProjectID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return 0, "", err
			}
			if err == nil {
				project = &p
			}
		}
	}
	source, err := s.sourceKey(b, it.Path, token)
	if err != nil {
		return fail(err)
	}
	// Si el trabajo cayó entre pedir la migración y anotarla, se adopta en vez de pedir otra.
	if it.MigrationID == nil {
		m, err := s.Q.FindMigrationSince(ctx, store.FindMigrationSinceParams{OrgID: b.OrgID, Slug: it.Name, Source: source, RequestedBy: b.RequestedBy, Since: b.CreatedAt})
		if err == nil {
			return 0, "", s.setItem(ctx, it, ItemRunning, &m.ID, "")
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return 0, "", err
		}
	}
	now, err := s.originVisibility(ctx, b, it.Path, token)
	if err != nil {
		var rl *issueimport.RateLimitError
		if errors.As(err, &rl) {
			return max(rl.Reset.Sub(s.now()), batchBusy), "Límite de peticiones del origen: sigue sola.", nil
		}
		return fail(err)
	}
	vis, err := s.importVisibility(ctx, org, b.Visibility, it.Visibility, now)
	if err != nil {
		return 0, "", err
	}
	req := StartRequest{Provider: b.Provider, Repo: it.Path, Server: b.Server, Token: token, Org: org, Target: TargetNew, Name: it.Name,
		Description: it.Description, Visibility: vis, Pieces: b.Pieces, IncludeClosed: b.IncludeClosed}
	if project != nil {
		var rest []string
		for _, p := range b.Pieces {
			if p != PieceCode {
				rest = append(rest, p)
			}
		}
		req.Target, req.Project, req.Pieces = TargetExisting, project, rest
		if len(rest) == 0 {
			return 0, "", s.setItem(ctx, it, ItemDone, it.MigrationID, "")
		}
	}
	m, err := s.Start(ctx, c, req)
	var ae *accounts.Error
	switch {
	case err == nil:
		return 0, "", s.setItem(ctx, it, ItemRunning, &m.ID, "")
	case errors.As(err, &ae) && ae.Kind == accounts.KindRate:
		return max(ae.Retry, batchBusy), ae.Msg + " Los que faltan esperan y siguen solos.", nil
	case errors.As(err, &ae) && ae.Msg == oneAtATime:
		return batchBusy, ae.Msg, nil
	}
	return fail(err)
}

// idle dice si la persona no tiene ahora otra migración o importación en marcha.
func (s *Service) idle(ctx context.Context, user uuid.UUID) (bool, error) {
	busy, err := s.Busy(ctx, user)
	if err != nil || busy {
		return false, err
	}
	return s.IssueMgr == nil || !s.IssueMgr.Busy(user), nil
}
