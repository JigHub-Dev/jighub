package issues

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Lo que escribe jighub en el tronco (unir una propuesta, aplicar una sugerencia, las copias de prueba) no se analiza: su mensaje
// lleva títulos, nombres y rutas de cualquiera, y un `fixes #N` ahí no lo pidió quien manda. Cierra solo lo que confirmó quien
// unió. Se reconoce porque jighub lo apuntó (change_marks) antes de pedírselo a jig, así que el vigilante lo encuentra aunque el
// cambio entre más tarde, por una aprobación de zona.
//
// La marca no es un secreto: una unión retenida enseña su motivo mientras espera. Por eso, si cierra algo, solo la gasta el @N que
// coincida con lo que jighub pidió (ajeno).
var markRe = regexp.MustCompile(`\[jh-([0-9a-f]{12})\]`)

// Confirmado es un issue que quien une dejó marcado para cerrar.
type Confirmado struct {
	Project uuid.UUID `json:"project"`
	Number  int       `json:"number"`
}

// Entra es lo que jighub le pide a jig al unir: con ello se reconoce después el @N.
type Entra struct {
	// Agent es el nombre de la cuenta con cuyo token se pide (por red jig lo toma del token, no de lo que declare quien llama) y
	// Responsible, quien responde por ella en ese token.
	Agent       string `json:"agent,omitempty"`
	Responsible string `json:"responsible,omitempty"`
	// Unión por injerto: el tronco corto y el último @N suyo que entra.
	Trunk string `json:"trunk,omitempty"`
	To    uint64 `json:"to,omitempty"`
	// Unión por `land`: las rutas que se mandan.
	Paths []string `json:"paths,omitempty"`
}

// Motor es lo que se le pregunta a jig sobre un @N antes de dar por suya la marca.
type Motor interface {
	Show(ctx context.Context, project string, tx uint64) (jigd.Show, error)
	Approval(ctx context.Context, project, id string) (jigd.Approval, error)
	DiffStat(ctx context.Context, project string, tx uint64) (jigd.Diff, error)
}

// Marcar apunta un cambio que va a escribir jighub y devuelve la marca que tiene que ir en su motivo. entra solo hace falta si
// closes no está vacío.
func Marcar(ctx context.Context, q store.Querier, project, merger uuid.UUID, proposal int, closes []Confirmado, entra Entra) (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	if closes == nil {
		closes = []Confirmado{}
	}
	raw, err := json.Marshal(closes)
	if err != nil {
		return "", err
	}
	expect, err := json.Marshal(entra)
	if err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)
	err = q.InsertChangeMark(ctx, store.InsertChangeMarkParams{ProjectID: project, Token: token, Proposal: int32(proposal), MergerID: &merger, Closes: raw, Expect: expect})
	if err != nil {
		return "", err
	}
	return "[jh-" + token + "]", nil
}

// Retenida apunta la aprobación de zona que retuvo el cambio de mark: desde ahí solo gasta la marca el @N que entre por ella.
func Retenida(ctx context.Context, q store.Querier, project uuid.UUID, mark, approval string) error {
	m := markRe.FindStringSubmatch(mark)
	if m == nil || approval == "" {
		return nil
	}
	return q.SetChangeMarkApproval(ctx, store.SetChangeMarkApprovalParams{ProjectID: project, Token: m[1], Approval: approval})
}

// errSinDecidir: jig todavía no dice qué @N salió de la aprobación. El escaneo se queda ahí y vuelve en la pasada siguiente.
var errSinDecidir = errors.New("la aprobación todavía no dice con qué @N entró")

// marked dice si el @N r lo escribió jighub y, si es el cambio para el que se apuntó la marca, qué cierra. La marca de jighub es la
// última del motivo; una que ya usó otro @N, o que no es de este cambio, no cierra nada.
func (s *Service) marked(ctx context.Context, proj store.Project, r store.TrunkIndex) ([]Confirmado, bool, error) {
	all := markRe.FindAllStringSubmatch(r.Motive, -1)
	for i := len(all) - 1; i >= 0; i-- {
		row, err := s.q.GetChangeMark(ctx, store.GetChangeMarkParams{ProjectID: proj.ID, Token: all[i][1]})
		if errors.Is(err, pgx.ErrNoRows) {
			continue // no la apuntó jighub
		}
		if err != nil {
			return nil, false, err
		}
		if row.Tx != nil && *row.Tx != r.Tx {
			return nil, true, nil
		}
		var closes []Confirmado
		if err := json.Unmarshal(row.Closes, &closes); err != nil {
			return nil, false, err
		}
		if row.Tx == nil && len(closes) > 0 {
			why, err := s.ajeno(ctx, proj.JigdProject, row, uint64(r.Tx))
			if err != nil {
				return nil, false, err
			}
			if why != "" {
				s.refused(ctx, proj, r, int(row.Proposal), why)
				return nil, true, nil
			}
		}
		row, err = s.q.ClaimChangeMark(ctx, store.ClaimChangeMarkParams{ProjectID: proj.ID, Token: all[i][1], Tx: r.Tx})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, true, nil
		}
		if err != nil {
			return nil, false, err
		}
		closes = nil // una aprobación rechazada entre tanto las deja vacías
		return closes, true, json.Unmarshal(row.Closes, &closes)
	}
	return nil, false, nil
}

