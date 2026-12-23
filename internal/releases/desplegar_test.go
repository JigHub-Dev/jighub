package releases

import (
	"testing"
	"time"

	"jighub/internal/trunks"
)

func TestDeployTx(t *testing.T) {
	ok := Release{Tx: 7, Trunk: trunks.Principal}
	if tx, err := ok.DeployTx(); err != nil || tx != 7 {
		t.Fatal(tx, err)
	}
	draft, gone, other := ok, ok, ok
	draft.Draft, gone.Withdrawn, other.Trunk = true, time.Now(), "v1"
	for _, r := range []Release{draft, gone, other} {
		if _, err := r.DeployTx(); err == nil {
			t.Errorf("se desplegaría %+v", r)
		}
	}
}
