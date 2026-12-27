package onboarding

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/gitsandbox"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/textos"
)

// Las etiquetas del espejo saliente: cada versión publicada del tronco principal deja en el destino una etiqueta ligera (solo su
// nombre y la confirmación de su @N), sin forzar nunca. Las de borradores y versiones retiradas no salen. Las publicadas antes
// de tags_since (antes de crear el envío, o de que hubiera etiquetas) solo salen si se pide: allí pueden disparar
// automatizaciones. Para saber qué
// confirmación del destino es cada @N se trae de él la rama sin archivos ni carpetas: la que jig dice (`git_index`) si está allí
// y, si las claves tapadas cambiaron los nombres, la que lleva ese «Jig-Tx».

// Motivos por los que una etiqueta no se puso. Se guardan así y la pantalla los traduce.
const (
	TagExists   = "ya_existe"        // el destino tiene esa etiqueta en otra confirmación
	TagRefused  = "rechazada"        // el destino no la aceptó
	TagTrunk    = "otro_tronco"      // versión de un tronco que no se envía
	TagNoCommit = "sin_confirmacion" // no se supo qué confirmación es su @N
	TagBadName  = "nombre_git"       // git no admite el nombre
	TagSecret   = "nombre_clave"     // el nombre parece una clave
	TagBranch   = "rama_cambiada"    // la rama del destino ya no termina en lo enviado
)

// SkippedTag es una versión publicada cuya etiqueta no está en el destino. Here y There son la confirmación que le toca y la
// que el destino tiene con ese nombre.
type SkippedTag struct {
	Tag   string `json:"tag"`
	Why   string `json:"why"`
	Here  string `json:"here,omitempty"`
	There string `json:"there,omitempty"`
}

// SkippedTags son las etiquetas que el envío no pudo poner.
func SkippedTags(m store.ProjectPushMirror) []SkippedTag {
	var out []SkippedTag
	_ = json.Unmarshal(m.TagsSkipped, &out)
	return out
}

// ShownSkippedTags es cuántas etiquetas sin poner se enseñan, en la pantalla y en la API; del resto, solo cuántas son.
const ShownSkippedTags = 20

// Reason dice por qué la versión no tiene su etiqueta en el destino, en el idioma de ctx.
func (t SkippedTag) Reason(ctx context.Context) string {
	short := func(sha string) string { return sha[:min(len(sha), 10)] }
	switch t.Why {
	case TagExists:
		if t.Here == "" || t.There == "" {
			return textos.EntregaBEtiquetaYaExiste.T(ctx)
		}
		return textos.EntregaBEtiquetaExiste.T(ctx, short(t.There), short(t.Here))
	case TagRefused:
		return textos.EntregaBEtiquetaRechazada.T(ctx)
	case TagTrunk:
		return textos.EntregaBEtiquetaOtroTronco.T(ctx)
	case TagBadName:
		return textos.EntregaBEtiquetaNombreGit.T(ctx)
	case TagSecret:
		return textos.EntregaBEtiquetaNombreClave.T(ctx)
	case TagBranch:
		return textos.EntregaBEtiquetaRama.T(ctx)
	}
	return textos.EntregaBEtiquetaSinCommit.T(ctx)
}

// tagState es lo que queda anotado tras mirar las etiquetas.
type tagState struct {
	seen    []string
	skipped []SkippedTag
	sent    []string // las puestas en este envío
}

func (t *tagState) done(tag string) {
	t.skipped = slices.DeleteFunc(t.skipped, func(x SkippedTag) bool { return x.Tag == tag })
	if !slices.Contains(t.seen, tag) {
		t.seen = append(t.seen, tag)
	}
}

func (t *tagState) skip(x SkippedTag) {
	t.done(x.Tag)
	t.skipped = append(t.skipped, x)
}

// gitTagName: el nombre de una versión ya es de letras, cifras, punto, guion y guion bajo; git además no admite estos.
func gitTagName(tag string) bool {
	return !strings.Contains(tag, "..") && !strings.HasSuffix(tag, ".") && !strings.HasSuffix(tag, ".lock")
}

// tagsDue dice si hay versiones publicadas, ya cubiertas por lo enviado, de las que aún no se miró la etiqueta.
func (s *Service) tagsDue(ctx context.Context, m store.ProjectPushMirror) (bool, error) {
	if m.LastTx == 0 || m.LastHead == "" {
		return false, nil
	}
	// Nunca nil: en la consulta sería NULL y no saldría ninguna.
	rows, err := s.Q.ListPushTagReleases(ctx, store.ListPushTagReleasesParams{ProjectID: m.ProjectID, SentTx: m.LastTx, Seen: append([]string{}, m.TagsSeen...), Again: []string{}, Since: m.TagsSince})
	return len(rows) > 0, err
}

