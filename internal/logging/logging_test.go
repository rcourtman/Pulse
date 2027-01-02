package logging

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/rs/zerolog/pkgerrors"
	"golang.org/x/term"
)

func resetLoggingState() {
	Shutdown()
	mu.Lock()
	defer mu.Unlock()

	baseWriter = os.Stderr
	baseComponent = ""
	globalSink.SetWriter(baseWriter)
	baseLogger = newBaseLogger()
	log.Logger = baseLogger
	zerolog.TimeFieldFormat = defaultTimeFmt
	zerolog.ErrorStackMarshaler = pkgerrors.MarshalStack
	zerolog.SetGlobalLevel(zerolog.InfoLevel)
	nowFn = time.Now
	isTerminalFn = term.IsTerminal
	mkdirAllFn = os.MkdirAll
	chmodFn = os.Chmod
	openFileFn = os.OpenFile
	openFn = os.Open
	statFn = os.Stat
	lstatFn = os.Lstat
	readDirFn = os.ReadDir
	renameFn = os.Rename
	removeFn = os.Remove
	copyFn = io.Copy
	gzipNewWriterFn = gzip.NewWriter
	statFileFn = defaultStatFileFn
	chmodFileFn = func(file *os.File, mode os.FileMode) error { return file.Chmod(mode) }
	closeFileFn = defaultCloseFileFn
	compressFn = compressAndRemove

	GetBroadcaster().Shutdown()
}

func TestInitJSONFormatSetsLevelAndComponent(t *testing.T) {
	t.Cleanup(resetLoggingState)

	Init(Config{
		Format:    "json",
		Level:     "debug",
		Component: "apiserver",
	})

	mu.RLock()
	defer mu.RUnlock()

	target, ok := baseWriter.(diagnosticOutput).stderrTarget.(zerolog.LevelWriterAdapter)
	if !ok || target.Writer != os.Stderr {
		t.Fatalf("expected JSON target to be stderr, got %#v", baseWriter)
	}

	if zerolog.GlobalLevel() != zerolog.DebugLevel {
		t.Fatalf("expected global level debug, got %s", zerolog.GlobalLevel())
	}

	if baseComponent != "apiserver" {
		t.Fatalf("expected base component apiserver, got %s", baseComponent)
	}

	if !reflect.DeepEqual(log.Logger, baseLogger) {
		t.Fatal("expected global log.Logger to match baseLogger")
	}
}

func TestJournalLevelWriterMapsZerologLevelsToSystemdPriorities(t *testing.T) {
	tests := []struct {
		name     string
		level    zerolog.Level
		priority string
	}{
		{name: "trace", level: zerolog.TraceLevel, priority: "<7>"},
		{name: "debug", level: zerolog.DebugLevel, priority: "<7>"},
		{name: "info", level: zerolog.InfoLevel, priority: "<6>"},
		{name: "warn", level: zerolog.WarnLevel, priority: "<4>"},
		{name: "error", level: zerolog.ErrorLevel, priority: "<3>"},
		{name: "fatal", level: zerolog.FatalLevel, priority: "<2>"},
		{name: "panic", level: zerolog.PanicLevel, priority: "<0>"},
		{name: "no level", level: zerolog.NoLevel, priority: "<6>"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			writer := journalLevelWriter{writer: &output}
			payload := []byte(`{"message":"kept as json"}` + "\n")

			n, err := writer.WriteLevel(tt.level, payload)
			if err != nil {
				t.Fatalf("WriteLevel error: %v", err)
			}
			if n != len(payload) {
				t.Fatalf("WriteLevel n = %d, want %d", n, len(payload))
			}
			if got, want := output.String(), tt.priority+string(payload); got != want {
				t.Fatalf("output = %q, want %q", got, want)
			}
		})
	}
}

func TestJournalFrameSizeBoundaries(t *testing.T) {
	for _, tc := range []struct {
		payload int
		want    int
		ok      bool
	}{
		{payload: -1},
		{payload: 0, want: 3, ok: true},
		{payload: math.MaxInt - 3, want: math.MaxInt, ok: true},
		{payload: math.MaxInt - 2},
		{payload: math.MaxInt},
	} {
		got, ok := journalFrameSize(tc.payload)
		if got != tc.want || ok != tc.ok {
			t.Errorf("journalFrameSize(%d) = (%d, %t), want (%d, %t)", tc.payload, got, ok, tc.want, tc.ok)
		}
	}
}

type journalTestWriter func([]byte) (int, error)

func (w journalTestWriter) Write(p []byte) (int, error) { return w(p) }

func TestJournalLevelWriterWriteResult(t *testing.T) {
	sinkErr := errors.New("sink write failed")
	for _, tc := range []struct {
		name    string
		payload string
		partial bool
		sinkErr error
		wantErr error
	}{
		{name: "framed payload", payload: "record\n"},
		{name: "empty payload"},
		{name: "short write", payload: "record\n", partial: true, wantErr: io.ErrShortWrite},
		{name: "sink error", payload: "record\n", partial: true, sinkErr: sinkErr, wantErr: sinkErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			writer := journalLevelWriter{writer: journalTestWriter(func(p []byte) (int, error) {
				calls++
				if got, want := string(p), "<6>"+tc.payload; got != want {
					t.Errorf("sink write = %q, want %q", got, want)
				}
				if tc.partial {
					return len(p) - 1, tc.sinkErr
				}
				return len(p), tc.sinkErr
			})}
			wantN := len(tc.payload)
			if tc.wantErr != nil {
				wantN = 0
			}
			n, err := writer.Write([]byte(tc.payload))
			if calls != 1 || n != wantN || err != tc.wantErr {
				t.Fatalf("Write = (%d calls, %d, %v), want (1 call, %d, %v)", calls, n, err, wantN, tc.wantErr)
			}
		})
	}
}

