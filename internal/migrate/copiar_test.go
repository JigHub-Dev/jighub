package migrate

import "testing"

// Lo que copian las notas no puede llamarse como un adjunto que ya está ni como la suma que jighub calcula.
func TestFreeNoteAssetName(t *testing.T) {
	taken := map[string]bool{"nota-app.zip": true, "nota-app-2.zip": true}
	for in, want := range map[string]string{"app.zip": "nota-app-3.zip", "APP.zip": "nota-APP-3.zip", "x.sha256": "nota-x.sha256.txt", "y.png": "nota-y.png"} {
		if got := freeName(in, taken); got != want {
			t.Errorf("%s: %s, quería %s", in, got, want)
		}
	}
}
