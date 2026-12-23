package releases_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/releases"
)

type fakeMilestones struct{ list []issues.Milestone }

func (f fakeMilestones) Milestones(context.Context, conv.Project) ([]issues.Milestone, error) {
	return f.list, nil
}

func (f fakeMilestones) MilestoneProposals(context.Context, conv.Project, uuid.UUID) (issues.MilestoneProposals, error) {
	return issues.MilestoneProposals{Open: 1}, nil
}

func TestMilestoneFor(t *testing.T) {
	list := []issues.Milestone{{Title: "1.4"}, {Title: "V2.0"}, {Title: "version"}}
	for tag, want := range map[string]string{"v1.4": "1.4", "1.4": "1.4", "2.0": "V2.0", "v2.0": "V2.0", "version": "version", "v1.5": "", "ersion": ""} {
		got, ok := releases.MilestoneFor(list, tag)
		if got.Title != want || ok != (want != "") {
			t.Errorf("%s: %q %v, quería %q", tag, got.Title, ok, want)
		}
	}
}

func TestBeforePublishing(t *testing.T) {
	ctx := context.Background()
	hitos := fakeMilestones{list: []issues.Milestone{{ID: uuid.New(), Title: "1.0", State: "open", Open: 2}}}
	states := func(rel releases.Release, line releases.ReadyLine) map[string]string {
		got, err := releases.BeforePublishing(ctx, hitos, conv.Project{}, rel, line)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, c := range got.Checks {
			out[c.Code] = c.State
		}
		return out
	}
	draft := releases.Release{Tag: "v1.0", Tx: 10, Draft: true}
	got := states(draft, releases.ReadyLine{Known: true, Green: 8, Incident: true, Reverts: map[uint64]uint64{7: 12, 3: 5, 11: 13}})
	for _, code := range []string{"green", "incident", "reverted", "milestone", "proposals", "notes"} {
		if got[code] != releases.CheckWarn {
			t.Errorf("%s: %q en %v", code, got[code], got)
		}
	}
	draft.NotesMD = "n"
	got = states(draft, releases.ReadyLine{Known: true, Green: 10, Reverts: map[uint64]uint64{3: 5}})
	if got["green"] != releases.CheckOK || got["reverted"] != "" || got["incident"] != "" || got["notes"] != "" {
		t.Errorf("en verde y sin revertidos: %v", got)
	}
	if got = states(draft, releases.ReadyLine{}); got["green"] != releases.CheckInfo {
		t.Errorf("sin jig: %v", got)
	}
	if got = states(releases.Release{Tag: "v1.0", Tx: 10}, releases.ReadyLine{}); len(got) != 1 || got["milestone"] != releases.CheckWarn {
		t.Errorf("publicada: %v", got)
	}
}
