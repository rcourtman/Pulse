package logging

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/rs/zerolog/pkgerrors"
	"golang.org/x/term"
)

type ctxKey string

const (
	requestIDKey ctxKey = "logging_request_id"

	// journalLevelPrefixEnv is set only by the Pulse systemd service. It keeps
	// container, terminal, file, and live-UI log payloads unchanged while
	// allowing systemd to assign the JSON stream its real zerolog priority.
	journalLevelPrefixEnv = "PULSE_LOG_JOURNAL_LEVEL_PREFIX"

	bytesPerMB        int64 = 1024 * 1024
	defaultMaxSizeMB        = 100
	defaultMaxAgeDays       = 30
	maxDurationDays         = int((1<<63 - 1) / int64(24*time.Hour))
	maxSafeSizeMB     int64 = (1<<63 - 1) / bytesPerMB

	logFilePerm os.FileMode = 0600
	logDirPerm  os.FileMode = 0700
)

// Config controls logger initialization and behavior.
// Use this to configure output format, verbosity level, file rotation,
// and other logging preferences for the application.
type Config struct {
	Format     string // "json", "console", or "auto"
	Level      string // "debug", "info", "warn", "error"
	Component  string // optional component name
	FilePath   string // optional log file path
	MaxSizeMB  int    // rotate after this size (MB)
	MaxAgeDays int    // keep rotated logs for this many days
	Compress   bool   // gzip rotated logs
}

var (
	mu            sync.RWMutex
	lifecycleMu   sync.Mutex
	baseLogger    zerolog.Logger
	baseWriter    io.Writer = os.Stderr
	baseComponent string
	stderrSink    *diagnosticSink
	stderrRetired bool
	fileSink      *diagnosticSink
	globalSink    = &dynamicWriter{writer: os.Stderr}

	defaultTimeFmt = time.RFC3339
)

type dynamicWriter struct {
	mu     sync.RWMutex
	writer io.Writer
}

func (w *dynamicWriter) SetWriter(writer io.Writer) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if writer == nil {
		writer = io.Discard
	}
	w.writer = writer
}

func (w *dynamicWriter) Write(p []byte) (int, error) {
	return w.WriteLevel(zerolog.NoLevel, p)
}

func (w *dynamicWriter) WriteLevel(level zerolog.Level, p []byte) (int, error) {
	w.mu.RLock()
	writer := w.writer
	w.mu.RUnlock()
	if writer == nil {
		return len(p), nil
	}
	if levelWriter, ok := writer.(zerolog.LevelWriter); ok {
		return levelWriter.WriteLevel(level, p)
	}
	return writer.Write(p)
}

// journalLevelWriter emits the syslog priority prefix understood by systemd
// when SyslogLevelPrefix=true. systemd strips the prefix before storing the
// message, so the retained MESSAGE remains the original JSON log record.
type journalLevelWriter struct {
	writer io.Writer
}

const journalPriorityPrefixSize = len("<0>")

func journalFrameSize(payloadSize int) (int, bool) {
	if payloadSize < 0 || payloadSize > math.MaxInt-journalPriorityPrefixSize {
		return 0, false
	}
	return journalPriorityPrefixSize + payloadSize, true
}

func (w journalLevelWriter) Write(p []byte) (int, error) {
	return w.WriteLevel(zerolog.InfoLevel, p)
}

func (w journalLevelWriter) WriteLevel(level zerolog.Level, p []byte) (int, error) {
	size, ok := journalFrameSize(len(p))
	if !ok {
		return 0, errors.New("journal log record is too large to prefix")
	}
	message := make([]byte, size)
	message[0], message[1], message[2] = '<', byte('0'+journalPriority(level)), '>'
	copy(message[journalPriorityPrefixSize:], p)

	written, err := w.writer.Write(message)
	if err != nil {
		return 0, err
	}
	if written != len(message) {
		return 0, io.ErrShortWrite
	}
	return len(p), nil
}

func journalPriority(level zerolog.Level) int {
	switch level {
	case zerolog.PanicLevel:
		return 0 // emerg
	case zerolog.FatalLevel:
		return 2 // crit
	case zerolog.ErrorLevel:
		return 3 // err
	case zerolog.WarnLevel:
		return 4 // warning
	case zerolog.DebugLevel, zerolog.TraceLevel:
		return 7 // debug
	default:
		return 6 // info, nolevel, and forward-compatible unknown levels
	}
}

type componentHook struct{}

