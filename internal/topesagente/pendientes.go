package topesagente

// Lo que entró y el índice del tronco no tiene: porque va atrasado (se lee de jig el trozo que le falta) o porque apartó el
// registro (agent_unindexed_lands). Sin esto el tope solo contaría lo indexado.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/jigd"
	"jighub/internal/scope"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/tokens"
)

// Jig lee el registro del tronco de un proyecto; lo cumple *jigd.Client.
type Jig interface {
	Log(ctx context.Context, project string, from, to uint64, limit int) (jigd.LogResult, error)
}

// ErrCount: no se pudo saber cuántos cambios lleva el agente.
var ErrCount = errors.New("no se pudo contar lo que lleva el agente") // idioma: no (lo lee el agente)

// MsgNoCount es lo que lee un agente con tope cuando no se puede contar.
const MsgNoCount = "No se pudo contar cuántos cambios lleva este agente, que tiene un tope, así que por ahora no entra ninguno suyo. Vuelve a intentarlo en unos minutos." // idioma: no (lo lee el agente)

// pendingMax es lo más que se lee de jig de un proyecto atrasado. Si no alcanza para llegar al principio de lo que se cuenta,
// no se sabe la cuenta.
const pendingMax = 1000

// scopeGrace es el margen, pasada la vida de un token, para dar un proyecto por mirado.
const scopeGrace = time.Minute

type landKey struct {
	project uuid.UUID
	tx      int64
}

type pendingLand struct {
	landKey
	files int
	at    time.Time
}

// unindexed son los cambios del agente posteriores a `since` que hay que sumar al índice. Puede repetir alguno que el índice
// ya tenga (se indexó mientras tanto): quien cuenta los junta por proyecto y @N, y por eso se pide antes que el índice.
func (s *Service) unindexed(ctx context.Context, handle string, since, ahora time.Time, fresh bool) ([]pendingLand, error) {
	aside, err := s.Q.AgentUnindexedLands(ctx, store.AgentUnindexedLandsParams{Agent: handle, Since: stamp(since), MaxRows: MaxPerHour + 1})
	if err != nil {
		return nil, err
	}
	var out []pendingLand
	for _, r := range aside {
		out = append(out, pendingLand{landKey{r.ProjectID, r.Tx}, int(r.Files), r.LandedAt.Time})
	}
	if s.Jig == nil {
		return out, nil
	}
	projects, err := s.Q.AgentLandScope(ctx, handle)
	if err != nil {
		return nil, err
	}
	ctx = tapado.ComoSistema(jigd.WithTrunk(ctx, jigd.Principal))
	for _, p := range projects {
		tip, err := uint64(p.IndexedTip), error(nil)
		if fresh || s.IndexCurrent == nil || !s.IndexCurrent(p.ProjectID) {
			tip, err = s.tip(ctx, p.JigdProject, ahora, fresh)
		}
		if jigd.IsNotFound(err) { // el proyecto ya no está en jig: allí no entra nada
			s.forgetScope(ctx, handle, p)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.JigdProject, err)
		}
		indexed := uint64(p.IndexedTip)
		if tip <= indexed {
			if ahora.Sub(p.SeenAt.Time) > tokens.AccessTTL+scopeGrace {
				s.forgetScope(ctx, handle, p)
			}
			continue
		}
		res, err := s.Jig.Log(ctx, p.JigdProject, indexed+1, tip, pendingMax)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.JigdProject, err)
		}
		for _, r := range res.Records {
			if r.Tx > indexed && r.Agent == handle && r.IndexKind() == "land" && r.Time().After(since) {
				out = append(out, pendingLand{landKey{p.ProjectID, int64(r.Tx)}, r.Files, r.Time()})
			}
		}
		if n := len(res.Records); n >= pendingMax {
			if last := res.Records[n-1]; last.Tx > indexed+1 && last.Time().After(since) {
				return nil, fmt.Errorf("%s: el índice va demasiado atrasado", p.JigdProject) // idioma: no (va al registro)
			}
		}
	}
	return out, nil
}

// tip es la punta de un proyecto en jig. Sin fresh vale la que se pidió hace menos de cacheFor, también para otro agente.
func (s *Service) tip(ctx context.Context, project string, ahora time.Time, fresh bool) (uint64, error) {
	s.mu.Lock()
	h, ok := s.heads[project]
	s.mu.Unlock()
	if age := ahora.Sub(h.at); !fresh && ok && age >= 0 && age < cacheFor {
		return h.tip, nil
	}
	res, err := s.Jig.Log(ctx, project, 0, 0, 1)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	if s.heads == nil || len(s.heads) >= cacheMax {
		s.heads = map[string]head{}
	}
	s.heads[project] = head{ahora, res.Tip}
	s.mu.Unlock()
	return res.Tip, nil
}