// EarlierReleases son las versiones publicadas cuya etiqueta no se pone sola en ese destino; sin destino (nil), las que ya hay.
func (s *Service) EarlierReleases(ctx context.Context, projectID uuid.UUID, m *store.ProjectPushMirror) (int, error) {
	since := pgtype.Timestamptz{Time: time.Now(), Valid: true}
	if m != nil {
		since = m.TagsSince
	}
	n, err := s.Q.CountEarlierPushTags(ctx, store.CountEarlierPushTagsParams{ProjectID: projectID, Since: since})
	return int(n), err
}

// TagEarlierReleases pide las etiquetas también de lo publicado antes. Puede disparar automatizaciones en el destino, así que
// es de quien puede configurar el envío, con su sesión.
func (s *Service) TagEarlierReleases(ctx context.Context, c accounts.Caller, p store.Project) error {
	if err := s.PushMirrorsHere(ctx); err != nil {
		return err
	}
	m, err := s.loadPush(ctx, c, p)
	if err != nil {
		return err
	}
	if err := s.pushOwner(ctx, c, p); err != nil {
		return err
	}
	if c.Actor.Token != nil {
		return forbiddenB(textos.EntregaBEnvioConSesion)
	}
	if err := s.mayPush(ctx, p); err != nil {
		return err
	}
	if m.OrgID != p.OrgID {
		return conflictB(textos.EntregaBEnvioTraspasado)
	}
	if m.Status != MirrorActive {
		return conflictB(textos.EntregaBEnvioParado)
	}
	if s.EnqueuePushMirror == nil {
		return errors.New("la cola de trabajos no está conectada") // idioma: no (fallo interno, va a registros)
	}
	keep, back, err := s.spendDaily(ctx, c.Actor.ID)
	if err != nil {
		return err
	}
	defer back()
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", p.OrgID.String()); err != nil {
		return err
	}
	q := store.New(tx)
	if err := q.PushMirrorTagEarlier(ctx, m.ID); err != nil {
		return err
	}
	if err := s.mirrorAudit(ctx, q, &c, p, ActPushRetried, map[string]any{"destino": m.Url, "etiquetas_anteriores": true}); err != nil {
		return err
	}
	if err := s.EnqueuePushMirror(ctx, tx, m.ID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	keep()
	return nil
}