func (componentHook) Run(event *zerolog.Event, _ zerolog.Level, _ string) {
	mu.RLock()
	component := baseComponent
	mu.RUnlock()

	if component != "" {
		event.Str("component", component)
	}
}

var (
	nowFn           = time.Now
	isTerminalFn    = term.IsTerminal
	mkdirAllFn      = os.MkdirAll
	chmodFn         = os.Chmod
	openFileFn      = os.OpenFile
	openFn          = os.Open
	statFn          = os.Stat
	lstatFn         = os.Lstat
	readDirFn       = os.ReadDir
	renameFn        = os.Rename
	removeFn        = os.Remove
	copyFn          = io.Copy
	gzipNewWriterFn = gzip.NewWriter
	statFileFn      = func(file *os.File) (os.FileInfo, error) { return file.Stat() }
	chmodFileFn     = func(file *os.File, mode os.FileMode) error { return file.Chmod(mode) }
	closeFileFn     = func(file *os.File) error { return file.Close() }
	compressFn      = compressAndRemove
)

var (
	defaultStatFileFn  = statFileFn
	defaultCloseFileFn = closeFileFn
)

func init() {
	baseWriter = io.MultiWriter(baseWriter, GetBroadcaster())
	globalSink.SetWriter(baseWriter)
	zerolog.TimeFieldFormat = defaultTimeFmt
	zerolog.ErrorStackMarshaler = pkgerrors.MarshalStack
	baseLogger = newBaseLogger()
	log.Logger = baseLogger
}

func newBaseLogger() zerolog.Logger {
	return zerolog.New(globalSink).Hook(componentHook{}).With().Timestamp().Logger()
}

// NewStandaloneLogger creates a logger with an independent output chain and
// optional rotating file sink. Unlike Init, it does not replace package-global
// logging state, so long-lived service binaries can retain their own file sink
// even when imported server/config packages reconfigure the global logger.
func NewStandaloneLogger(cfg Config, output io.Writer) (zerolog.Logger, io.Closer, error) {
	if output == nil {
		output = os.Stderr
	}

	writer := output
	fileWriter, err := newRollingFileWriter(cfg)
	if err != nil {
		return zerolog.Logger{}, nil, err
	}
	var closer io.Closer
	if fileWriter != nil {
		// Put the durable sink first. Windows services may inherit an invalid
		// stdout/stderr handle; io.MultiWriter stops on the first writer error,
		// so console-first ordering would silently starve the service log.
		writer = io.MultiWriter(fileWriter, writer)
		if candidate, ok := fileWriter.(io.Closer); ok {
			closer = candidate
		}
	}

	context := zerolog.New(writer).With().Timestamp()
	if component := strings.TrimSpace(cfg.Component); component != "" {
		context = context.Str("component", component)
	}
	return context.Logger(), closer, nil
}

// Init configures server diagnostics. Only the lifecycle caller waits for
// file setup/replacement; concurrent producers never wait for sink I/O.
func Init(cfg Config) zerolog.Logger {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()

	writer, formatWarning := selectWriter(cfg.Format)
	level, levelWarning := parseLevel(cfg.Level)
	if strings.EqualFold(strings.TrimSpace(os.Getenv(journalLevelPrefixEnv)), "true") {
		writer = journalLevelWriter{writer: writer}
	}
	target, ok := writer.(zerolog.LevelWriter)
	if !ok {
		target = zerolog.LevelWriterAdapter{Writer: writer}
	}
	if diagnosticStopped(stderrSink) {
		stderrSink = newDiagnosticSink(nil, nil)
		stderrRetired = false
	}
	output := diagnosticOutput{stderrTarget: target}
	if !stderrRetired {
		output.stderr = stderrSink
	}
	// Keep using the same stderr worker across reconfiguration, so a stalled
	// stream never creates competing writers or delays file output.
	mu.Lock()
	zerolog.SetGlobalLevel(level)
	baseComponent = strings.TrimSpace(cfg.Component)
	setBaseWriter(output)
	mu.Unlock()

	// File diagnostics go to the same bounded stderr queue as regular
	// stderr records, never through the file sink or live-log broadcaster.
	warnFile := output.warnStderr
	// Configuration fallbacks use the same stderr-only queue as rolling
	// warnings. Neither a blocked sink nor its formatting can delay Init.
	output.warnStderr(formatWarning)
	output.warnStderr(levelWarning)
	reportFileFailure := func(err error) {
		warnFile("Diagnostic log file unavailable: " + err.Error())
	}
	if fileSink != nil {
		fileSink.stop()
		waitForDiagnosticDrain(fileSink.done)
	}
	if !diagnosticStopped(fileSink) {
		// Never open a competing writer while the previous one may still
		// be accessing the same path.
		reportFileFailure(errors.New("previous writer did not drain"))
		return baseLogger
	}
	fileSink = nil
	if fileWriter, err := newRollingFileWriterWithWarning(cfg, warnFile); err != nil {
		reportFileFailure(err)
	} else if fileWriter != nil {
		closer, _ := fileWriter.(io.Closer)
		fileSink = newDiagnosticSink(closer, reportFileFailure)
		configured := output
		configured.file = fileSink
		configured.fileTarget = zerolog.LevelWriterAdapter{Writer: fileWriter}
		mu.Lock()
		setBaseWriter(configured)
		mu.Unlock()
	}
	return baseLogger
}