// forgetScope deja de mirar un proyecto, salvo que se haya vuelto a apuntar mientras tanto. Si falla, se mirará otra vez.
func (s *Service) forgetScope(ctx context.Context, handle string, p store.AgentLandScopeRow) {
	if err := s.Q.AgentLandScopeForget(ctx, store.AgentLandScopeForgetParams{Agent: handle, ProjectID: p.ProjectID, SeenAt: p.SeenAt}); err != nil {
		slog.WarnContext(ctx, "topes: no se pudo quitar un proyecto ya mirado", "agente", handle, "error", err)
	}
}

// Signed apunta en qué proyectos puede entrar un agente con tope con el token que se le acaba de firmar (tokens.Exchanger.OnMint):
// ahí es donde hay que mirar más allá del índice. Si no se puede apuntar, el token no se entrega.
func (s *Service) Signed(ctx context.Context, c tokens.Claims) error {
	if c.Kind != "agent" {
		return nil
	}
	var names []string
	every := false
	for _, a := range strings.Fields(c.Scope) {
		if a == scope.All(scope.Land) {
			every = true
		} else if name, op, trunk, ok := scope.Parse(a); ok && op == scope.Land && (trunk == "" || trunk == jigd.Principal) {
			names = append(names, name)
		}
	}
	if !every && len(names) == 0 {
		return nil
	}
	agent, err := uuid.Parse(c.UID)
	if err != nil {
		return nil // no es de una cuenta (el de servicio de jighub): no tiene topes
	}
	ctx = s.maintenance(ctx)
	if _, err := s.Q.AgentLimitsGet(ctx, agent); errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	return s.Q.AgentLandScopeSeen(ctx, store.AgentLandScopeSeenParams{Agent: c.Sub, SeenAt: stamp(s.Clock()), Names: names, Every: every})
}

// Hold aparta sitio para un cambio de agente que jighub va a hacer entrar en jigdProject, para que dos a la vez no pasen los
// dos con sitio para uno. why no vacío: no cabe. Si no, release se llama cuando jig contesta. El apartado vive en este proceso.
func (s *Service) Hold(ctx context.Context, agent uuid.UUID, handle, jigdProject string) (release func(), why string, err error) {
	ctx = s.maintenance(ctx)
	if _, err := s.Q.AgentLimitsGet(ctx, agent); errors.Is(err, pgx.ErrNoRows) {
		return func() {}, "", nil
	} else if err != nil {
		return nil, "", err
	}
	seen := func(ctx context.Context) error {
		return s.Q.AgentLandScopeSeen(ctx, store.AgentLandScopeSeenParams{Agent: handle, SeenAt: stamp(s.Clock()), Names: []string{jigdProject}})
	}
	turn := s.turn(agent)
	turn.Lock()
	defer turn.Unlock()
	if err := seen(ctx); err != nil {
		return nil, "", err
	}
	st, err := s.read(ctx, agent, handle, s.Clock(), true) // sin lo guardado en memoria: aquí se decide
	if errors.Is(err, ErrCount) {
		slog.WarnContext(ctx, "topes: no se pudo contar", "agente", handle, "error", err)
		return nil, MsgNoCount, nil
	}
	if err != nil {
		return nil, "", err
	}
	switch {
	case st.Stopped():
		return nil, st.Motivo(), nil
	case st.PerHour > 0 && st.LastHour+s.flyingAdd(agent, 0) >= st.PerHour:
		return nil, fmt.Sprintf("Este agente tiene un tope de %d cambios por hora y, con el que está entrando ahora, no cabe otro. No entró nada: repite cuando termine.", st.PerHour), nil // idioma: no (lo lee el agente)
	}
	s.flyingAdd(agent, 1)
	return func() {
		ctx := context.WithoutCancel(ctx)
		turn.Lock()
		defer turn.Unlock()
		if err := seen(ctx); err != nil { // el cambio pudo tardar más que un token: que siga a la vista
			slog.WarnContext(ctx, "topes: no se pudo apuntar el proyecto", "agente", handle, "error", err)
		}
		s.flyingAdd(agent, -1)
		s.Forget(agent)
	}, "", nil
}
