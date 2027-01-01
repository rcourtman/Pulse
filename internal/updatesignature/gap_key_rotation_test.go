package updatesignature

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
)

func trustKeys(t *testing.T, keys string) {
	t.Helper()
	original := EmbeddedTrustedPublicKeys
	t.Cleanup(func() { EmbeddedTrustedPublicKeys = original })
	EmbeddedTrustedPublicKeys = keys
}

func newSigningKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return public, private
}

// While the release key is being changed, a build trusts the old and the new
// key. Files signed with either must verify, or installed servers and agents
// stop updating; a file signed with any other key must not.
func TestEveryTrustedKeyVerifiesDuringKeyRotationAndNoOther(t *testing.T) {
	oldPublic, oldKey := newSigningKey(t)
	newPublic, newKey := newSigningKey(t)
	_, foreignKey := newSigningKey(t)

	asPEM := func(key ed25519.PublicKey) string {
		der, err := x509.MarshalPKIXPublicKey(key)
		if err != nil {
			t.Fatalf("marshal key: %v", err)
		}
		return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	}
	encode := base64.StdEncoding.EncodeToString
	for name, trusted := range map[string]string{
		"comma separated": encode(oldPublic) + ", " + encode(newPublic),
		"PEM blocks":      asPEM(oldPublic) + asPEM(newPublic),
	} {
		t.Run(name, func(t *testing.T) {
			trustKeys(t, trusted)
			for signer, tc := range map[string]struct {
				key     ed25519.PrivateKey
				trusted bool
			}{"old key": {oldKey, true}, "new key": {newKey, true}, "foreign key": {foreignKey, false}} {
				signature, err := SignBytes([]byte("release"), tc.key)
				if err != nil {
					t.Fatalf("sign: %v", err)
				}
				if err := VerifyBytes([]byte("release"), signature); (err == nil) != tc.trusted {
					t.Errorf("%s: VerifyBytes = %v, want accepted = %t", signer, err, tc.trusted)
				}
			}
		})
	}
}

// A build without a trusted key must refuse every signature rather than
// accept any, also when only separators were configured.
func TestVerificationFailsWithoutATrustedKey(t *testing.T) {
	_, key := newSigningKey(t)
	signature, err := SignBytes([]byte("release"), key)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	for _, trusted := range []string{"", "  ", ",", "-----BEGIN PUBLIC KEY-----"} {
		trustKeys(t, trusted)
		if err := VerifyBytes([]byte("release"), signature); err == nil {
			t.Errorf("signature accepted with trusted keys %q", trusted)
		}
	}
}

// Installers refuse a script whose saved signature belongs to another version,
// so a changed file or a missing signature must count as not matching.
func TestFileMatchesSidecarOnlyForTheSignedContent(t *testing.T) {
	public, key := newSigningKey(t)
	trustKeys(t, base64.StdEncoding.EncodeToString(public))
	path := filepath.Join(t.TempDir(), "install.sh")
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(path, "version one")
	if FileMatchesSidecar(path) {
		t.Error("a file without a signature was reported as matching")
	}
	signature, err := SignFile(path, key)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	write(path+".sig", signature+"\n")
	if !FileMatchesSidecar(path) {
		t.Error("the signed file was reported as not matching")
	}
	write(path, "version two")
	if FileMatchesSidecar(path) {
		t.Error("a changed file was reported as matching its old signature")
	}
}