// sendTags pone en el destino las etiquetas que faltan de las versiones publicadas que llegan hasta @tx, cuya confirmación allí
// es head. Las que chocaron o encontraron la rama cambiada se vuelven a mirar en cada envío; con manual, todas las que no se
// pusieron. Da lo que hay que
// anotar (nil: nada que mirar), también cuando falla a medias. Sus fallos nunca paran el envío del código: se reintentan.
func (s *Service) sendTags(ctx context.Context, tr *transport, u *url.URL, token string, m store.ProjectPushMirror, p store.Project, head string, tx int64, manual bool) (*tagState, error) {
	st := &tagState{seen: slices.Clone(m.TagsSeen), skipped: SkippedTags(m)}
	again, here := []string{}, map[string]string{}
	for _, x := range st.skipped {
		if manual || x.Why == TagExists || x.Why == TagBranch {
			again = append(again, x.Tag)
		}
		if x.Why == TagExists {
			here[x.Tag] = x.Here
		}
	}
	rows, err := s.Q.ListPushTagReleases(ctx, store.ListPushTagReleasesParams{ProjectID: m.ProjectID, SentTx: tx, Seen: append([]string{}, m.TagsSeen...), Again: again, Since: m.TagsSince})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 && len(again) == 0 {
		return nil, nil
	}
	if len(rows) < 100 { // caben todas: lo que se iba a mirar otra vez y no salió está retirado
		st.skipped = slices.DeleteFunc(st.skipped, func(x SkippedTag) bool {
			return slices.Contains(again, x.Tag) && !slices.ContainsFunc(rows, func(r store.ListPushTagReleasesRow) bool { return r.Tag == x.Tag })
		})
	}
	var want []store.ListPushTagReleasesRow
	for _, r := range rows {
		switch {
		case r.Trunk != "principal":
			st.skip(SkippedTag{Tag: r.Tag, Why: TagTrunk})
		case !gitTagName(r.Tag):
			st.skip(SkippedTag{Tag: r.Tag, Why: TagBadName})
		case tapado.Texto(r.Tag) != r.Tag:
			st.skip(SkippedTag{Tag: r.Tag, Why: TagSecret})
		default:
			want = append(want, r)
		}
	}
	if len(want) == 0 {
		return st, nil
	}
	dir := filepath.Join(s.WorkDir, "importaciones", pushDirPrefix+uuid.NewString()+".git")
	defer os.RemoveAll(dir)
	if err := newPushRepo(ctx, dir); err != nil {
		return st, err
	}
	names := make([]string, len(want))
	for i, r := range want {
		names[i] = r.Tag
	}
	there, err := remoteTags(ctx, dir, tr, u, token, names)
	if err != nil {
		return st, err
	}
	var rest []store.ListPushTagReleasesRow
	for _, r := range want {
		switch at, mine := there[r.Tag], here[r.Tag]; {
		case mine != "" && at == mine:
			st.done(r.Tag)
		case mine != "" && at != "":
			st.skip(SkippedTag{Tag: r.Tag, Why: TagExists, Here: mine, There: at})
		default:
			rest = append(rest, r)
		}
	}
	if len(rest) == 0 {
		return st, nil
	}
	now, err := s.fetchBranch(ctx, dir, tr, u, token, m.Branch, 2*s.pushLimit(), "--filter=tree:0")
	if err != nil {
		return st, err
	}
	if now != head {
		for _, r := range rest {
			st.skip(SkippedTag{Tag: r.Tag, Why: TagBranch})
		}
		return st, nil
	}
	commitOf, err := s.commitsByTx(ctx, dir, p)
	if err != nil {
		return st, err
	}
	var refs []string
	send := map[string]string{} // etiqueta → confirmación
	for _, r := range rest {
		sha, err := commitOf(r.Tx)
		if err != nil {
			return st, err
		}
		switch at := there[r.Tag]; {
		case sha == "":
			st.skip(SkippedTag{Tag: r.Tag, Why: TagNoCommit})
		case at == sha:
			st.done(r.Tag)
		case at != "":
			st.skip(SkippedTag{Tag: r.Tag, Why: TagExists, Here: sha, There: at})
		default:
			send[r.Tag] = sha
			refs = append(refs, sha+":refs/tags/"+r.Tag)
		}
	}
	if len(refs) == 0 {
		return st, nil
	}
	// Apagado, parado o cambiado mientras se preparaba: no sale nada.
	row, err := s.Q.GetPushMirror(ctx, m.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return st, err
	}
	if row.Status != MirrorActive || row.Url != m.Url || row.Branch != m.Branch {
		return st, nil
	}
	return st, pushTagRefs(ctx, dir, tr, u, token, refs, send, st)
}

// commitsByTx da la confirmación del destino (ya traída a dir) que corresponde a cada @N; vacía si no se sabe.
func (s *Service) commitsByTx(ctx context.Context, dir string, p store.Project) (func(int64) (string, error), error) {
	log, err := gitRun(ctx, dir, nil, "", "log", "--format=%H%x09%(trailers:key=Jig-Tx,valueonly,separator=%x2C)", destRef)
	if err != nil {
		return nil, err
	}
	there, byTrailer := map[string]bool{}, map[string][]string{}
	for _, line := range strings.Split(log, "\n") {
		sha, trailer, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		there[sha] = true
		// jig pone el suyo al final del mensaje.
		if i := strings.LastIndex(trailer, ","); i >= 0 {
			trailer = trailer[i+1:]
		}
		if trailer = strings.TrimSpace(trailer); trailer != "" {
			byTrailer[trailer] = append(byTrailer[trailer], sha)
		}
	}
	return func(tx int64) (string, error) {
		list, err := s.JD.GitCommits(ctx, p.JigdProject, uint64(tx), uint64(tx))
		if err != nil {
			return "", pushJigd(err)
		}
		for _, c := range list {
			if c.Tx == uint64(tx) && c.Commit != nil && there[*c.Commit] {
				return *c.Commit, nil
			}
		}
		if found := byTrailer["@"+strconv.FormatInt(tx, 10)]; len(found) == 1 {
			return found[0], nil
		}
		return "", nil
	}, nil
}