func setBaseWriter(writer io.Writer) {
	baseWriter = writer
	globalSink.SetWriter(writer)
}

// Shutdown drains accepted records and closes file output when possible.
// A permanently blocked writer cannot prevent server shutdown; only its one
// worker can remain behind, and it retains ownership until the write returns.
func Shutdown() {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()

	mu.Lock()
	setBaseWriter(io.MultiWriter(os.Stderr, GetBroadcaster()))
	mu.Unlock()

	var stderrDone, fileDone <-chan struct{}
	if fileSink != nil {
		fileSink.stop()
		fileDone = fileSink.done
	}
	if stderrSink != nil {
		stderrSink.stop()
		stderrRetired = true
		stderrDone = stderrSink.done
	}
	waitForDiagnosticDrain(stderrDone, fileDone)
	if diagnosticStopped(fileSink) {
		fileSink = nil
	}
	if diagnosticStopped(stderrSink) {
		stderrSink = nil
	}
	GetBroadcaster().Shutdown()
}

// IsLevelEnabled reports whether the provided level is enabled for logging.
func IsLevelEnabled(level zerolog.Level) bool {
	return level >= zerolog.GlobalLevel()
}

// WithRequestID stores (or generates) a request ID on the context.
func WithRequestID(ctx context.Context, requestID string) (context.Context, string) {
	if ctx == nil {
		ctx = context.Background()
	}
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		requestID = uuid.NewString()
	}
	return context.WithValue(ctx, requestIDKey, requestID), requestID
}

func parseLevel(level string) (zerolog.Level, string) {
	normalized := strings.ToLower(strings.TrimSpace(level))
	switch normalized {
	case "", "info":
		return zerolog.InfoLevel, ""
	case "debug":
		return zerolog.DebugLevel, ""
	case "trace":
		return zerolog.TraceLevel, ""
	case "warn", "warning":
		return zerolog.WarnLevel, ""
	case "error":
		return zerolog.ErrorLevel, ""
	case "fatal":
		return zerolog.FatalLevel, ""
	case "panic":
		return zerolog.PanicLevel, ""
	case "disabled":
		return zerolog.Disabled, ""
	default:
		return zerolog.InfoLevel, fmt.Sprintf("logging: invalid level %q; using %q", normalized, "info")
	}
}

func selectWriter(format string) (io.Writer, string) {
	format = strings.ToLower(strings.TrimSpace(format))
	switch format {
	case "console":
		return newConsoleWriter(os.Stderr), ""
	case "json":
		return os.Stderr, ""
	case "auto", "":
		if isTerminal(os.Stderr) {
			return newConsoleWriter(os.Stderr), ""
		}
		return os.Stderr, ""
	default:
		return os.Stderr, fmt.Sprintf("logging: invalid format %q; using %q", format, "json")
	}
}

func newConsoleWriter(out io.Writer) io.Writer {
	return zerolog.ConsoleWriter{
		Out:        out,
		TimeFormat: defaultTimeFmt,
	}
}

func isTerminal(file *os.File) bool {
	if file == nil {
		return false
	}
	return isTerminalFn(int(file.Fd()))
}

// A nil warning callback retains the standalone writer's synchronous stderr
// diagnostics. A configured writer supplies a bounded, nonrecursive callback.
type fileWarning func(string)

func (warn fileWarning) printf(format string, args ...any) {
	if warn == nil {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
		return
	}
	warn(fmt.Sprintf(format, args...))
}