func TestInitJournaldPriorityOnlyPrefixesServiceStream(t *testing.T) {
	t.Cleanup(resetLoggingState)
	t.Setenv(journalLevelPrefixEnv, "true")

	originalStderr := os.Stderr
	readPipe, writePipe, err := os.Pipe()
	if err != nil {
		t.Fatalf("create stderr pipe: %v", err)
	}
	os.Stderr = writePipe
	t.Cleanup(func() {
		os.Stderr = originalStderr
		_ = readPipe.Close()
		_ = writePipe.Close()
	})

	logPath := filepath.Join(t.TempDir(), "pulse.log")
	logger := Init(Config{
		Format:     "json",
		Level:      "info",
		FilePath:   logPath,
		MaxSizeMB:  1,
		MaxAgeDays: 1,
	})
	logger.Warn().Msg("journal severity check")
	Shutdown()

	if err := writePipe.Close(); err != nil {
		t.Fatalf("close stderr writer: %v", err)
	}
	streamOutput, err := io.ReadAll(readPipe)
	if err != nil {
		t.Fatalf("read stderr output: %v", err)
	}
	if !bytes.HasPrefix(streamOutput, []byte(`<4>{`)) {
		t.Fatalf("journal stream output = %q, want warning prefix before JSON", streamOutput)
	}

	fileOutput, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read file log: %v", err)
	}
	if bytes.HasPrefix(fileOutput, []byte(`<4>`)) {
		t.Fatalf("file log must not contain journal prefix: %q", fileOutput)
	}
	if !bytes.Contains(fileOutput, []byte(`"level":"warn"`)) {
		t.Fatalf("file log lost structured level: %q", fileOutput)
	}

	history := GetBroadcaster().GetHistory()
	if len(history) == 0 {
		t.Fatal("expected live log history entry")
	}
	latest := history[len(history)-1]
	if strings.HasPrefix(latest, "<4>") {
		t.Fatalf("live UI log must not contain journal prefix: %q", latest)
	}
	if !strings.Contains(latest, `"level":"warn"`) {
		t.Fatalf("live UI log lost structured level: %q", latest)
	}
}

func TestInitConsoleFormatUsesConsoleWriter(t *testing.T) {
	t.Cleanup(resetLoggingState)

	Init(Config{
		Format: "console",
		Level:  "info",
	})

	mu.RLock()
	defer mu.RUnlock()

	target, ok := baseWriter.(diagnosticOutput).stderrTarget.(zerolog.LevelWriterAdapter)
	if !ok {
		t.Fatalf("expected a console target, got %#v", baseWriter)
	}
	if console, ok := target.Writer.(zerolog.ConsoleWriter); !ok || console.Out != os.Stderr {
		t.Fatalf("expected a console writer to stderr, got %#v", target)
	}
}

func TestInitAutoFormatWithPipe(t *testing.T) {
	t.Cleanup(resetLoggingState)

	origStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create pipe: %v", err)
	}
	os.Stderr = w
	defer func() {
		os.Stderr = origStderr
		_ = r.Close()
		_ = w.Close()
	}()

	Init(Config{
		Format: "auto",
		Level:  "info",
	})

	mu.RLock()
	defer mu.RUnlock()

	target, ok := baseWriter.(diagnosticOutput).stderrTarget.(zerolog.LevelWriterAdapter)
	if !ok || target.Writer != w {
		t.Fatalf("expected JSON target to be pipe, got %#v", baseWriter)
	}
}

func TestWithRequestID(t *testing.T) {
	t.Cleanup(resetLoggingState)

	Init(Config{
		Format: "json",
		Level:  "info",
	})

	ctx, generated := WithRequestID(nil, "")
	if generated == "" {
		t.Fatal("expected generated request id")
	}
	if ctx == nil {
		t.Fatal("expected non-nil context")
	}

	ctx2, id := WithRequestID(nil, "custom-123")
	if id != "custom-123" {
		t.Fatalf("expected custom-123, got %s", id)
	}
	if ctx2 == nil {
		t.Fatal("expected non-nil context")
	}
}

func TestWithRequestIDTrimsWhitespace(t *testing.T) {
	t.Cleanup(resetLoggingState)

	Init(Config{})

	_, id := WithRequestID(nil, "   ")
	if id == "" {
		t.Fatal("expected generated id for whitespace input")
	}
}

func TestInitThreadSafety(t *testing.T) {
	t.Cleanup(resetLoggingState)

	var wg sync.WaitGroup
	configs := []Config{
		{Format: "json", Level: "debug", Component: "worker"},
		{Format: "json", Level: "warn", Component: "api"},
	}

	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			Init(configs[idx%len(configs)])
		}(i)
	}
	wg.Wait()

	mu.RLock()
	defer mu.RUnlock()

	// Ensure baseLogger is valid and global logger matches it.
	if reflect.DeepEqual(baseLogger, zerolog.Logger{}) {
		t.Fatal("expected initialized base logger")
	}
	if !reflect.DeepEqual(log.Logger, baseLogger) {
		t.Fatal("expected global log.Logger to match baseLogger after concurrent init")
	}
}

