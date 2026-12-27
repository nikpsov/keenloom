package hub

import (
	"testing"
	"time"
)

func TestRepeatedError(t *testing.T) {
	var r repeatedError
	now := time.Now()
	if !r.changed("route", now) || r.changed("route", now.Add(time.Minute)) || !r.changed("route", now.Add(5*time.Minute)) {
		t.Fatal("repeat interval")
	}
	if !r.changed("other", now.Add(6*time.Minute)) {
		t.Fatal("different error suppressed")
	}
	r.changed("", now.Add(7*time.Minute))
	if !r.changed("other", now.Add(8*time.Minute)) {
		t.Fatal("new failure suppressed after recovery")
	}
}
