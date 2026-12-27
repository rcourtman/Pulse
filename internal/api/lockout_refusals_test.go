package api

import (
	"fmt"
	"testing"
	"time"
)

func TestLockoutRefusalsAreRecordedOncePerAddressAndLockout(t *testing.T) {
	tracker := newLockoutRefusalTracker()
	now := time.Now()
	until := now.Add(lockoutDuration)

	if !tracker.due("192.0.2.1", until, now) {
		t.Fatal("the first refusal was not recorded")
	}
	for i := 0; i < 100; i++ {
		if tracker.due("192.0.2.1", until, now.Add(time.Second)) {
			t.Fatal("a repeated refusal during the same lockout was recorded")
		}
	}
	if !tracker.due("192.0.2.2", until, now) {
		t.Fatal("another address was not recorded")
	}
	if !tracker.due("192.0.2.1", until.Add(lockoutDuration), until.Add(time.Second)) {
		t.Fatal("a refusal in a later lockout was not recorded")
	}
}

func TestLockoutRefusalsStayBounded(t *testing.T) {
	tracker := newLockoutRefusalTracker()
	now := time.Now()
	until := now.Add(lockoutDuration)
	for i := 0; i < maxLockoutRefusals; i++ {
		tracker.due(fmt.Sprintf("address-%d", i), until, now)
	}
	if tracker.due("one-more", until, now) || len(tracker.until) != maxLockoutRefusals {
		t.Fatalf("a full tracker accepted another address: %d remembered", len(tracker.until))
	}
	if !tracker.due("one-more", until.Add(lockoutDuration), until.Add(time.Second)) {
		t.Fatal("expired lockouts did not make room")
	}
}
