//go:build (unix && !aix) || windows

package agentupdate

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"

	mmap "github.com/edsrzf/mmap-go"

	"github.com/rcourtman/pulse-go-rewrite/internal/updatesignature"
)

// The verifier needs the complete signed message. Map only the finished,
// private staging file so the OS can reclaim its pages under pressure. In
// particular, release the mapping before starting any executable probe.
func verifyStagedSignature(path, signature string, written int64) (err error) {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || written <= 0 || written > maxBinarySize || info.Size() != written {
		return errors.New("invalid staged executable size or file type")
	}
	data, err := mmap.MapRegion(file, int(written), mmap.RDONLY, 0, 0)
	if err != nil {
		return fmt.Errorf("map staged executable: %w", err)
	}
	defer func() {
		if unmapErr := data.Unmap(); unmapErr != nil {
			err = errors.Join(err, fmt.Errorf("unmap staged executable: %w", unmapErr))
		}
	}()
	return verifyMappedSignature(path, info, data, signature)
}

func verifyMappedSignature(path string, before os.FileInfo, data []byte, signature string) (err error) {
	// A truncated file or a storage error can fault a mapped read. Treat
	// that as a failed verification, scoped to this goroutine and call.
	previous := debug.SetPanicOnFault(true)
	defer debug.SetPanicOnFault(previous)
	defer func() {
		if p := recover(); p != nil {
			fault, ok := p.(interface {
				runtime.Error
				Addr() uintptr
			})
			if !ok || fault.Addr() == 0 {
				panic(p)
			}
			err = fmt.Errorf("read staged executable: %w", fault)
		}
	}()
	if err := updatesignature.VerifyBytes(data, signature); err != nil {
		return err
	}
	// Some systems keep mapped pages readable after a file is shortened.
	// Check the file the probe will actually open, even on a successful read.
	after, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return errors.New("staged executable changed during verification")
	}
	return nil
}
