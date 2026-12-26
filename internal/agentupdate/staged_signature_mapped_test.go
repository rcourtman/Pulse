//go:build (unix && !aix) || windows

package agentupdate

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	mmap "github.com/edsrzf/mmap-go"
)

func TestStagedSignatureRejectsAChangedFile(t *testing.T) {
	key := configureTrustedUpdateSigningKey(t)
	path := filepath.Join(t.TempDir(), "pulse-agent")
	data := bytes.Repeat([]byte{0x51}, os.Getpagesize())
	signature := signedUpdateHeader(t, data, key)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyStagedSignature(path, signature, int64(len(data)+1)); err == nil {
		t.Fatal("a change in size must stop verification")
	}
	if err := verifyStagedSignature(path, signature, int64(len(data))); err != nil {
		t.Fatal(err)
	}
	data[0]++
	if err := verifyStagedSignature(path, signedUpdateHeader(t, data, key), int64(len(data))); err == nil {
		t.Fatal("verified the wrong contents")
	}
	if runtime.GOOS == "windows" {
		// Windows refuses to truncate a mapped file. Both the success
		// and failure paths above must have released their views.
		if err := os.Truncate(path, 0); err != nil {
			t.Fatal(err)
		}
		return
	}

	// Simulate loss of the backing file after it was mapped. Reading the
	// missing page must fail verification without bringing down the agent.
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	mapping, err := mmap.MapRegion(f, len(data), mmap.RDONLY, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := mapping.Unmap(); err != nil {
			t.Errorf("release truncated mapping: %v", err)
		}
	}()
	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}
	if err := verifyMappedSignature(path, before, mapping, signature); err == nil {
		t.Fatal("verified a truncated executable")
	}
}