type rollingFileWriter struct {
	mu          sync.Mutex
	path        string
	file        *os.File
	currentSize int64
	maxBytes    int64
	maxAge      time.Duration
	compress    bool
	warn        fileWarning
}

func newRollingFileWriter(cfg Config) (io.Writer, error) {
	return newRollingFileWriterWithWarning(cfg, nil)
}

func newRollingFileWriterWithWarning(cfg Config, warn fileWarning) (io.Writer, error) {
	path := strings.TrimSpace(cfg.FilePath)
	if path == "" {
		return nil, nil
	}
	path = filepath.Clean(path)

	dir := filepath.Dir(path)
	if err := ensureOwnerOnlyDir(dir); err != nil {
		return nil, fmt.Errorf("create log directory: %w", err)
	}
	if err := validateExistingRegularFile(path); err != nil {
		return nil, fmt.Errorf("validate log file path: %w", err)
	}

	writer := &rollingFileWriter{
		path:     path,
		maxBytes: normalizeMaxBytes(cfg.MaxSizeMB, warn),
		maxAge:   normalizeMaxAge(cfg.MaxAgeDays, warn),
		compress: cfg.Compress,
		warn:     warn,
	}

	if err := writer.openOrCreateLocked(); err != nil {
		return nil, fmt.Errorf("initialize rolling log file %s: %w", path, err)
	}
	writer.cleanupOldFiles()
	return writer, nil
}

func normalizeMaxBytes(sizeMB int, warn fileWarning) int64 {
	if sizeMB <= 0 {
		warn.printf("logging: invalid max size %dMB; using default %dMB", sizeMB, defaultMaxSizeMB)
		return int64(defaultMaxSizeMB) * bytesPerMB
	}
	if int64(sizeMB) > maxSafeSizeMB {
		warn.printf("logging: max size %dMB exceeds supported limit; using default %dMB", sizeMB, defaultMaxSizeMB)
		return int64(defaultMaxSizeMB) * bytesPerMB
	}
	return int64(sizeMB) * bytesPerMB
}

func normalizeMaxAge(days int, warn fileWarning) time.Duration {
	switch {
	case days < 0:
		warn.printf("logging: invalid max age %dd; using default %dd", days, defaultMaxAgeDays)
		days = defaultMaxAgeDays
	case days == 0:
		return 0
	}
	if days > maxDurationDays {
		warn.printf("logging: max age %dd exceeds supported limit; clamping to %dd", days, maxDurationDays)
		days = maxDurationDays
	}
	return time.Duration(days) * 24 * time.Hour
}

func (w *rollingFileWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := w.openOrCreateLocked(); err != nil {
		return 0, fmt.Errorf("open log file %s for write: %w", w.path, err)
	}

	if w.maxBytes > 0 && w.currentSize+int64(len(p)) > w.maxBytes {
		if err := w.rotateLocked(); err != nil {
			return 0, fmt.Errorf("rotate log file %s: %w", w.path, err)
		}
	}

	n, err := w.file.Write(p)
	if n > 0 {
		w.currentSize += int64(n)
	}
	if err != nil {
		return n, fmt.Errorf("write log file %s: %w", w.path, err)
	}
	return n, nil
}

func (w *rollingFileWriter) openOrCreateLocked() error {
	if w.file != nil {
		return nil
	}
	if err := validateExistingRegularFile(w.path); err != nil {
		return fmt.Errorf("validate log file path: %w", err)
	}

	file, err := openFileFn(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, logFilePerm)
	if err != nil {
		return fmt.Errorf("open log file: %w", err)
	}
	if err := chmodFileFn(file, logFilePerm); err != nil {
		_ = closeFileFn(file)
		return fmt.Errorf("secure log file permissions: %w", err)
	}
	w.file = file

	info, err := statFileFn(file)
	if err != nil {
		w.currentSize = 0
		w.warn.printf("logging: stat %s failed; continuing with size=0: %v", w.path, err)
		return nil
	}
	w.currentSize = info.Size()
	return nil
}

