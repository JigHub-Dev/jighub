package api

import (
	"testing"
	"time"
)

func TestElResumenDeAvisosCuentaSoloLoQueEspera(t *testing.T) {
	later := time.Now().Add(time.Hour)
	got := summarizeNotices([]notificationJSON{
		{Kind: "follow_discussion", State: "nueva", Project: "a/b"},
		{Kind: "mention", State: "nueva", Project: "a/b"},
		{Kind: "mention", State: "hecha", Project: "a/b"},
		{Kind: "mention", State: "nueva", SnoozedUntil: &later},
	}, false)
	if got.Total != 2 || got.ByType["discusion"] != 1 || got.ByType["mencion"] != 1 || got.ByProject["a/b"] != 2 {
		t.Fatalf("resumen: %+v", got)
	}
}