// Suya dice si el @tx es el cambio para el que se apuntó la marca row: lo mismo que se mira antes de dejarla cerrar nada.
func Suya(ctx context.Context, q store.Querier, jig Motor, jigdProject string, row store.ChangeMark, tx uint64) (bool, error) {
	why, err := (&Service{q: q, Jig: jig}).ajeno(ctx, jigdProject, row, tx)
	return err == nil && why == "", err
}

// ajeno dice por qué el @tx no es el cambio para el que se apuntó la marca; "" si lo es. Se compara con lo que comprueba jig (la
// cuenta del token, la aprobación, el origen del injerto y las rutas), nunca con el texto del cambio.
func (s *Service) ajeno(ctx context.Context, jigdProject string, row store.ChangeMark, tx uint64) (string, error) {
	if s.Jig == nil {
		return "no hay conexión con jig para comprobarlo", nil
	}
	var want Entra
	if err := json.Unmarshal(row.Expect, &want); err != nil {
		return "", err
	}
	if want.Agent == "" && row.MergerID != nil { // apuntada sin lo que se pedía: queda la cuenta de quien unió
		u, err := s.q.GetUser(ctx, *row.MergerID)
		if err != nil {
			return "", err
		}
		want.Agent = u.Handle
	}
	show, err := s.Jig.Show(ctx, jigdProject, tx)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errIlegible, err)
	}
	switch {
	case want.Agent == "" || show.Agent != want.Agent:
		return "no lo entró la cuenta de quien unió", nil
	// En lo que llega de git el nombre lo escribe cualquiera. GitCommit no vale: jig se lo pone a todo @N que ya esté en el espejo.
	case show.OriginCommit != nil:
		return "llegó de git", nil
	case want.Responsible != "" && show.Responsible != nil && show.Responsible.Verified && show.Responsible.ID != want.Responsible:
		return "responde por él otra cuenta", nil
	}
	if row.Approval != "" {
		a, err := s.Jig.Approval(ctx, jigdProject, row.Approval)
		switch {
		case jigd.IsNotFound(err):
		case err != nil:
			return "", fmt.Errorf("%w: aprobación: %w", errIlegible, err)
		case a.Tx != nil && *a.Tx == tx:
			return "", nil
		case a.Tx == nil && a.State == "approved": // jig escribe el @N antes de anotarlo en la aprobación
			return "", errSinDecidir
		}
		return "no entró por la aprobación " + row.Approval, nil
	}
	from := show.ServerSaw.GraftedFrom
	switch {
	case want.Trunk != "":
		if from == nil || from.Trunk != want.Trunk || from.To != want.To {
			return fmt.Sprintf("no es el injerto de %s@%d", want.Trunk, want.To), nil
		}
	case len(want.Paths) > 0:
		if from != nil || len(show.Changes) == 0 {
			return "no es el cambio que se mandó", nil
		}
		paths, complete, err := s.changedPaths(ctx, jigdProject, tx, show)
		if err != nil {
			return "", err // sin la lista no se decide: la marca sigue sin gastar y se vuelve a mirar
		}
		if !complete {
			return "jig no dio la lista completa de las rutas que toca", nil
		}
		sent := make(map[string]bool, len(want.Paths))
		for _, p := range want.Paths {
			sent[p] = true
		}
		for _, p := range paths {
			if !sent[p] {
				return "toca archivos que no eran de la unión", nil
			}
		}
	}
	return "", nil
}

// changedPaths son todas las rutas que tocó el @tx. `show` de jig lista como mucho 1000 y `files` dice cuántas son: si recortó, se
// piden a `diff` con stat (como internal/index). complete es false si tampoco así salen todas.
func (s *Service) changedPaths(ctx context.Context, jigdProject string, tx uint64, show jigd.Show) (paths []string, complete bool, err error) {
	if show.Files <= len(show.Changes) {
		for _, c := range show.Changes {
			paths = append(paths, c.Path)
		}
		return paths, true, nil
	}
	diff, err := s.Jig.DiffStat(ctx, jigdProject, tx)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", errIlegible, err)
	}
	for _, f := range diff.Files {
		paths = append(paths, f.Path)
		if f.OldPath != "" { // un renombre es una fila de `diff` y dos rutas del cambio
			paths = append(paths, f.OldPath)
		}
	}
	return paths, len(paths) == show.Files, nil
}

// refused deja constancia de un cambio con la marca de una unión que no es el suyo.
func (s *Service) refused(ctx context.Context, proj store.Project, r store.TrunkIndex, proposal int, why string) {
	slog.Warn("issues: la marca de unión no es de este cambio y no se gasta", "proyecto", proj.Slug, "tx", r.Tx, "propuesta", proposal, "agente", r.Agent, "motivo", why)
	org, err := s.q.GetOrg(ctx, proj.OrgID)
	if err == nil {
		err = audit.Record(ctx, s.q, audit.Event{OrgID: &proj.OrgID, Action: audit.ChangeMarkRefused, Result: audit.Denied,
			ResourceKind: "change", ResourceID: fmt.Sprintf("%s/%s@%d", org.Slug, proj.Slug, r.Tx),
			Detail: map[string]any{"proposal": proposal, "agent": r.Agent, "reason": why}})
	}
	if err != nil {
		slog.Error("issues: no se pudo auditar la marca ajena", "proyecto", proj.Slug, "tx", r.Tx, "error", err)
	}
}