// remoteTags da la confirmación a la que apunta en el destino cada una de las etiquetas pedidas que existe.
func remoteTags(ctx context.Context, dir string, tr *transport, u *url.URL, token string, tags []string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, pushTimeout)
	defer cancel()
	args := append(slices.Clone(tr.args), "ls-remote", "--quiet", "--", Remote(u))
	for _, t := range tags {
		args = append(args, "refs/tags/"+t, "refs/tags/"+t+"^{}")
	}
	cmd := gitsandbox.Command(ctx, dir, args...)
	cmd.Env = tr.env
	out, errOut := gitsandbox.NewTail(256<<10), gitsandbox.NewTail(16<<10)
	cmd.Stdout, cmd.Stderr = out, errOut
	if err := cmd.Run(); err != nil {
		return nil, tagTransportFailure(ctx, tr, u, redact(errOut.String(), token), "git-upload-pack")
	}
	direct, peeled := map[string]string{}, map[string]string{}
	for _, line := range strings.Split(out.String(), "\n") {
		sha, ref, ok := strings.Cut(line, "\t")
		name, isTag := strings.CutPrefix(ref, "refs/tags/")
		if !ok || !isTag || !commitRe.MatchString(sha) {
			continue
		}
		if base, ann := strings.CutSuffix(name, "^{}"); ann { // una etiqueta anotada: vale su confirmación
			peeled[base] = sha
		} else {
			direct[name] = sha
		}
	}
	for name, sha := range peeled {
		direct[name] = sha
	}
	return direct, nil
}

// pushTagRefs empuja las etiquetas sin forzar y anota en st lo que el destino contestó de cada una.
func pushTagRefs(ctx context.Context, dir string, tr *transport, u *url.URL, token string, refs []string, send map[string]string, st *tagState) error {
	ctx, cancel := context.WithTimeout(ctx, pushTimeout)
	defer cancel()
	args := append(slices.Clone(tr.args), "-c", "core.hooksPath=/dev/null", "push", "--porcelain", "--no-verify", "--no-follow-tags", "--", Remote(u))
	cmd := gitsandbox.Command(ctx, dir, append(args, refs...)...)
	cmd.Env = tr.env
	out, errOut := gitsandbox.NewTail(64<<10), gitsandbox.NewTail(16<<10)
	cmd.Stdout, cmd.Stderr = out, errOut
	runErr := cmd.Run()
	answered := 0
	busy := false
	for _, line := range strings.Split(out.String(), "\n") {
		// «<marca>\t<origen>:<destino>\t<resumen>»
		flag, rest, ok := strings.Cut(line, "\t")
		spec, summary, _ := strings.Cut(rest, "\t")
		_, ref, _ := strings.Cut(spec, ":")
		tag, isTag := strings.CutPrefix(ref, "refs/tags/")
		if !ok || !isTag || send[tag] == "" {
			continue
		}
		answered++
		switch low := strings.ToLower(summary); {
		case flag == "*":
			st.done(tag)
			st.sent = append(st.sent, tag)
		case flag == "=":
			st.done(tag)
		case flag != "!":
			answered--
		case strings.Contains(low, "already exists"): // idioma: no (lo que dice git)
			st.skip(SkippedTag{Tag: tag, Why: TagExists, Here: send[tag]})
		case strings.Contains(low, "lock") || strings.Contains(low, "unpacker"): // idioma: no (lo que dice git); se reintenta
			busy = true
		default:
			st.skip(SkippedTag{Tag: tag, Why: TagRefused})
		}
	}
	if answered == len(send) && !busy {
		return nil
	}
	if runErr == nil && !busy {
		return nil
	}
	return tagTransportFailure(ctx, tr, u, redact(out.String()+"\n"+errOut.String(), token), "git-receive-pack")
}

// tagTransportFailure traduce un fallo al hablar con el destino. Nunca es permanente: el código ya se envió.
func tagTransportFailure(ctx context.Context, tr *transport, u *url.URL, text, service string) error {
	var f *Failure
	switch {
	case tr.blocked():
		f = blockedFailure()
	case ctx.Err() != nil:
		f = &Failure{Code: CodeNetwork, Msg: "El envío tardó demasiado y se detuvo. Se vuelve a probar solo."} // idioma: no (se guarda; al pintarlo, textos.EntregaBEnvioGuardado y EntregaEGuardado)
	default:
		if f = tr.moved(ctx, text, service); f == nil {
			f = classifyPush(text, u)
		}
	}
	return softFailure(f)
}

// softFailure quita a un fallo lo permanente.
func softFailure(err error) error {
	var f *Failure
	if !errors.As(err, &f) {
		return err
	}
	soft := *f
	soft.Permanent = false
	return &soft
}