func TestInitThreadSafetyWithGlobalLogging(t *testing.T) {
	t.Cleanup(resetLoggingState)

	configs := []Config{
		{Format: "json", Level: "debug", Component: "worker"},
		{Format: "json", Level: "info", Component: "api"},
		{Format: "json", Level: "warn", Component: "server"},
	}

	var wg sync.WaitGroup
	start := make(chan struct{})

	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			for j := 0; j < 20; j++ {
				Init(configs[(worker+j)%len(configs)])
				log.Info().Int("worker", worker).Int("iteration", j).Msg("concurrent init log")
			}
		}(i)
	}

	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			for j := 0; j < 40; j++ {
				log.Info().Int("worker", worker).Int("iteration", j).Msg("concurrent global log")
			}
		}(i)
	}

	close(start)
	wg.Wait()
}

func TestIsLevelEnabled(t *testing.T) {
	t.Cleanup(resetLoggingState)

	// Set global level to Info
	zerolog.SetGlobalLevel(zerolog.InfoLevel)

	if !IsLevelEnabled(zerolog.InfoLevel) {
		t.Fatal("expected info level to be enabled")
	}
	if !IsLevelEnabled(zerolog.WarnLevel) {
		t.Fatal("expected warn level to be enabled")
	}
	if !IsLevelEnabled(zerolog.ErrorLevel) {
		t.Fatal("expected error level to be enabled")
	}
	if IsLevelEnabled(zerolog.DebugLevel) {
		t.Fatal("expected debug level to be disabled")
	}

	// Change to debug level
	zerolog.SetGlobalLevel(zerolog.DebugLevel)
	if !IsLevelEnabled(zerolog.DebugLevel) {
		t.Fatal("expected debug level to be enabled after setting global level")
	}
}

func TestRollingFileWriter(t *testing.T) {
	t.Cleanup(resetLoggingState)

	dir := t.TempDir()
	logFile := dir + "/test.log"

	cfg := Config{
		Format:     "json",
		Level:      "info",
		FilePath:   logFile,
		MaxSizeMB:  1,
		MaxAgeDays: 7,
		Compress:   false,
	}

	Init(cfg)

	// Write some log output
	log.Info().Msg("test message")
	Shutdown()

	// Check file exists (this confirms rolling file writer was created)
	if _, err := os.Stat(logFile); os.IsNotExist(err) {
		t.Fatal("expected log file to be created")
	}

	// Check file has content
	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("failed to read log file: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("expected log file to have content")
	}
}

func TestNewStandaloneLoggerWritesIndependentRotatingFile(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "pulse-agent.log")
	var console bytes.Buffer
	logger, closer, err := NewStandaloneLogger(Config{
		Component:  "pulse-agent",
		FilePath:   logFile,
		MaxSizeMB:  1,
		MaxAgeDays: 1,
		Compress:   true,
	}, &console)
	if err != nil {
		t.Fatalf("NewStandaloneLogger error: %v", err)
	}
	if closer == nil {
		t.Fatal("expected standalone file closer")
	}

	logger.Info().Str("version", "test.1").Msg("service started")
	if err := closer.Close(); err != nil {
		t.Fatalf("close standalone logger: %v", err)
	}

	fileContent, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read standalone log: %v", err)
	}
	for label, content := range map[string]string{
		"console": console.String(),
		"file":    string(fileContent),
	} {
		if !strings.Contains(content, `"component":"pulse-agent"`) ||
			!strings.Contains(content, `"version":"test.1"`) ||
			!strings.Contains(content, `"message":"service started"`) {
			t.Fatalf("%s output missing structured event: %s", label, content)
		}
	}
}

type failingLogWriter struct{}

func (failingLogWriter) Write([]byte) (int, error) {
	return 0, errors.New("console handle unavailable")
}

func TestNewStandaloneLoggerPrioritizesFileWhenConsoleFails(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "pulse-agent.log")
	logger, closer, err := NewStandaloneLogger(Config{
		Component:  "pulse-agent",
		FilePath:   logFile,
		MaxSizeMB:  1,
		MaxAgeDays: 1,
	}, failingLogWriter{})
	if err != nil {
		t.Fatalf("NewStandaloneLogger error: %v", err)
	}
	if closer == nil {
		t.Fatal("expected standalone file closer")
	}

	logger.Info().Msg("service survives invalid console")
	if err := closer.Close(); err != nil {
		t.Fatalf("close standalone logger: %v", err)
	}
	content, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read standalone log: %v", err)
	}
	if !strings.Contains(string(content), `"message":"service survives invalid console"`) {
		t.Fatalf("durable log did not receive event after console failure: %s", content)
	}
}

func TestInitClosesPreviousRollingFileWriter(t *testing.T) {
	t.Cleanup(resetLoggingState)

	dir := t.TempDir()
	logFile := filepath.Join(dir, "app.log")
	closeCalls := 0
	closeFileFn = func(file *os.File) error {
		closeCalls++
		return file.Close()
	}

	Init(Config{Format: "json", FilePath: logFile})
	Init(Config{Format: "json", FilePath: logFile})

	if closeCalls != 1 {
		t.Fatalf("expected previous file writer to be closed once, got %d", closeCalls)
	}
}

