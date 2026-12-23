package accounts_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/store"
)

func TestEstadoDeLaSincronizacionSCIM(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	tok := func(expires, used int) store.ScimToken {
		out := store.ScimToken{Name: "okta", ExpiresAt: pgtype.Timestamptz{Time: now.AddDate(0, 0, expires), Valid: true}}
		if used != 0 {
			out.LastUsedAt = pgtype.Timestamptz{Time: now.AddDate(0, 0, used), Valid: true}
		}
		return out
	}
	none, some := store.CountScimResourcesRow{}, store.CountScimResourcesRow{ActiveUsers: 3, InactiveUsers: 1, Groups: 2}
	for name, c := range map[string]struct {
		tokens []store.ScimToken
		count  store.CountScimResourcesRow
		want   string
	}{
		"nada":        {nil, none, accounts.ScimOff},
		"sin llamar":  {[]store.ScimToken{tok(30, 0)}, none, accounts.ScimWaiting},
		"en uso":      {[]store.ScimToken{tok(30, -1)}, some, accounts.ScimInUse},
		"caducado":    {[]store.ScimToken{tok(-1, -2)}, some, accounts.ScimNoToken},
		"sin ninguno": {nil, some, accounts.ScimNoToken},
	} {
		if got := accounts.ScimSyncOf(c.tokens, c.count, 0, now); got.State != c.want {
			t.Errorf("%s: %s, quería %s", name, got.State, c.want)
		}
	}
	got := accounts.ScimSyncOf([]store.ScimToken{tok(30, -5), tok(30, -1)}, some, 4, now)
	if got.LastSync == nil || !got.LastSync.Equal(now.AddDate(0, 0, -1)) || got.ActiveUsers != 3 || got.Deactivated != 1 || got.Rejected != 4 {
		t.Errorf("resumen: %+v", got)
	}
}
