package logging

import (
	"testing"
	"time"
)

func TestFirstWithin(t *testing.T) {
	const interval = 50 * time.Millisecond
	key := t.Name()
	if !FirstWithin(interval, key) || FirstWithin(interval, key) {
		t.Fatal("want the first message logged and the second left out")
	}
	if !FirstWithin(interval, key+" other error") {
		t.Fatal("a different problem was left out")
	}
	time.Sleep(2 * interval)
	if !FirstWithin(interval, key) {
		t.Fatal("the problem was not logged again after the interval")
	}
}