func TestShutdownClosesActiveRollingFileWriterAndSubscribers(t *testing.T) {
	t.Cleanup(resetLoggingState)

	dir := t.TempDir()
	logFile := filepath.Join(dir, "app.log")
	closeCalls := 0
	closeFileFn = func(file *os.File) error {
		closeCalls++
		return file.Close()
	}

	Init(Config{Format: "json", FilePath: logFile})
	_, ch, _ := GetBroadcaster().Subscribe()

	Shutdown()
	Shutdown()

	if closeCalls != 1 {
		t.Fatalf("expected active file writer to be closed once, got %d", closeCalls)
	}
	if fileSink != nil {
		t.Fatal("expected file sink to be cleared after shutdown")
	}

	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("expected subscriber channel to be closed on shutdown")
		}
	default:
		t.Fatal("expected subscriber channel to be closed immediately")
	}
}

func TestParseLevelDefaults(t *testing.T) {
	tests := []struct {
		input string
		want  zerolog.Level
	}{
		{"", zerolog.InfoLevel},
		{"debug", zerolog.DebugLevel},
		{"DEBUG", zerolog.DebugLevel},
		{"trace", zerolog.TraceLevel},
		{"info", zerolog.InfoLevel},
		{"INFO", zerolog.InfoLevel},
		{"warn", zerolog.WarnLevel},
		{"warning", zerolog.WarnLevel},
		{"WARN", zerolog.WarnLevel},
		{"error", zerolog.ErrorLevel},
		{"ERROR", zerolog.ErrorLevel},
		{"fatal", zerolog.FatalLevel},
		{"panic", zerolog.PanicLevel},
		{"disabled", zerolog.Disabled},
		{"unknown", zerolog.InfoLevel},
	}

	for _, tc := range tests {
		got, warning := parseLevel(tc.input)
		if got != tc.want {
			t.Errorf("parseLevel(%q) = %v, want %v", tc.input, got, tc.want)
		}
		if tc.input != "unknown" && warning != "" {
			t.Errorf("parseLevel(%q) warned for a valid level: %q", tc.input, warning)
		}
	}
}

func TestParseLevelReportsInvalidValue(t *testing.T) {
	level, warning := parseLevel(" VERBOSE ")
	if level != zerolog.InfoLevel || warning != `logging: invalid level "verbose"; using "info"` {
		t.Fatalf("expected info fallback with invalid level warning, got %s, %q", level, warning)
	}
}

func TestSelectWriter(t *testing.T) {
	tests := []struct {
		format  string
		isTTY   bool
		wantErr bool
	}{
		{"json", false, false},
		{"console", false, false},
		{"auto", false, false},
	}

	for _, tc := range tests {
		w, warning := selectWriter(tc.format)
		if w == nil || warning != "" {
			t.Errorf("selectWriter(%q) = %v, %q; want usable writer without warning", tc.format, w, warning)
		}
	}
}

func TestSelectWriterAutoTerminal(t *testing.T) {
	t.Cleanup(resetLoggingState)
	isTerminalFn = func(int) bool { return true }

	w, warning := selectWriter("auto")
	if _, ok := w.(zerolog.ConsoleWriter); !ok || warning != "" {
		t.Fatalf("expected console writer without warning, got %#v, %q", w, warning)
	}
}

func TestSelectWriterReportsInvalidFormat(t *testing.T) {
	w, warning := selectWriter("pretty")
	if w != os.Stderr || warning != `logging: invalid format "pretty"; using "json"` {
		t.Fatalf("expected stderr fallback with invalid format warning, got %#v, %q", w, warning)
	}
}

func TestIsTerminalNil(t *testing.T) {
	t.Cleanup(resetLoggingState)

	if isTerminal(nil) {
		t.Fatal("expected nil file to report false")
	}
}

