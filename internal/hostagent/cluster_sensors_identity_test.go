package hostagent

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/sensors"
	"github.com/rs/zerolog"
)

// syncBuffer is a goroutine-safe log sink: peers are collected in parallel.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

const identityTestSensorsJSON = `{
	"coretemp-isa-0000":{
		"Adapter": "ISA adapter",
		"Package id 0":{"temp1_input": 48.000}
	}
}`

// fakePeerSSH emulates OpenSSH identity selection: the peer accepts the
// connection only when an offered -i identity is one it trusts. ssh's default
// identities are not tried once any -i is given.
func fakePeerSSH(trusted string, calls *[][]string, mu *sync.Mutex) func(context.Context, string, ...string) (string, error) {
	return func(ctx context.Context, name string, arg ...string) (string, error) {
		if name == "pvesh" {
			return `[
				{"type":"node","name":"pve1","ip":"10.0.0.1","local":1,"online":1},
				{"type":"node","name":"pve2","ip":"10.0.0.2","local":0,"online":1}
			]`, nil
		}
		if name != "ssh" {
			return "", errors.New("unexpected command " + name)
		}
		mu.Lock()
		*calls = append(*calls, append([]string(nil), arg...))
		mu.Unlock()
		for i := 0; i+1 < len(arg); i++ {
			if arg[i] == "-i" && arg[i+1] == trusted {
				return identityTestSensorsJSON, nil
			}
		}
		return "root@10.0.0.2: Permission denied (publickey,password).\r\n", errors.New("exit status 255")
	}
}

func bothKeysExist(name string) (os.FileInfo, error) {
	if name == "/root/.ssh/id_ed25519" || name == "/root/.ssh/id_rsa" {
		return nil, nil
	}
	return nil, os.ErrNotExist
}

// #3064: with an unrelated Ed25519 key present, a cluster whose pvecm trust
// is the RSA key must still yield peer temperatures.
func TestCollectClusterSensors_OffersEveryRootIdentity(t *testing.T) {
	t.Parallel()
	for _, trusted := range []string{"/root/.ssh/id_rsa", "/root/.ssh/id_ed25519"} {
		t.Run(trusted, func(t *testing.T) {
			var calls [][]string
			var mu sync.Mutex
			a := &Agent{
				logger: zerolog.Nop(),
				cfg:    Config{EnableProxmox: true},
				collector: &mockCollector{
					goos:                    "linux",
					commandCombinedOutputFn: fakePeerSSH(trusted, &calls, &mu),
					statFn:                  bothKeysExist,
					sensorsParseFn: func(jsonStr string) (*sensors.TemperatureData, error) {
						return sensors.Parse(jsonStr)
					},
				},
			}

			result := a.collectClusterSensors(context.Background())
			if len(result) != 1 || result[0].NodeName != "pve2" {
				t.Fatalf("expected pve2 peer temperatures with %s trusted, got %+v", trusted, result)
			}
			if len(calls) != 1 {
				t.Fatalf("expected one ssh invocation, got %d", len(calls))
			}
			got := strings.Join(calls[0], " ")
			if !strings.Contains(got, "-i /root/.ssh/id_ed25519 -i /root/.ssh/id_rsa") {
				t.Fatalf("ssh did not offer both identities in order: %s", got)
			}
		})
	}
}

func TestCollectClusterSensors_WarnsOncePerPeerFailure(t *testing.T) {
	t.Parallel()
	var calls [][]string
	var mu sync.Mutex
	var logs syncBuffer
	now := time.Date(2026, 12, 3, 23, 0, 0, 0, time.UTC)
	trusted := "/root/.ssh/id_other"
	collector := &mockCollector{
		goos: "linux",
		nowFn: func() time.Time {
			return now
		},
		statFn: bothKeysExist,
		sensorsParseFn: func(jsonStr string) (*sensors.TemperatureData, error) {
			return sensors.Parse(jsonStr)
		},
	}
	collector.commandCombinedOutputFn = func(ctx context.Context, name string, arg ...string) (string, error) {
		return fakePeerSSH(trusted, &calls, &mu)(ctx, name, arg...)
	}
	a := &Agent{
		logger:    zerolog.New(&logs).Level(zerolog.DebugLevel),
		cfg:       Config{EnableProxmox: true},
		collector: collector,
	}

	warnings := func() int { return strings.Count(logs.String(), `"level":"warn"`) }

	for i := 0; i < 3; i++ {
		if result := a.collectClusterSensors(context.Background()); len(result) != 0 {
			t.Fatalf("expected no peer temperatures while authentication is refused, got %+v", result)
		}
	}
	if got := warnings(); got != 1 {
		t.Fatalf("expected one warning across repeated failures, got %d:\n%s", got, logs.String())
	}
	out := logs.String()
	for _, want := range []string{`"peer":"pve2"`, `"reason":"authentication refused"`, "--disable-cluster-peer-sensors", "/root/.ssh/id_rsa"} {
		if !strings.Contains(out, want) {
			t.Fatalf("warning missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Permission denied") {
		t.Fatalf("peer ssh output must not be logged:\n%s", out)
	}

	// The same failure repeats at warn level only after the interval.
	now = now.Add(clusterPeerFailureWarnInterval)
	a.collectClusterSensors(context.Background())
	if got := warnings(); got != 2 {
		t.Fatalf("expected a second warning after the interval, got %d", got)
	}

	// Recovery is reported once, and a later failure warns again at once.
	trusted = "/root/.ssh/id_rsa"
	if result := a.collectClusterSensors(context.Background()); len(result) != 1 {
		t.Fatalf("expected peer temperatures after recovery, got %+v", result)
	}
	if !strings.Contains(logs.String(), "recovered") {
		t.Fatalf("expected a recovery message:\n%s", logs.String())
	}
	a.collectClusterSensors(context.Background())
	if strings.Count(logs.String(), "recovered") != 1 {
		t.Fatalf("recovery must be reported once:\n%s", logs.String())
	}
	trusted = "/root/.ssh/id_other"
	a.collectClusterSensors(context.Background())
	if got := warnings(); got != 3 {
		t.Fatalf("expected a fresh warning after recovery, got %d", got)
	}
}

func TestClassifyClusterPeerFailure(t *testing.T) {
	t.Parallel()
	expired, cancel := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer cancel()
	tests := []struct {
		name   string
		ctx    context.Context
		output string
		err    error
		want   string
	}{
		{"auth", context.Background(), "root@10.0.0.2: Permission denied (publickey).", errors.New("exit status 255"), clusterPeerFailureAuth},
		{"refused", context.Background(), "ssh: connect to host 10.0.0.2 port 22: Connection refused", errors.New("exit status 255"), clusterPeerFailureConnect},
		{"deadline", expired, "", errors.New("signal: killed"), clusterPeerFailureTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyClusterPeerFailure(tt.ctx, tt.output, tt.err); got != tt.want {
				t.Fatalf("classifyClusterPeerFailure() = %q, want %q", got, tt.want)
			}
		})
	}
}
