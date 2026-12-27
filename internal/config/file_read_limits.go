package config

import (
	"errors"
	"fmt"
	"io"
)

const (
	// Metadata files are local state; bound reads to limit memory pressure from
	// tampered files while still allowing large but legitimate datasets.
	maxGuestMetadataFileSizeBytes  int64 = 16 * 1024 * 1024
	maxHostMetadataFileSizeBytes   int64 = 16 * 1024 * 1024
	maxDockerMetadataFileSizeBytes int64 = 16 * 1024 * 1024
	maxHostContinuityFileSizeBytes int64 = 16 * 1024 * 1024
	// Reports stop growing the file below the full limit, new hosts first.
	// Removing a host adds to its entry, so without room that reports cannot
	// use, nothing could be removed from a full file.
	maxHostContinuityNewHostBytes int64 = 12 * 1024 * 1024
	maxHostContinuityReportBytes  int64 = 14 * 1024 * 1024
	maxSmallTallyFileSizeBytes    int64 = 4 * 1024 * 1024

	// host_metadata.json holds two things: annotations, which every signed-in
	// user may write for any host ID, and each host's command policy. Writes
	// through HostMetadataStore.Set stop growing the file here, so that they
	// cannot use up the room SetCommandsEnabled needs for a policy change.
	maxHostAnnotationsFileSizeBytes = maxHostMetadataFileSizeBytes / 2
)

// ErrMetadataFileTooLarge is returned when a metadata change is refused
// because the file holding it would outgrow what its loader reads back.
var ErrMetadataFileTooLarge = errors.New("metadata file size limit reached")

var (
	maxConfigStateFileSizeBytes int64 = 16 * 1024 * 1024
	maxConfigSliceFileSizeBytes int64 = 32 * 1024 * 1024
	maxAPITokensFileSizeBytes   int64 = 32 * 1024 * 1024
)

// ErrFileTooLarge is returned when a regular file exceeds its read size cap.
var ErrFileTooLarge = errors.New("file exceeds max size")

// checkMetadataFileSize refuses a metadata snapshot its loader would not read
// back. A store that cannot read its file starts empty and replaces the file
// at its next write, so one oversized write would cost every record in it.
func checkMetadataFileSize(fileName string, data []byte, maxBytes int64) error {
	if int64(len(data)) > maxBytes {
		return fmt.Errorf("%w: %s would be %d bytes, over the %d byte limit", ErrMetadataFileTooLarge, fileName, len(data), maxBytes)
	}
	return nil
}

// readLimitedRegularFileFS reads from the configured filesystem with a strict
// max-size limit and rejects non-regular files.
// ReadLimitedRegularFile opens path non-blockingly on Unix, verifies it is a
// regular file, and reads at most maxBytes bytes (failing on FIFOs, devices,
// directories, or oversized files).
func ReadLimitedRegularFile(path string, maxBytes int64) ([]byte, error) {
	return readLimitedRegularFileFS(defaultFileSystem{}, path, maxBytes)
}

func readLimitedRegularFileFS(fs FileSystem, path string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, fmt.Errorf("invalid max file size %d", maxBytes)
	}

	if fs == nil {
		fs = defaultFileSystem{}
	}

	if _, isDefault := fs.(defaultFileSystem); isDefault {
		f, err := openRegularFileNonBlocking(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("refusing to read non-regular file %q", path)
		}
		if info.Size() > maxBytes {
			return nil, fmt.Errorf("%w: file %q exceeds %d bytes", ErrFileTooLarge, path, maxBytes)
		}
		data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > maxBytes {
			return nil, fmt.Errorf("%w: file %q exceeds %d bytes", ErrFileTooLarge, path, maxBytes)
		}
		return data, nil
	}

	// Custom FileSystem wrappers (such as test counters that embed nil FileSystem
	// and override only ReadFile) cannot be probed via fs.Stat safely. Real OS
	// paths already use the non-blocking defaultFileSystem branch above.
	data, err := fs.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: file %q exceeds %d bytes", ErrFileTooLarge, path, maxBytes)
	}

	return data, nil
}
