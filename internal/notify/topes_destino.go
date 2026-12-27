package notify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Topes por cuenta y por destino, para que nadie se lleve el cupo del día. Se cuentan en la base (auth_throttle), valen
// entre procesos y solo existen si hay tope diario (JIGHUB_MAIL_DAILY_LIMIT): sin él no hay nada que repartir. Lo que no
// sale por ellos queda pendiente y, como todo aviso, en la web.

const (
	oneDay = 24 * time.Hour

	// securityPerAccountDay son los correos de avisos de seguridad de una cuenta al día; de un mismo tipo, a lo sumo
	// securityPerKindDay y separados al menos una hora (lo que llega entretanto sale junto).
	securityPerAccountDay = 6
	securityPerKindDay    = 2
	// accountPerDay son los correos con algo que afecta a la cuenta (CatAccount) que recibe una al día: sancionar o bloquear una
	// y otra vez no le llena el buzón.
	accountPerDay = 5
	// emailChangePerDay son los avisos de cambio de correo de una cuenta a una misma dirección.
	emailChangePerDay = 4
	// confirmPerAddressDay son los enlaces de confirmación que recibe una dirección, los pida quien los pida.
	confirmPerAddressDay = 2
	// securityShown son los avisos de un mismo tipo que se detallan cuando salen juntos.
	securityShown = 3
)

// addressKey resume una dirección para contar: sin la etiqueta «+algo» y, en Gmail, sin puntos.
func addressKey(email string) string {
	local, domain, _ := strings.Cut(strings.ToLower(strings.TrimSpace(email)), "@")
	local, _, _ = strings.Cut(local, "+")
	if domain == "gmail.com" || domain == "googlemail.com" {
		local, domain = strings.ReplaceAll(local, ".", ""), "gmail.com"
	}
	return shortSum(local + "@" + domain)
}

func shortSum(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:16])
}

type capKey struct {
	key    string
	window time.Duration
	max    int
}

// take cuenta un correo contra cada tope, en orden. ok falso: alguno está lleno y no se cuenta en los demás. devolver deshace
// lo contado si al final no sale.
func (m *Mailer) take(ctx context.Context, caps ...capKey) (devolver func(), ok bool, err error) {
	var taken []string
	devolver = func() {
		back, cancel := anotar(ctx)
		defer cancel()
		for _, k := range taken {
			// Si no se puede devolver, el tope queda una unidad más estricto hasta que venza.
			_ = m.Q.ReturnThrottle(back, k)
		}
	}
	if m.Cfg.DailyLimit <= 0 {
		return devolver, true, nil
	}
	for _, c := range caps {
		row, err := m.Q.HitThrottle(ctx, store.HitThrottleParams{Key: c.key, WindowSeconds: c.window.Seconds()})
		if err != nil {
			devolver()
			return nil, false, err
		}
		if int(row.Hits) > c.max {
			devolver()
			return nil, false, nil
		}
		taken = append(taken, c.key)
	}
	return devolver, true, nil
}

// NoticesPerHour es cuántos correos de avisos recibe como mucho una persona en una hora (MailConfig.PerHour).
const NoticesPerHour = 4

// hourSlot aparta uno de los correos de avisos de la hora de una persona; el último se guarda para lo que le pide algo (asks).
// top dice que con este queda a lo sumo uno. A diferencia de los demás topes vale también sin tope diario. ok falso: no sale
// ahora y no se cuenta.
func (m *Mailer) hourSlot(ctx context.Context, user uuid.UUID, asks bool) (devolver func(), top, ok bool, err error) {
	devolver = func() {}
	limit := m.Cfg.PerHour
	if limit <= 0 {
		return devolver, false, true, nil
	}
	if !asks && limit > 1 {
		limit--
	}
	key := "correo:hora:" + user.String()
	row, err := m.Q.HitThrottle(ctx, store.HitThrottleParams{Key: key, WindowSeconds: time.Hour.Seconds()})
	if err != nil {
		return nil, false, false, err
	}
	devolver = func() {
		back, cancel := anotar(ctx)
		defer cancel()
		_ = m.Q.ReturnThrottle(back, key) // si no se puede, el tope queda una unidad más estricto hasta que venza
	}
	if int(row.Hits) > limit {
		devolver()
		return func() {}, false, false, nil
	}
	return devolver, int(row.Hits) >= m.Cfg.PerHour-1, true, nil
}

// holdSecurity deja de los avisos de una cuenta a una dirección los que pueden salir ahora: los de los tipos (títulos) que
// no llegaron a su tope, y ninguno si la cuenta ya gastó los correos del día.
func (m *Mailer) holdSecurity(ctx context.Context, user uuid.UUID, email string, list []store.ListPendingSecurityEmailRow) (out []store.ListPendingSecurityEmailRow, devolver func(), err error) {
	var undo []func()
	devolver = func() {
		for _, f := range undo {
			f()
		}
	}
	allowed := map[string]bool{}
	for _, r := range list {
		ok, seen := allowed[r.Title]
		if !seen {
			key := "correo:seg:" + user.String() + ":" + addressKey(email) + ":" + shortSum(r.Title)
			back, fits, err := m.take(ctx, capKey{key: key + ":h", window: time.Hour, max: 1}, capKey{key: key, window: oneDay, max: securityPerKindDay})
			if err != nil {
				devolver()
				return nil, nil, err
			}
			if fits {
				undo = append(undo, back)
			}
			ok, allowed[r.Title] = fits, fits
		}
		if ok {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return nil, devolver, nil
	}
	back, fits, err := m.take(ctx, capKey{key: "correo:seg:" + user.String(), window: oneDay, max: securityPerAccountDay})
	if err != nil || !fits {
		devolver()
		return nil, func() {}, err
	}
	undo = append(undo, back)
	return out, devolver, nil
}

// writeSecurity escribe los avisos de un correo, juntando los del mismo tipo en una entrada.
func writeSecurity(ctx context.Context, b *strings.Builder, base string, list []store.ListPendingSecurityEmailRow) {
	var titles []string
	byTitle := map[string][]store.ListPendingSecurityEmailRow{}
	for _, r := range list {
		if _, ok := byTitle[r.Title]; !ok {
			titles = append(titles, r.Title)
		}
		byTitle[r.Title] = append(byTitle[r.Title], r)
	}
	for _, title := range titles {
		rows := byTitle[title]
		if len(rows) == 1 {
			writeEntry(b, "", title, rows[0].Body, base+rows[0].Href)
			continue
		}
		var bodies []string
		for _, r := range rows[max(len(rows)-securityShown, 0):] { // los últimos
			bodies = append(bodies, strings.TrimSpace(r.Body))
		}
		if n := len(rows) - securityShown; n > 0 {
			bodies = append(bodies, textos.EnjambreAccesoSegYMasEnMirar.T(ctx, idioma.Numero(ctx, n), base+"/avisos"))
		}
		writeEntry(b, "", title+textos.EnjambreAccesoSegVeces.T(ctx, idioma.Numero(ctx, len(rows))), strings.Join(bodies, "\n"), base+rows[len(rows)-1].Href)
	}
}
