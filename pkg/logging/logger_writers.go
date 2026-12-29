// Package logging implements the logger for the pack CLI.
package logging

import (
	"fmt"
	"io"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/apex/log"
	"github.com/heroku/color"

	"github.com/buildpacks/pack/internal/style"
)

const (
	errorLevelText = "ERROR: "
	warnLevelText  = "Warning: "
	lineFeed       = '\n'
	// log level to use when quiet is true
	quietLevel = log.WarnLevel
	// log level to use when debug is true
	verboseLevel = log.DebugLevel
	// time format the out logging uses
	timeFmt = "2006/01/02 15:04:05.000000"
	// InvalidFileDescriptor based on https://golang.org/src/os/file_unix.go?s=2183:2210#L57
	InvalidFileDescriptor = ^(uintptr(0))
)

var (
	colorCodeMatcher = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	// controlSequenceMatcher matches a leading ANSI control sequence, such as a color, cursor movement or line erase
	controlSequenceMatcher = regexp.MustCompile(`^\x1b\[[0-?]*[ -/]*[@-~]`)
)

var _ Logger = (*LogWithWriters)(nil)

// LogWithWriters is a logger used with the pack CLI, allowing users to print logs for various levels, including Info, Debug and Error
type LogWithWriters struct {
	sync.Mutex
	log.Logger
	wantTime bool
	clock    func() time.Time
	out      io.Writer
	errOut   io.Writer
}

// NewLogWithWriters creates a logger to be used with pack CLI.
func NewLogWithWriters(stdout, stderr io.Writer, opts ...func(*LogWithWriters)) *LogWithWriters {
	lw := &LogWithWriters{
		Logger: log.Logger{
			Level: log.InfoLevel,
		},
		wantTime: false,
		clock:    time.Now,
		out:      stdout,
		errOut:   stderr,
	}
	lw.Handler = lw

	for _, opt := range opts {
		opt(lw)
	}

	return lw
}

// WithClock is an option used to initialize a LogWithWriters with a given clock function
func WithClock(clock func() time.Time) func(writers *LogWithWriters) {
	return func(logger *LogWithWriters) {
		logger.clock = clock
	}
}

// WithVerbose is an option used to initialize a LogWithWriters with Verbose turned on
func WithVerbose() func(writers *LogWithWriters) {
	return func(logger *LogWithWriters) {
		logger.Level = log.DebugLevel
	}
}

// HandleLog handles log events, printing entries appropriately
func (lw *LogWithWriters) HandleLog(e *log.Entry) error {
	lw.Lock()
	defer lw.Unlock()

	writer := lw.WriterForLevel(Level(e.Level))
	_, err := fmt.Fprint(writer, appendMissingLineFeed(fmt.Sprintf("%s%s", formatLevel(e.Level), e.Message)))

	return err
}

// WriterForLevel returns a Writer for the given Level
func (lw *LogWithWriters) WriterForLevel(level Level) io.Writer {
	if lw.Level > log.Level(level) {
		return io.Discard
	}

	// In quiet mode stdout is reserved for command output (e.g. the built image reference), so warnings go to stderr
	if level == ErrorLevel || (level == WarnLevel && lw.Level == quietLevel) {
		return newLogWriter(lw.errOut, lw.clock, lw.wantTime)
	}

	return newLogWriter(lw.out, lw.clock, lw.wantTime)
}

// Writer returns the base Writer for the LogWithWriters
func (lw *LogWithWriters) Writer() io.Writer {
	return lw.out
}

// WantTime turns timestamps on in log entries
func (lw *LogWithWriters) WantTime(f bool) {
	lw.wantTime = f
}

// WantQuiet reduces the number of logs returned
func (lw *LogWithWriters) WantQuiet(f bool) {
	if f {
		lw.Level = quietLevel
	}
}

// WantVerbose increases the number of logs returned
func (lw *LogWithWriters) WantVerbose(f bool) {
	if f {
		lw.Level = verboseLevel
	}
}

// IsVerbose returns whether verbose logging is on
func (lw *LogWithWriters) IsVerbose() bool {
	return lw.Level == log.DebugLevel
}

func formatLevel(ll log.Level) string {
	switch ll {
	case log.ErrorLevel:
		return style.Error(errorLevelText)
	case log.WarnLevel:
		return style.Warn(warnLevelText)
	}

	return ""
}

// Preserve behavior of other loggers
func appendMissingLineFeed(msg string) string {
	buff := []byte(msg)
	if len(buff) == 0 || buff[len(buff)-1] != lineFeed {
		buff = append(buff, lineFeed)
	}
	return string(buff)
}

// logWriter is a writer used for logs
type logWriter struct {
	sync.Mutex
	out         io.Writer
	clock       func() time.Time
	wantTime    bool
	wantNoColor bool
	midLine     bool // text was already written to the current line
}

func newLogWriter(writer io.Writer, clock func() time.Time, wantTime bool) *logWriter {
	wantNoColor := !color.Enabled()
	return &logWriter{
		out:         writer,
		clock:       clock,
		wantTime:    wantTime,
		wantNoColor: wantNoColor,
	}
}

// Write writes a message to the set io.Writer, prepending the time to each line that has text
func (lw *logWriter) Write(buf []byte) (n int, err error) {
	lw.Lock()
	defer lw.Unlock()

	length := len(buf)
	if lw.wantNoColor {
		buf = stripColor(buf)
	}

	if lw.wantTime {
		buf = lw.addTimestamps(buf)
	}

	_, err = lw.out.Write(buf)
	return length, err
}

// addTimestamps inserts the time before the first text of each line. A line may span several calls, and a carriage
// return starts it over. Control sequences must not be split between calls.
func (lw *logWriter) addTimestamps(buf []byte) []byte {
	timestamp := []byte(lw.clock().Format(timeFmt) + " ")
	out := make([]byte, 0, len(buf)+len(timestamp))
	insertAt := 0 // before any color codes that directly precede the text

	for len(buf) > 0 {
		size := 1
		switch c := buf[0]; {
		case c == '\n' || c == '\r':
			lw.midLine = false
		case c == '\x1b':
			size = max(size, len(controlSequenceMatcher.Find(buf)))
		case !lw.midLine && (c >= ' ' || c == '\t'):
			out = slices.Insert(out, insertAt, timestamp...)
			lw.midLine = true
		}

		isColor := size > 1 && buf[size-1] == 'm'
		out = append(out, buf[:size]...)
		buf = buf[size:]
		if !isColor {
			insertAt = len(out)
		}
	}

	return out
}

// Writer returns the base Writer for the logWriter
func (lw *logWriter) Writer() io.Writer {
	return lw.out
}

// Fd returns the file descriptor of the writer. This is used to ensure it is a Console, and can therefore display streams of text
func (lw *logWriter) Fd() uintptr {
	lw.Lock()
	defer lw.Unlock()

	if file, ok := lw.out.(hasDescriptor); ok {
		return file.Fd()
	}

	return InvalidFileDescriptor
}

// Remove all ANSI color information.
func stripColor(b []byte) []byte {
	return colorCodeMatcher.ReplaceAll(b, []byte(""))
}

type hasDescriptor interface {
	Fd() uintptr
}
