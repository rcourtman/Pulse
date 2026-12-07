package monitoring

import (
	"context"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"strings"
	"testing"
)

func TestAlertShutdownDiagnosticsBoundedAndContentFree(t *testing.T) {
	t.Parallel()
	// Multiple occurrences of a frame in one goroutine still count as one.
	// Neither the header, argument values nor paths belong in CI diagnostics.
	stacks := []byte("goroutine 981 [semacquire]:\nexample.(*Monitor).Start(0xPRIVATE)\n /private/fixture.go:42\nexample.(*Monitor).Start(0xPRIVATE)\n\n" +
		"goroutine 982 [chan receive]:\nexample.(*Monitor).checkMockAlerts(0xPRIVATE)\nexample.blockFirstShutdownAlert.func1(0xPRIVATE)\n /private/fixture.go:99\n\n" +
		"goroutine 983 [sleep]:\nother.unrelated(0xPRIVATE)\n")
	for _, truncated := range []bool{false, true} {
		got := formatAlertShutdownDiagnostics(stacks, truncated)
		for _, want := range []string{"(*Monitor).Start(=1", "(*Monitor).checkMockAlerts(=1", "blockFirstShutdownAlert.func=1", "(*Monitor).stopMockMetricsSampler(=0"} {
			if !strings.Contains(got, want) {
				t.Errorf("missing %q in %s", want, got)
			}
		}
		for _, withheld := range []string{"981", "982", "PRIVATE", "/private", "unrelated", "semacquire"} {
			if strings.Contains(got, withheld) {
				t.Errorf("raw stack detail %q escaped fixed-frame diagnostics", withheld)
			}
		}
		if strings.Contains(got, "truncated=true") != truncated {
			t.Error("stack truncation must be explicit")
		}
		if len(got) > 1024 {
			t.Errorf("fixed diagnostic unexpectedly grew to %d bytes", len(got))
		}
	}
}

func TestAlertShutdownDiagnosticsObserveBlockedWriter(t *testing.T) {
	configureAlertShutdownFixture(t)
	monitor, err := New(&config.Config{DataPath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	entered, unblock := blockFirstShutdownAlert(t, monitor)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); monitor.Start(ctx, nil) }()
	t.Cleanup(func() {
		cancel()
		unblock()
		awaitAlertShutdown(t, done, "diagnostic fixture failed to drain")
		monitor.Stop()
	})
	awaitAlertShutdown(t, entered, "diagnostic fixture did not reach the writer")
	got := alertShutdownDiagnostics()
	for _, want := range []string{"(*Monitor).Start(=1", "(*Monitor).checkMockAlerts(=1", "blockFirstShutdownAlert.func=1"} {
		if !strings.Contains(got, want) {
			t.Errorf("live blocked writer missing %q in %s", want, got)
		}
	}
	t.Log(got)
	cancel()
	unblock()
	awaitAlertShutdown(t, done, "diagnostic fixture failed to join the released writer")
}
