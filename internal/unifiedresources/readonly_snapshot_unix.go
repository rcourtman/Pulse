//go:build unix

package unifiedresources

import (
	"fmt"
	"io"
	"os"
	"syscall"
)

func readRegularSQLiteSnapshotFile(path string, maxBytes int64) ([]byte, os.FileInfo, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("refusing to read non-regular sqlite file %q", path)
	}
	if info.Size() > maxBytes {
		return nil, nil, fmt.Errorf("%w: %q is %d bytes (limit %d)", ErrReadOnlyStoreTooLarge, path, info.Size(), maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, nil, fmt.Errorf("%w: %q exceeds %d bytes", ErrReadOnlyStoreTooLarge, path, maxBytes)
	}
	return data, info, nil
}
