package jobs

import (
	"testing"
	"time"
)

func TestNextCopyTry(t *testing.T) {
	var st CopyResult
	var last time.Duration
	for range 5 {
		next, pause := nextCopyTry(st, CopyWait{}, 0)
		if next.Error != "" || pause < last || pause > copyLongestWait*5/4+1 {
			t.Fatalf("la espera crece: %+v %v tras %v", next, pause, last)
		}
		st, last = next, min(copyFirstWait<<(next.Tries-1), copyLongestWait)
	}
	st = CopyResult{}
	for i := 1; ; i++ {
		next, _ := nextCopyTry(st, CopyWait{Unexplained: true}, 0)
		if next.Error != "" {
			if i != copyMaxUnexplained {
				t.Fatalf("un Busy sin motivo se rinde a los %d: %d", copyMaxUnexplained, i)
			}
			break
		}
		st = next
	}
	if next, _ := nextCopyTry(CopyResult{Tries: copyMaxTries - 1}, CopyWait{}, 0); next.Error == "" {
		t.Error("hay un tope de intentos")
	}
	if next, _ := nextCopyTry(CopyResult{}, CopyWait{}, copyMaxWait); next.Error == "" {
		t.Error("hay un tope de tiempo")
	}
	if _, pause := nextCopyTry(CopyResult{}, CopyWait{After: time.Minute}, 0); pause < time.Minute {
		t.Error("se respeta lo que pide jig")
	}
	if _, pause := nextCopyTry(CopyResult{}, CopyWait{After: 1000 * time.Hour}, 0); pause < copyMaxRetryAfter || pause > copyMaxRetryAfter*5/4+1 {
		t.Errorf("lo que pide jig tiene un máximo: %v", pause)
	}
}

// La sonda de atasco ve la cola de copias, con una ventana mayor que lo que puede durar una.
func TestCopyQueueLimit(t *testing.T) {
	l := CopyQueueLimit()
	if l.Name != QueueCopy || l.MaxWorkers != copyWorkers || l.RunningWindow <= (&copyWorker{}).Timeout(nil) || l.ByAttempts {
		t.Errorf("cola de copias: %+v", l)
	}
}
