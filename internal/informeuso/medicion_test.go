package informeuso

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/dbtest"
	"jighub/internal/quota"
	"jighub/internal/store"
)

func TestParseMes(t *testing.T) {
	ahora := time.Date(2027, 3, 15, 23, 0, 0, 0, time.UTC)
	for in, want := range map[string]string{"": "2027-03", "2027-03": "2027-03", "2026-12": "2026-12"} {
		if got, err := ParseMes(in, ahora); err != nil || got.Format("2006-01") != want {
			t.Errorf("%q: %v %v", in, got, err)
		}
	}
	for _, in := range []string{"2027-04", "2027-13", "marzo", "2027-03-01"} {
		if _, err := ParseMes(in, ahora); err == nil {
			t.Errorf("%q tenía que fallar", in)
		}
	}
}

func TestMedicionEnCSV(t *testing.T) {
	m := Medicion{Month: "2027-02", Complete: true, Organizations: []Uso{{Slug: "acme", Name: "=1+1", Plan: "equipo", Days: 28,
		MembersPeak: 4, AgentsPeak: 7, ProjectsPeak: 3, StoragePeak: 200, StorageAverage: 150, Runs: 9}}}
	var out bytes.Buffer
	if err := m.WriteCSV(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "2027-02,true,acme,'=1+1,equipo,28,4,7,3,200,150,9") {
		t.Errorf("csv: %s", out.String())
	}
}

func TestUnaFotoAlDiaYElResumenDelMes(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2027, 2, 10, 8, 0, 0, 0, time.UTC)
	if n, err := Medir(ctx, pool, day); err != nil || n != 1 {
		t.Fatalf("primera foto: %d %v", n, err)
	}
	if n, err := Medir(ctx, pool, day.Add(time.Hour)); err != nil || n != 0 {
		t.Fatalf("el mismo día no se repite: %d %v", n, err)
	}
	if _, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "uno", Name: "Uno", JigdProject: "uno", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	if n, err := Medir(ctx, pool, day.AddDate(0, 0, 1)); err != nil || n != 1 {
		t.Fatalf("al día siguiente: %d %v", n, err)
	}
	if _, err := q.AddOrgMonthRun(ctx, store.AddOrgMonthRunParams{OrgID: org.ID, Month: quota.Month(day)}); err != nil {
		t.Fatal(err)
	}
	month := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	m, err := Mes(ctx, pool, month, time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || !m.Complete || len(m.Organizations) != 1 {
		t.Fatalf("mes: %v %+v", err, m)
	}
	u := m.Organizations[0]
	if u.Days != 2 || u.MembersPeak != 1 || u.ProjectsPeak != 1 || u.Runs != 1 {
		t.Errorf("uso: %+v", u)
	}
	var stored pgtype.Date
	if err := pool.QueryRow(ctx, `SELECT min(day) FROM org_usage_days`).Scan(&stored); err != nil || stored.Time.Day() != 10 {
		t.Errorf("día guardado: %v %v", stored.Time, err)
	}
	if other, err := Mes(ctx, pool, month.AddDate(0, -1, 0), day); err != nil || len(other.Organizations) != 0 {
		t.Errorf("enero: %v %+v", err, other)
	}
}
