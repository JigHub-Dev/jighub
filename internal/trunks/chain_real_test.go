package trunks_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// TestChainAgainstRealJigd lleva un arreglo de principal a v1 y de v1 a v2 con un jigd de verdad, y después lo revierte en v1.
func TestChainAgainstRealJigd(t *testing.T) {
	jd := jigdtest.Start(t)
	name := jd.NewProject(map[string]string{"README.md": "# app\n"})
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: name, Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	c := jigd.New(jd.Socket)
	for _, v := range []string{"v1", "v2"} {
		if err := c.TrunkCreate(ctx, name, jigd.TrunkCreateInput{Name: v, Purpose: "versión " + v, Origin: "principal@1", By: "ana"}); err != nil {
			t.Fatal(err)
		}
	}
	jd.Land(name, "", "arreglo", map[string]string{"arreglo.txt": "sí\n"})
	graft := func(to, source string) uint64 {
		t.Helper()
		var g jigd.Grafted
		raw := jd.Call("graft", map[string]any{"project": name, "trunk": to, "agent": "ana", "source": source, "motive": "lleva el arreglo"})
		if err := json.Unmarshal(raw, &g); err != nil || !g.Landed {
			t.Fatalf("graft de %s a %s: %s %v", source, to, raw, err)
		}
		return g.Tx
	}
	in1 := graft("v1", "principal@2")
	in2 := graft("v2", fmt.Sprintf("v1@%d", in1))

	svc := trunks.New(q, c)
	where := func(want map[string]trunks.Presence) {
		t.Helper()
		ts, _, _, err := svc.List(ctx, p, trunks.PrincipalState{Tip: 2})
		if err != nil {
			t.Fatal(err)
		}
		got, err := svc.Chain(p, ts).Where(ctx, 2)
		if err != nil || !maps.Equal(got, want) {
			t.Fatalf("dónde está @2: %+v %v, quería %+v", got, err, want)
		}
	}
	where(map[string]trunks.Presence{"v1": {As: in1}, "v2": {As: in2}})
	jd.Call("revert", map[string]any{"project": name, "trunk": "v1", "tx": in1, "agent": "ana", "motive": "en v1 no"})
	where(map[string]trunks.Presence{"v2": {As: in2}})

	// Volver a llevar y revertir: jig guarda los dos injertos y manda el último.
	var g jigd.Grafted
	raw := jd.Call("graft", map[string]any{"project": name, "trunk": "v1", "agent": "ana", "source": "principal@2", "motive": "otra vez", "again": true})
	if err := json.Unmarshal(raw, &g); err != nil || !g.Landed {
		t.Fatalf("graft --again: %s %v", raw, err)
	}
	where(map[string]trunks.Presence{"v1": {As: g.Tx}, "v2": {As: in2}})
	jd.Call("revert", map[string]any{"project": name, "trunk": "v1", "tx": g.Tx, "agent": "ana", "motive": "tampoco"})
	where(map[string]trunks.Presence{"v2": {As: in2}})

	// La reversión de principal llevada a v2 lo quita de allí.
	var rev struct {
		Tx uint64 `json:"tx"`
	}
	if err := json.Unmarshal(jd.Call("revert", map[string]any{"project": name, "tx": 2, "agent": "ana", "motive": "fuera"}), &rev); err != nil {
		t.Fatal(err)
	}
	where(map[string]trunks.Presence{"v2": {As: in2}})
	graft("v2", fmt.Sprintf("principal@%d", rev.Tx))
	where(map[string]trunks.Presence{})
}
