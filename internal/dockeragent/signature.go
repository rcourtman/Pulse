package dockeragent

import (
	"github.com/rcourtman/pulse-go-rewrite/internal/updatesignature"
)

// verifyFileSignature reads the file and verifies its signature.
func verifyFileSignature(path string, signatureBase64 string) error {
	return updatesignature.VerifyFile(path, signatureBase64)
}
