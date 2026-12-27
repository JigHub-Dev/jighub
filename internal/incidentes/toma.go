package incidentes

// Quién tiene un incidente. Es de jighub (`incident_owners`): jig no sabe quién lo arregla. La toma caduca: un agente que se
// queda sin contexto a las tres de la mañana no puede dejar el rojo bloqueado para los demás.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	// Plazo es lo que aguanta una toma sin señales de vida de quien la tiene (volver a tomarlo o escribir una nota) antes de
	// que otro pueda relevarlo.
	Plazo = 45 * time.Minute
	// AgenteMax es lo más largo que se guarda del nombre en jig de quien toma.
	AgenteMax = 64
)

// Caducada: la última señal fue hace tanto que la toma ya se puede relevar.
func Caducada(visto, ahora time.Time) bool { return ahora.Sub(visto) >= Plazo }

// Tomado es el error de quien llega cuando otro lo tiene y sigue dando señales.
type Tomado struct {
	Handle, Agente string
	Visto          time.Time
}

func (t *Tomado) Error() string { return t.Mensaje(textos.EntregaAES()) }

// Mensaje es Error en el idioma de ctx.
func (t *Tomado) Mensaje(ctx context.Context) string {
	quien := "@" + t.Handle
	if t.Agente != "" && !strings.EqualFold(t.Agente, t.Handle) {
		quien = textos.EntregaEIncidenteAgente.T(ctx, quien, t.Agente)
	}
	return textos.EntregaEIncidenteTomado.T(ctx, quien, t.Visto.Add(Plazo).UTC().Format("15:04"))
}

// Tomar deja a la cuenta como dueña del incidente, renueva su toma o releva a quien lleva Plazo sin señales; relevado es a
// quién. agente distingue a los que trabajan con la misma cuenta: vacío vale por cualquiera de ella. No mira si el incidente
// existe ni si sigue abierto: eso lo dice jig y lo comprueba quien llama. El tronco del incidente es el de ctx
// (jigd.WithTrunk): cada tronco numera los suyos.
func Tomar(ctx context.Context, q store.Querier, project uuid.UUID, id int64, user uuid.UUID, agente string, ahora time.Time) (o store.GetIncidentOwnerRow, relevado string, err error) {
	if r := []rune(strings.TrimSpace(agente)); len(r) > AgenteMax {
		agente = string(r[:AgenteMax])
	} else {
		agente = string(r)
	}
	trunk := jigd.TrunkOf(ctx)
	leer := func() (store.GetIncidentOwnerRow, error) {
		return q.GetIncidentOwner(ctx, store.GetIncidentOwnerParams{ProjectID: project, IncidentID: id, Trunk: trunk})
	}
	o, err = leer()
	if errors.Is(err, pgx.ErrNoRows) {
		if err = q.ClaimIncident(ctx, store.ClaimIncidentParams{ProjectID: project, IncidentID: id, UserID: user, Agent: agente, Trunk: trunk}); err != nil {
			return o, "", err
		}
		o, err = leer() // otro pudo llegar a la vez: manda lo que quedó
	}
	if err != nil {
		return o, "", err
	}
	if o.UserID == user && (o.Agent == "" || agente == "" || strings.EqualFold(o.Agent, agente)) {
		if err = q.RenewIncidentClaim(ctx, store.RenewIncidentClaimParams{ProjectID: project, IncidentID: id, UserID: user, Agent: agente, Trunk: trunk}); err != nil {
			return o, "", err
		}
		o, err = leer()
		return o, "", err
	}
	tomado := &Tomado{Handle: o.Handle, Agente: o.Agent, Visto: o.RenewedAt.Time}
	if !Caducada(o.RenewedAt.Time, ahora) {
		return o, "", tomado
	}
	// Condicionado a que siga caducada: de dos relevos a la vez entra uno.
	n, err := q.RelayIncidentClaim(ctx, store.RelayIncidentClaimParams{ProjectID: project, IncidentID: id, UserID: user, Agent: agente, Trunk: trunk,
		StaleBefore: pgtype.Timestamptz{Time: ahora.Add(-Plazo), Valid: true}})
	if err != nil {
		return o, "", err
	}
	antes := o.Handle
	if o, err = leer(); err != nil {
		return o, "", err
	}
	if n == 0 {
		return o, "", &Tomado{Handle: o.Handle, Agente: o.Agent, Visto: o.RenewedAt.Time}
	}
	return o, antes, nil
}
