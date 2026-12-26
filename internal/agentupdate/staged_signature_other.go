//go:build (!unix || aix) && !windows

package agentupdate

import "github.com/rcourtman/pulse-go-rewrite/internal/updatesignature"

func verifyStagedSignature(path, signature string, _ int64) error {
	return updatesignature.VerifyFile(path, signature)
}
