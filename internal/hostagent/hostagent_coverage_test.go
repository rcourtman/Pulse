package hostagent

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/hostmetrics"
	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	"github.com/rs/zerolog"
)

func TestAgent_ApplyRemoteConfig_Direct(t *testing.T) {
	t.Parallel()
	mc := &mockCollector{}
	logger := zerolog.Nop()
	a, _ := New(Config{
		APIToken:       "token",
		PulseURL:       "https://pulse",
		EnableCommands: true,
		Collector:      mc,
		Logger:         &logger,
	})
	if a != nil {
		a.applyRemoteConfig(true)
		a.applyRemoteConfig(false)
	}
}

func TestAgent_Run_ImmediateCancel(t *testing.T) {
	t.Parallel()
	mc := &mockCollector{metricsFn: func(ctx context.Context, exclude []string) (hostmetrics.Snapshot, error) {
		return hostmetrics.Snapshot{}, nil
	}}
	logger := zerolog.Nop()
	a, _ := New(Config{
		APIToken:  "token",
		PulseURL:  "https://pulse",
		Interval:  1 * time.Second,
		Collector: mc,
		Logger:    &logger,
	})
	if a != nil {
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // cancel immediately
		_ = a.Run(ctx)
	}
}

func TestAgent_Run_ProcessError(t *testing.T) {
	t.Parallel()
	mc := &mockCollector{
		metricsFn: func(ctx context.Context, exclude []string) (hostmetrics.Snapshot, error) {
			return hostmetrics.Snapshot{}, fmt.Errorf("collection fail")
		},
	}
	logger := zerolog.Nop()
	a, _ := New(Config{
		APIToken:  "token",
		PulseURL:  "https://pulse",
		Interval:  1 * time.Millisecond,
		Collector: mc,
		Logger:    &logger,
	})
	if a != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		defer cancel()
		_ = a.Run(ctx)
	}
}

func TestAgent_RunOnce_Coverage(t *testing.T) {
	t.Parallel()
	mc := &mockCollector{metricsFn: func(ctx context.Context, exclude []string) (hostmetrics.Snapshot, error) {
		return hostmetrics.Snapshot{}, nil
	}}
	logger := zerolog.Nop()
	a, _ := New(Config{
		APIToken:  "token",
		PulseURL:  "https://pulse",
		RunOnce:   true,
		Collector: mc,
		Logger:    &logger,
	})
	if a != nil {
		a.httpClient = &http.Client{Transport: &coverageMockTransport{statusCode: 200}}
		_ = a.Run(context.Background())
	}
}

func TestIsHexString(t *testing.T) {
	t.Parallel()
	if !utils.IsHexString("abc123") {
		t.Errorf("expected true for abc123")
	}
	if utils.IsHexString("xyz") {
		t.Errorf("expected false for xyz")
	}
}

func TestAgent_RunProxmoxSetup(t *testing.T) {
	t.Parallel()
	mc := &mockCollector{}
	logger := zerolog.Nop()
	a, _ := New(Config{
		APIToken:  "token",
		PulseURL:  "https://pulse",
		Collector: mc,
		Logger:    &logger,
	})
	if a != nil {
		a.httpClient = &http.Client{Transport: &coverageMockTransport{statusCode: 200}}
		a.runProxmoxSetup(context.Background())
	}
}

type coverageMockTransport struct {
	statusCode int
}

func (m *coverageMockTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: m.statusCode,
		Body:       http.NoBody,
		Header:     make(http.Header),
	}, nil
}

func TestAgent_ApplyRemoteConfig_DefersCommandStartWithoutRunContext(t *testing.T) {
	t.Parallel()
	started := make(chan struct{}, 1)

	mc := &mockCollector{}
	logger := zerolog.Nop()
	a, _ := New(Config{
		APIToken:       "token",
		PulseURL:       "https://pulse",
		EnableCommands: true,
		Collector:      mc,
		Logger:         &logger,
		runCommandClientFn: func(_ *CommandClient, ctx context.Context) error {
			started <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		},
	})
	if a == nil {
		t.Fatal("expected agent")
	}

	a.applyRemoteConfig(true)
	if a.commandClient == nil {
		t.Fatal("expected command client to be configured")
	}

	select {
	case <-started:
		t.Fatal("command client should not start before run context is available")
	default:
	}

	parentCtx, cancel := context.WithCancel(context.Background())
	a.commandClientMu.Lock()
	a.commandClientParentCtx = parentCtx
	a.commandClientMu.Unlock()
	a.startCommandClient(a.commandClient)
	select {
	case <-started:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("expected command client to start")
	}

	cancel()
	a.stopCommandClient(true)
}

func TestAgent_CommandClientLifecycle_StopCancelsContext(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	stopped := make(chan struct{})

	mc := &mockCollector{}
	logger := zerolog.Nop()
	a, _ := New(Config{
		APIToken:       "token",
		PulseURL:       "https://pulse",
		EnableCommands: true,
		Collector:      mc,
		Logger:         &logger,
		runCommandClientFn: func(_ *CommandClient, ctx context.Context) error {
			close(started)
			<-ctx.Done()
			close(stopped)
			return ctx.Err()
		},
	})
	if a == nil {
		t.Fatal("expected agent")
	}
	if a.commandClient == nil {
		t.Fatal("expected command client")
	}

	parentCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.commandClientMu.Lock()
	a.commandClientParentCtx = parentCtx
	a.commandClientMu.Unlock()
	a.startCommandClient(a.commandClient)

	select {
	case <-started:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("expected command client run loop to start")
	}

	a.stopCommandClient(true)

	select {
	case <-stopped:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("expected command client context to be canceled")
	}

	if a.commandClient != nil {
		t.Fatal("expected command client to be cleared")
	}
}
