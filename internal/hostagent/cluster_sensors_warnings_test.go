package hostagent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

// pvesh is a Perl program, and Perl prints this on every run when the host's
// configured locale is not installed. The command still works.
const perlLocaleWarning = `cat >&2 <<'EOF'
perl: warning: Setting locale failed.
perl: warning: Please check that your locale settings:
	LANG = "sv_SE.UTF-8"
    are supported and installed on your system.
perl: warning: Falling back to the standard locale ("C").
EOF
`

func TestClusterPeersAreFoundDespiteWarnings(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	bin := t.TempDir()
	for name, script := range map[string]string{
		"pvesh": perlLocaleWarning + `echo '[{"type":"node","name":"pve2","ip":"10.0.0.2","local":0,"online":1}]'`,
		"ssh": `case "$*" in *10.0.0.3*) echo "root@10.0.0.3: Permission denied (publickey)." >&2; exit 255;; esac
echo "bash: warning: setlocale: LC_ALL: cannot change locale (sv_SE.UTF-8)" >&2
echo '{"coretemp-isa-0000":{"Adapter":"ISA adapter","Package id 0":{"temp1_input":48.0}}}'`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	a := &Agent{collector: &defaultCollector{}, logger: zerolog.Nop()}

	peers, err := a.discoverClusterPeers(context.Background())
	if err != nil || len(peers) != 1 || peers[0].Name != "pve2" {
		t.Errorf("peers = %+v, err = %v", peers, err)
	}
	sensors, err := a.collectPeerSensors(context.Background(), clusterPeer{IP: "10.0.0.2"}, nil)
	if err != nil || len(sensors.TemperatureCelsius) == 0 {
		t.Errorf("peer sensors = %+v, err = %v", sensors, err)
	}
	// A refused login still says so, for the warning that names the cause.
	_, err = a.collectPeerSensors(context.Background(), clusterPeer{IP: "10.0.0.3"}, nil)
	peerErr, ok := err.(*clusterPeerReadError)
	if !ok || !strings.Contains(peerErr.output, "Permission denied") {
		t.Errorf("refused login: %v", err)
	}
}
