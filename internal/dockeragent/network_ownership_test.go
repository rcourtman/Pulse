package dockeragent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

func TestNetworkUpdateCAOwnership(t *testing.T) {
	root := t.TempDir()
	members := []docker.NetworkMember{{Name: "gluetun", Running: true}, {Name: "byparr", Running: true}, {Name: "idle"}}
	check := func(want error) {
		t.Helper()
		if got := checkNetworkOwnership(root, members); got != want {
			t.Fatalf("ownership: got %v, want %v", got, want)
		}
	}
	write := func(path, body string) {
		t.Helper()
		f := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(f), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check(nil) // non-Unraid
	write("etc/unraid-version", "version=7.4.1")
	check(docker.CAUnknown) // flash not mounted
	write("boot/config/plugins/other", "")
	write("usr/local/emhttp/plugins/other", "")
	write("proc/1/comm", "init\n")
	check(nil)
	write("usr/local/emhttp/plugins/"+caPlugin+"/scripts/updateDocker.php", "")
	check(docker.CAUnknown)
	path := "boot/config/plugins/" + caPlugin + "/" + caSettings
	const disjoint = `{"global":{"dockerUpdateAll":"no"},"containers":{"other":{"name":"other"}}}`
	for _, tt := range []struct {
		body string
		want error
	}{
		{disjoint, nil},
		{`{"global":{"dockerUpdateAll":"yes"},"containers":[]}`, docker.CASelected},
		{`{"global":{"dockerUpdateAll":"no"},"containers":[]}`, nil},
		{`{"global":{"dockerUpdateAll":"no"},"containers":{"byparr":{"name":"byparr","update":"no"}}}`, docker.CASelected},
		{`{"global":{"dockerUpdateAll":"no"},"containers":{"idle":{"name":"idle"}}}`, docker.CASelected},
		{`{"global":{"dockerUpdateAll":"no"},"containers":{"gluetun":{"name":"gluetun"}}}`, docker.CASelected},
		{`{"global":{"dockerUpdateAll":"no"},"containers":{"idle":null}}`, docker.CAUnknown},
		{`{"global":{"dockerUpdateAll":"no"},"containers":null}`, docker.CAUnknown},
		{`{"global":{"dockerUpdateAll":true},"containers":[]}`, docker.CAUnknown},
		{`{"containers":{}}`, docker.CAUnknown},
		{`{`, docker.CAUnknown},
		{disjoint + strings.Repeat(" ", 1<<20), docker.CAUnknown},
	} {
		write(path, tt.body)
		check(tt.want)
	}
	write(path, disjoint)
	write("proc/3/comm", "php\n")
	write("proc/3/cmdline", "php\x00/other.php\x00")
	check(nil)
	write("proc/3/cmdline", "/usr/bin/php\x00/usr/local/emhttp/plugins/ca.update.applications/scripts/updateDocker.php\x00")
	check(docker.CARunning)
	write("proc/3/cmdline", "php\x00/other.php\x00")
	check(nil)
}