func TestNewRollingFileWriter_EmptyPath(t *testing.T) {
	t.Cleanup(resetLoggingState)

	writer, err := newRollingFileWriter(Config{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if writer != nil {
		t.Fatalf("expected nil writer, got %#v", writer)
	}
}

func TestNewRollingFileWriter_MkdirError(t *testing.T) {
	t.Cleanup(resetLoggingState)

	mkdirAllFn = func(string, os.FileMode) error {
		return errors.New("mkdir failed")
	}

	_, err := newRollingFileWriter(Config{FilePath: "/tmp/logs/test.log"})
	if err == nil {
		t.Fatal("expected error from mkdir")
	}
}

func TestNewRollingFileWriter_HardensDirectoryPermissions(t *testing.T) {
	t.Cleanup(resetLoggingState)

	root := t.TempDir()
	logDir := filepath.Join(root, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatalf("failed to create log dir: %v", err)
	}

	writer, err := newRollingFileWriter(Config{FilePath: filepath.Join(logDir, "app.log")})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	w, ok := writer.(*rollingFileWriter)
	if !ok {
		t.Fatalf("expected rollingFileWriter, got %#v", writer)
	}
	defer func() { _ = w.closeLocked() }()

	info, err := os.Stat(logDir)
	if err != nil {
		t.Fatalf("failed to stat log dir: %v", err)
	}
	if got := info.Mode().Perm(); got != logDirPerm {
		t.Fatalf("expected log dir mode %o, got %o", logDirPerm, got)
	}
}

func TestNewRollingFileWriter_RejectsSymlinkFile(t *testing.T) {
	t.Cleanup(resetLoggingState)

	root := t.TempDir()
	target := filepath.Join(root, "target.log")
	if err := os.WriteFile(target, []byte("data"), 0o600); err != nil {
		t.Fatalf("failed to create target file: %v", err)
	}
	link := filepath.Join(root, "symlink.log")
	requireSymlinkOrSkip(t, target, link)

	if _, err := newRollingFileWriter(Config{FilePath: link}); err == nil {
		t.Fatal("expected error for symlink log file path")
	}
}

func TestNewRollingFileWriter_RejectsSymlinkDir(t *testing.T) {
	t.Cleanup(resetLoggingState)

	root := t.TempDir()
	realDir := filepath.Join(root, "real-logs")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatalf("failed to create real log dir: %v", err)
	}
	linkDir := filepath.Join(root, "logs-link")
	requireSymlinkOrSkip(t, realDir, linkDir)

	if _, err := newRollingFileWriter(Config{FilePath: filepath.Join(linkDir, "app.log")}); err == nil {
		t.Fatal("expected error for symlink log directory path")
	}
}

func TestInitFileWriterError(t *testing.T) {
	t.Cleanup(resetLoggingState)

	mkdirAllFn = func(string, os.FileMode) error {
		return errors.New("mkdir failed")
	}

	Init(Config{
		Format:   "json",
		FilePath: "/tmp/logs/test.log",
	})
}

func TestNewRollingFileWriter_DefaultMaxSize(t *testing.T) {
	t.Cleanup(resetLoggingState)

	dir := t.TempDir()
	writer, err := newRollingFileWriter(Config{
		FilePath:  filepath.Join(dir, "app.log"),
		MaxSizeMB: 0,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	w, ok := writer.(*rollingFileWriter)
	if !ok {
		t.Fatalf("expected rollingFileWriter, got %#v", writer)
	}
	if w.maxBytes != int64(defaultMaxSizeMB)*bytesPerMB {
		t.Fatalf("expected default max bytes, got %d", w.maxBytes)
	}
	_ = w.closeLocked()
}

func TestNewRollingFileWriter_SecureDirectoryPermissions(t *testing.T) {
	t.Cleanup(resetLoggingState)

	var (
		called bool
		mode   os.FileMode
	)
	origMkdirAll := mkdirAllFn
	mkdirAllFn = func(path string, perm os.FileMode) error {
		called = true
		mode = perm
		return origMkdirAll(path, perm)
	}

	logFile := filepath.Join(t.TempDir(), "logs", "app.log")
	writer, err := newRollingFileWriter(Config{FilePath: logFile})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !called {
		t.Fatal("expected mkdirAllFn to be called")
	}
	if mode != 0o700 {
		t.Fatalf("expected log directory mode 0700, got %#o", mode)
	}
	w, ok := writer.(*rollingFileWriter)
	if !ok {
		t.Fatalf("expected rollingFileWriter, got %#v", writer)
	}
	if w.maxBytes != int64(defaultMaxSizeMB)*bytesPerMB {
		t.Fatalf("expected default max bytes, got %d", w.maxBytes)
	}
	_ = w.closeLocked()
}

func TestNewRollingFileWriter_MaxSizeOverflowUsesDefault(t *testing.T) {
	t.Cleanup(resetLoggingState)

	dir := t.TempDir()
	writer, err := newRollingFileWriter(Config{
		FilePath:  filepath.Join(dir, "app.log"),
		MaxSizeMB: int(maxSafeSizeMB + 1),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	w, ok := writer.(*rollingFileWriter)
	if !ok {
		t.Fatalf("expected rollingFileWriter, got %#v", writer)
	}
	if w.maxBytes != int64(defaultMaxSizeMB)*bytesPerMB {
		t.Fatalf("expected default max bytes, got %d", w.maxBytes)
	}
	_ = w.closeLocked()
}

func TestNewRollingFileWriter_NegativeMaxAgeUsesDefault(t *testing.T) {
	t.Cleanup(resetLoggingState)

	dir := t.TempDir()
	writer, err := newRollingFileWriter(Config{
		FilePath:   filepath.Join(dir, "app.log"),
		MaxSizeMB:  1,
		MaxAgeDays: -1,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	w, ok := writer.(*rollingFileWriter)
	if !ok {
		t.Fatalf("expected rollingFileWriter, got %#v", writer)
	}
	if w.maxAge != time.Duration(defaultMaxAgeDays)*24*time.Hour {
		t.Fatalf("expected default max age, got %s", w.maxAge)
	}
	_ = w.closeLocked()
}

func TestNewRollingFileWriter_ZeroMaxAgeDisablesCleanup(t *testing.T) {
	t.Cleanup(resetLoggingState)

	dir := t.TempDir()
	writer, err := newRollingFileWriter(Config{
		FilePath:   filepath.Join(dir, "app.log"),
		MaxSizeMB:  1,
		MaxAgeDays: 0,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	w, ok := writer.(*rollingFileWriter)
	if !ok {
		t.Fatalf("expected rollingFileWriter, got %#v", writer)
	}
	if w.maxAge != 0 {
		t.Fatalf("expected max age 0, got %s", w.maxAge)
	}
	_ = w.closeLocked()
}

func TestNewRollingFileWriter_MaxAgeOverflowClamps(t *testing.T) {
	t.Cleanup(resetLoggingState)

	dir := t.TempDir()
	writer, err := newRollingFileWriter(Config{
		FilePath:   filepath.Join(dir, "app.log"),
		MaxSizeMB:  1,
		MaxAgeDays: maxDurationDays + 1,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	w, ok := writer.(*rollingFileWriter)
	if !ok {
		t.Fatalf("expected rollingFileWriter, got %#v", writer)
	}
	if w.maxAge != time.Duration(maxDurationDays)*24*time.Hour {
		t.Fatalf("expected clamped max age, got %s", w.maxAge)
	}
	_ = w.closeLocked()
}

func TestNewRollingFileWriter_OpenError(t *testing.T) {
	t.Cleanup(resetLoggingState)

	openFileFn = func(string, int, os.FileMode) (*os.File, error) {
		return nil, errors.New("open failed")
	}

	_, err := newRollingFileWriter(Config{FilePath: filepath.Join(t.TempDir(), "app.log")})
	if err == nil {
		t.Fatal("expected error from openOrCreateLocked")
	}
}

func TestOpenOrCreateLocked_StatError(t *testing.T) {
	t.Cleanup(resetLoggingState)

	dir := t.TempDir()
	w := &rollingFileWriter{path: filepath.Join(dir, "app.log")}
	statFileFn = func(*os.File) (os.FileInfo, error) {
		return nil, errors.New("stat failed")
	}
	if err := w.openOrCreateLocked(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if w.currentSize != 0 {
		t.Fatalf("expected current size 0, got %d", w.currentSize)
	}
	_ = w.closeLocked()
}

func TestOpenOrCreateLocked_AlreadyOpen(t *testing.T) {
	t.Cleanup(resetLoggingState)

	file, err := os.CreateTemp(t.TempDir(), "log")
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}
	w := &rollingFileWriter{path: file.Name(), file: file}
	if err := w.openOrCreateLocked(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_ = w.closeLocked()
}

func TestOpenOrCreateLocked_HardensFilePermissions(t *testing.T) {
	t.Cleanup(resetLoggingState)

	path := filepath.Join(t.TempDir(), "app.log")
	if err := os.WriteFile(path, []byte("existing"), 0o644); err != nil {
		t.Fatalf("failed to create log file: %v", err)
	}

	w := &rollingFileWriter{path: path}
	if err := w.openOrCreateLocked(); err != nil {
		t.Fatalf("openOrCreateLocked error: %v", err)
	}
	defer func() { _ = w.closeLocked() }()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("failed to stat log file: %v", err)
	}
	if got := info.Mode().Perm(); got != logFilePerm {
		t.Fatalf("expected log file mode %o, got %o", logFilePerm, got)
	}
}

func TestRollingFileWriter_WriteOpenError(t *testing.T) {
	t.Cleanup(resetLoggingState)

	openFileFn = func(string, int, os.FileMode) (*os.File, error) {
		return nil, errors.New("open failed")
	}
	w := &rollingFileWriter{path: filepath.Join(t.TempDir(), "app.log")}
	if _, err := w.Write([]byte("data")); err == nil {
		t.Fatal("expected write error")
	}
}

func TestRollingFileWriter_WriteRotateError(t *testing.T) {
	t.Cleanup(resetLoggingState)

	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	callCount := 0
	openFileFn = func(name string, flag int, perm os.FileMode) (*os.File, error) {
		callCount++
		if callCount == 1 {
			return os.OpenFile(name, flag, perm)
		}
		return nil, errors.New("open failed")
	}
	w := &rollingFileWriter{path: path, maxBytes: 1}
	if _, err := w.Write([]byte("too big")); err == nil {
		t.Fatal("expected rotate error")
	}
}

func TestRollingFileWriter_RotateCompress(t *testing.T) {
	t.Cleanup(resetLoggingState)

	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
		t.Fatalf("failed to write file: %v", err)
	}

	w := &rollingFileWriter{path: path, maxBytes: 1, compress: true}
	if err := w.openOrCreateLocked(); err != nil {
		t.Fatalf("openOrCreateLocked error: %v", err)
	}

	ch := make(chan string, 1)
	compressFn = func(p string, _ fileWarning) { ch <- p }

	if err := w.rotateLocked(); err != nil {
		t.Fatalf("rotateLocked error: %v", err)
	}

	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("expected compress to be triggered")
	}
	_ = w.closeLocked()
}

// Two rotations can carry the same timestamp: a small size limit under debug
// logging, or the hour repeated when the clocks go back.
func TestRollingFileWriter_RotateKeepsEarlierFileWithSameTimestamp(t *testing.T) {
	for _, compress := range []bool{false, true} {
		t.Run(fmt.Sprintf("compress_%t", compress), func(t *testing.T) {
			t.Cleanup(resetLoggingState)
			fixed := time.Date(2026, 10, 25, 2, 30, 0, 0, time.Local)
			nowFn = func() time.Time { return fixed }
			compressed := make(chan struct{})
			compressFn = func(path string, warn fileWarning) {
				compressAndRemove(path, warn)
				compressed <- struct{}{}
			}

			dir := t.TempDir()
			path := filepath.Join(dir, "app.log")
			w := &rollingFileWriter{path: path, maxBytes: 6, compress: compress}
			t.Cleanup(func() { _ = w.Close() })
			lines := []string{"one\n", "two\n", "three\n", "four\n"}
			for i, line := range lines {
				if _, err := w.Write([]byte(line)); err != nil {
					t.Fatalf("write %q: %v", line, err)
				}
				if compress && i > 0 {
					<-compressed
				}
			}

			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatalf("read log directory: %v", err)
			}
			var kept strings.Builder
			for _, entry := range entries {
				file, err := os.Open(filepath.Join(dir, entry.Name()))
				if err != nil {
					t.Fatalf("open %s: %v", entry.Name(), err)
				}
				var reader io.Reader = file
				if strings.HasSuffix(entry.Name(), ".gz") {
					if reader, err = gzip.NewReader(file); err != nil {
						t.Fatalf("gunzip %s: %v", entry.Name(), err)
					}
				}
				data, err := io.ReadAll(reader)
				_ = file.Close()
				if err != nil {
					t.Fatalf("read %s: %v", entry.Name(), err)
				}
				kept.Write(data)
			}
			for _, line := range lines {
				if !strings.Contains(kept.String(), line) {
					t.Errorf("rotation lost %q; kept %q", line, kept.String())
				}
			}
		})
	}
}

func TestRollingFileWriter_RotateRenameError(t *testing.T) {
	t.Cleanup(resetLoggingState)

	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
		t.Fatalf("failed to write file: %v", err)
	}

	w := &rollingFileWriter{path: path, maxBytes: 1, compress: true}
	if err := w.openOrCreateLocked(); err != nil {
		t.Fatalf("openOrCreateLocked error: %v", err)
	}

	renameCalled := false
	renameFn = func(oldpath, newpath string) error {
		renameCalled = true
		return errors.New("rename failed")
	}

	compressCalled := make(chan struct{}, 1)
	compressFn = func(string, fileWarning) {
		compressCalled <- struct{}{}
	}

	if err := w.rotateLocked(); err != nil {
		t.Fatalf("rotateLocked error: %v", err)
	}
	if !renameCalled {
		t.Fatal("expected rename to be attempted")
	}

	select {
	case <-compressCalled:
		t.Fatal("expected compression to be skipped on rename error")
	default:
	}

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected log file to exist after rename failure: %v", err)
	}

	_ = w.closeLocked()
}

func TestRotateLockedCloseError(t *testing.T) {
	t.Cleanup(resetLoggingState)

	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatalf("failed to open file: %v", err)
	}
	w := &rollingFileWriter{path: path, file: file}
	closeFileFn = func(*os.File) error {
		return errors.New("close failed")
	}

	if err := w.rotateLocked(); err == nil {
		t.Fatal("expected close error")
	}
	_ = file.Close()
}

func TestCloseLocked(t *testing.T) {
	t.Cleanup(resetLoggingState)

	w := &rollingFileWriter{}
	if err := w.closeLocked(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	file, err := os.CreateTemp(t.TempDir(), "log")
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}
	w.file = file
	if err := w.closeLocked(); err != nil {
		t.Fatalf("unexpected close error: %v", err)
	}
	if w.file != nil {
		t.Fatal("expected file to be cleared")
	}
	if w.currentSize != 0 {
		t.Fatalf("expected size reset, got %d", w.currentSize)
	}
}

func TestCleanupOldFilesNoMaxAge(t *testing.T) {
	t.Cleanup(resetLoggingState)

	w := &rollingFileWriter{path: filepath.Join(t.TempDir(), "app.log"), maxAge: 0}
	w.cleanupOldFiles()
}

func TestCleanupOldFilesReadDirError(t *testing.T) {
	t.Cleanup(resetLoggingState)

	readDirFn = func(string) ([]os.DirEntry, error) {
		return nil, errors.New("read dir failed")
	}
	w := &rollingFileWriter{path: filepath.Join(t.TempDir(), "app.log"), maxAge: time.Hour}
	w.cleanupOldFiles()
}

func TestCleanupOldFilesInfoError(t *testing.T) {
	t.Cleanup(resetLoggingState)

	readDirFn = func(string) ([]os.DirEntry, error) {
		return []os.DirEntry{errDirEntry{name: "app.log.20200101"}}, nil
	}
	w := &rollingFileWriter{path: filepath.Join(t.TempDir(), "app.log"), maxAge: time.Hour}
	w.cleanupOldFiles()
}

func TestCleanupOldFilesRemovesOld(t *testing.T) {
	t.Cleanup(resetLoggingState)

	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	oldFile := filepath.Join(dir, "app.log.20200101-000000")
	newFile := filepath.Join(dir, "app.log.20250101-000000")
	otherFile := filepath.Join(dir, "other.log.20200101")

	if err := os.WriteFile(oldFile, []byte("old"), 0600); err != nil {
		t.Fatalf("failed to write old file: %v", err)
	}
	if err := os.WriteFile(newFile, []byte("new"), 0600); err != nil {
		t.Fatalf("failed to write new file: %v", err)
	}
	if err := os.WriteFile(otherFile, []byte("other"), 0600); err != nil {
		t.Fatalf("failed to write other file: %v", err)
	}

	fixedNow := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)
	nowFn = func() time.Time { return fixedNow }

	if err := os.Chtimes(oldFile, fixedNow.Add(-48*time.Hour), fixedNow.Add(-48*time.Hour)); err != nil {
		t.Fatalf("failed to set old file time: %v", err)
	}
	if err := os.Chtimes(newFile, fixedNow.Add(-time.Hour), fixedNow.Add(-time.Hour)); err != nil {
		t.Fatalf("failed to set new file time: %v", err)
	}

	w := &rollingFileWriter{path: path, maxAge: 24 * time.Hour}
	w.cleanupOldFiles()

	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatalf("expected old file to be removed")
	}
	if _, err := os.Stat(newFile); err != nil {
		t.Fatalf("expected new file to remain: %v", err)
	}
	if _, err := os.Stat(otherFile); err != nil {
		t.Fatalf("expected other file to remain: %v", err)
	}
}

func TestStatFileFnDefault(t *testing.T) {
	t.Cleanup(resetLoggingState)

	file, err := os.CreateTemp(t.TempDir(), "log")
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}
	t.Cleanup(func() { _ = file.Close() })

	if _, err := statFileFn(file); err != nil {
		t.Fatalf("statFileFn error: %v", err)
	}
}

func TestCompressAndRemove(t *testing.T) {
	t.Run("OpenError", func(t *testing.T) {
		t.Cleanup(resetLoggingState)
		openFn = func(string) (*os.File, error) {
			return nil, errors.New("open failed")
		}
		compressAndRemove("/does/not/exist", nil)
	})

	t.Run("OpenFileError", func(t *testing.T) {
		t.Cleanup(resetLoggingState)
		dir := t.TempDir()
		path := filepath.Join(dir, "app.log")
		if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
			t.Fatalf("failed to write file: %v", err)
		}
		openFileFn = func(string, int, os.FileMode) (*os.File, error) {
			return nil, errors.New("open file failed")
		}
		compressAndRemove(path, nil)
	})

	t.Run("CopyError", func(t *testing.T) {
		t.Cleanup(resetLoggingState)
		dir := t.TempDir()
		path := filepath.Join(dir, "app.log")
		if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
			t.Fatalf("failed to write file: %v", err)
		}
		copyFn = func(io.Writer, io.Reader) (int64, error) {
			return 0, errors.New("copy failed")
		}
		compressAndRemove(path, nil)
	})

	t.Run("CloseError", func(t *testing.T) {
		t.Cleanup(resetLoggingState)
		dir := t.TempDir()
		path := filepath.Join(dir, "app.log")
		if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
			t.Fatalf("failed to write file: %v", err)
		}
		errWriter := errWriteCloser{err: errors.New("write failed")}
		gzipNewWriterFn = func(io.Writer) *gzip.Writer {
			return gzip.NewWriter(errWriter)
		}
		copyFn = func(io.Writer, io.Reader) (int64, error) {
			return 0, nil
		}
		compressAndRemove(path, nil)
	})

	t.Run("Success", func(t *testing.T) {
		t.Cleanup(resetLoggingState)
		dir := t.TempDir()
		path := filepath.Join(dir, "app.log")
		if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
			t.Fatalf("failed to write file: %v", err)
		}
		compressAndRemove(path, nil)
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("expected original file to be removed")
		}
		if _, err := os.Stat(path + ".gz"); err != nil {
			t.Fatalf("expected gzip file to exist: %v", err)
		}
	})

	t.Run("RejectsSymlinkSource", func(t *testing.T) {
		t.Cleanup(resetLoggingState)
		dir := t.TempDir()
		target := filepath.Join(dir, "target.log")
		if err := os.WriteFile(target, []byte("data"), 0o600); err != nil {
			t.Fatalf("failed to write target file: %v", err)
		}
		symlinkPath := filepath.Join(dir, "app.log")
		requireSymlinkOrSkip(t, target, symlinkPath)

		compressAndRemove(symlinkPath, nil)

		if _, err := os.Stat(symlinkPath + ".gz"); err == nil {
			t.Fatal("expected no gzip output for symlink source path")
		}
	})

	t.Run("RejectsSymlinkDestination", func(t *testing.T) {
		t.Cleanup(resetLoggingState)
		dir := t.TempDir()
		path := filepath.Join(dir, "app.log")
		if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
			t.Fatalf("failed to write source file: %v", err)
		}
		target := filepath.Join(dir, "target.gz")
		if err := os.WriteFile(target, []byte("target"), 0o600); err != nil {
			t.Fatalf("failed to write destination target file: %v", err)
		}
		requireSymlinkOrSkip(t, target, path+".gz")

		compressAndRemove(path, nil)

		if _, err := os.Stat(path); err != nil {
			t.Fatalf("expected source file to remain when destination path is unsafe: %v", err)
		}
		if _, err := os.Stat(path + ".gz"); err != nil {
			t.Fatalf("expected symlink destination path to remain: %v", err)
		}
	})
}

// Test that the logging package doesn't panic under concurrent use
func TestConcurrentLogging(t *testing.T) {
	t.Cleanup(resetLoggingState)

	buf := &lockedBuffer{}
	mu.Lock()
	baseWriter = buf
	baseComponent = ""
	globalSink.SetWriter(buf)
	baseLogger = newBaseLogger()
	log.Logger = baseLogger
	mu.Unlock()

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			log.Info().Int("iteration", n).Msg("concurrent log")
		}(i)
	}
	wg.Wait()

	if buf.Len() == 0 {
		t.Fatal("expected log output from concurrent logging")
	}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Len()
}

type errDirEntry struct {
	name string
}

func (e errDirEntry) Name() string { return e.name }
func (e errDirEntry) IsDir() bool  { return false }
func (e errDirEntry) Type() os.FileMode {
	return 0
}
func (e errDirEntry) Info() (os.FileInfo, error) {
	return nil, errors.New("info error")
}

type errWriteCloser struct {
	err error
}

func (e errWriteCloser) Write(p []byte) (int, error) {
	return 0, e.err
}

func requireSymlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink not supported in this environment: %v", err)
	}
}
