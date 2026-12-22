package jigd

import (
	"encoding/json"
	"testing"
	"time"
)

func TestCopyRetry(t *testing.T) {
	for reason, retried := range map[string]bool{"copies": true, "identity_copies": true, "requests": true, "identity_requests": true, "streams": false, "ip": false} {
		d, _ := json.Marshal(map[string]any{"reason": reason, "retry_after_s": 7})
		after, unexplained, ok := CopyRetry(&Error{Code: "Busy", Details: d})
		if ok != retried || unexplained || retried && after != 7*time.Second {
			t.Errorf("%q: %v %v %v", reason, after, unexplained, ok)
		}
	}
	if _, unexplained, ok := CopyRetry(&Error{Code: "Busy"}); !ok || !unexplained {
		t.Error("un Busy sin motivo se repite, contado aparte")
	}
	if _, _, ok := CopyRetry(&Error{Code: "Conflict"}); ok {
		t.Error("otro fallo no se repite")
	}
}
