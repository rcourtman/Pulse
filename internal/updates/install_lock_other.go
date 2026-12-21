//go:build !unix

package updates

func resolveInstallLockDir() string {
	return ""
}

func acquireInstallDirLock(_ string) (func(), error) {
	return func() {}, nil
}
