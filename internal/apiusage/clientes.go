package apiusage

// Con qué programa y versión entra cada cuenta: la última vista de jh y de jig, sacada del User-Agent de una petición ya
// identificada. Se acumula en memoria y sale en el mismo volcado que las cuentas de uso. No se guarda nada más, ni IP ni
// historial. La versión la declara el programa: sirve para saber a quién avisar, no prueba nada.

import (
	"cmp"
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/rls"
	"jighub/internal/terminalid"
)

// Los programas cuya versión se apunta.
const (
	ClientJh  = "jh"
	ClientJig = "jig"
)

var reClientVersion = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._+-]{0,39}$`)

// ParseClient reconoce en un User-Agent los programas propios. La versión va tras «/»; queda vacía si no la dice o no tiene
// forma de versión.
func ParseClient(agent string) (client, version string, ok bool) {
	product, _, _ := strings.Cut(agent, " ")
	name, version, _ := strings.Cut(product, "/")
	switch name {
	case terminalid.ClientID:
		client = ClientJh
	case "jig", "jig-runner":
		client = ClientJig
	default:
		return "", "", false
	}
	if !reClientVersion.MatchString(version) {
		version = ""
	}
	return client, version, true
}

type clientKey struct {
	user   uuid.UUID
	client string
}

type clientSeen struct {
	version string
	at      time.Time
}

type clientRow struct {
	UserID  uuid.UUID `json:"user_id"`
	Client  string    `json:"client"`
	Version string    `json:"version"`
	SeenAt  time.Time `json:"seen_at"`
}

// IdentifyRenewal anota de qué cuenta es el programa que entra o renueva su sesión en /oauth/token, sin contarlo como uso de
// la API. Sin Marked no hace nada.
func IdentifyRenewal(ctx context.Context, user uuid.UUID) {
	if m, ok := ctx.Value(markKey{}).(*Mark); ok && user != uuid.Nil {
		m.renewal.Store(&user)
	}
}

// SeeClient apunta con qué programa y versión entró la cuenta de la petición marcada. Sin cuenta identificada o con otro
// programa no apunta nada.
func (r *Recorder) SeeClient(m *Mark, agent string) {
	if r == nil || m == nil {
		return
	}
	var user uuid.UUID
	if u := m.renewal.Load(); u != nil {
		user = *u
	} else if s := m.s.Load(); s != nil {
		user = s.user
	}
	client, version, ok := ParseClient(agent)
	if !ok || user == uuid.Nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	k := clientKey{user: user, client: client}
	if prev, had := r.clients[k]; had {
		version = cmp.Or(version, prev.version)
	} else if len(r.clients) >= maxPending {
		return
	}
	r.clients[k] = clientSeen{version: version, at: r.now().UTC()}
	if !r.armed {
		r.armed = true
		time.AfterFunc(flushDelay, r.tick)
	}
}

// flushClients escribe las versiones acumuladas. La llama Flush, que ya impide dos volcados a la vez.
func (r *Recorder) flushClients(ctx context.Context) error {
	r.mu.Lock()
	batch := r.clients
	r.clients = map[clientKey]clientSeen{}
	r.mu.Unlock()
	rows := make([]clientRow, 0, len(batch))
	for k, v := range batch {
		rows = append(rows, clientRow{UserID: k.user, Client: k.client, Version: v.version, SeenAt: v.at})
	}
	// En el mismo orden en toda instancia: dos que vuelcan a la vez no se bloquean entre sí.
	slices.SortFunc(rows, func(a, b clientRow) int {
		return cmp.Or(slices.Compare(a.UserID[:], b.UserID[:]), cmp.Compare(a.Client, b.Client))
	})
	ctx = rls.Maintenance(ctx, "versiones de cliente: volcado de las de todas las cuentas") // idioma: no
	for start := 0; start < len(rows); start += batchSize {
		raw, err := json.Marshal(rows[start:min(start+batchSize, len(rows))])
		if err == nil {
			err = r.db.RecordClientVersions(ctx, raw)
		}
		if err != nil {
			r.restoreClients(rows[start:])
			return err
		}
	}
	return nil
}

// restoreClients devuelve a lo pendiente lo que no se pudo escribir, sin pisar lo visto mientras tanto.
func (r *Recorder) restoreClients(rows []clientRow) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, w := range rows {
		k := clientKey{user: w.UserID, client: w.Client}
		if _, had := r.clients[k]; !had && len(r.clients) < maxPending {
			r.clients[k] = clientSeen{version: w.Version, at: w.SeenAt}
		}
	}
}