func (w *rollingFileWriter) rotateLocked() error {
	if err := w.closeLocked(); err != nil {
		return fmt.Errorf("close log file %s before rotation: %w", w.path, err)
	}

	if _, err := statFn(w.path); err == nil {
		rotated := unusedRotatedPath(fmt.Sprintf("%s.%s", w.path, nowFn().Format("20060102-150405")))
		if err := renameFn(w.path, rotated); err != nil {
			w.warn.printf("log rotation: rename %s -> %s failed: %v", w.path, rotated, err)
		} else if w.compress {
			go compressFn(rotated, w.warn)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		w.warn.printf("log rotation: stat %s failed: %v", w.path, err)
	}

	w.cleanupOldFiles()
	if err := w.openOrCreateLocked(); err != nil {
		return fmt.Errorf("reopen log file %s after rotation: %w", w.path, err)
	}
	return nil
}

// unusedRotatedPath numbers path when an earlier rotation already has that
// timestamp, since renaming onto the earlier file would discard its lines. The
// compressed name counts too: it replaces the plain one in the background.
func unusedRotatedPath(path string) string {
	taken := func(candidate string) bool {
		for _, name := range []string{candidate, candidate + ".gz"} {
			if _, err := lstatFn(name); err == nil {
				return true
			}
		}
		return false
	}
	candidate := path
	for n := 1; taken(candidate); n++ {
		candidate = fmt.Sprintf("%s-%d", path, n)
	}
	return candidate
}

func (w *rollingFileWriter) closeLocked() error {
	if w.file == nil {
		return nil
	}
	err := closeFileFn(w.file)
	w.file = nil
	w.currentSize = 0
	if err != nil {
		return fmt.Errorf("close log file %s: %w", w.path, err)
	}
	return nil
}

func (w *rollingFileWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.closeLocked()
}

func (w *rollingFileWriter) cleanupOldFiles() {
	if w.maxAge <= 0 {
		return
	}

	dir := filepath.Dir(w.path)
	base := filepath.Base(w.path)
	prefix := base + "."
	cutoff := nowFn().Add(-w.maxAge)

	entries, err := readDirFn(dir)
	if err != nil {
		w.warn.printf("logging: read rotated log directory %s failed: %v", dir, err)
		return
	}

	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			w.warn.printf("logging: read metadata for rotated log %s failed: %v", filepath.Join(dir, name), err)
			continue
		}
		if info.ModTime().Before(cutoff) {
			fullPath := filepath.Join(dir, name)
			if err := removeFn(fullPath); err != nil {
				w.warn.printf("logging: remove old rotated log %s failed: %v", fullPath, err)
			}
		}
	}
}

func compressAndRemove(path string, warn fileWarning) {
	if err := validateExistingRegularFile(path); err != nil {
		return
	}
	in, err := openFn(path)
	if err != nil {
		warn.printf("logging: open rotated log %s for compression failed: %v", path, err)
		return
	}
	defer func() {
		if err := in.Close(); err != nil {
			warn.printf("logging: close rotated log reader %s failed: %v", path, err)
		}
	}()

	outPath := path + ".gz"
	if err := validateExistingRegularFile(outPath); err != nil {
		if !isMissingPathError(err) {
			return
		}
	}
	out, err := openFileFn(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		warn.printf("logging: open gzip output %s failed: %v", outPath, err)
		return
	}

	gw := gzipNewWriterFn(out)
	if _, err = copyFn(gw, in); err != nil {
		if closeErr := gw.Close(); closeErr != nil {
			warn.printf("logging: close gzip writer %s after copy failure failed: %v", outPath, closeErr)
		}
		if closeErr := out.Close(); closeErr != nil {
			warn.printf("logging: close gzip output %s after copy failure failed: %v", outPath, closeErr)
		}
		warn.printf("logging: compress rotated log %s failed: %v", path, err)
		return
	}
	if err := gw.Close(); err != nil {
		if closeErr := out.Close(); closeErr != nil {
			warn.printf("logging: close gzip output %s after gzip close failure failed: %v", outPath, closeErr)
		}
		warn.printf("logging: finalize gzip stream %s failed: %v", outPath, err)
		return
	}
	if err := out.Close(); err != nil {
		warn.printf("logging: close gzip output %s failed: %v", outPath, err)
		return
	}
	if err := removeFn(path); err != nil {
		warn.printf("logging: remove uncompressed rotated log %s failed: %v", path, err)
	}
}

func ensureOwnerOnlyDir(dir string) error {
	if err := mkdirAllFn(dir, logDirPerm); err != nil {
		return err
	}
	info, err := lstatFn(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing symlink directory path %q", dir)
	}
	return chmodFn(dir, logDirPerm)
}

func validateExistingRegularFile(path string) error {
	info, err := lstatFn(path)
	if err != nil {
		if isMissingPathError(err) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing symlink file path %q", path)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("non-regular file path %q", path)
	}
	return nil
}

func isMissingPathError(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}
