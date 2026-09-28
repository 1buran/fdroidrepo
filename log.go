package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// timeLayout is the timestamp layout of console lines.
const timeLayout = "2006/01/02 15:04:05"

// level is the level the loggers print at. The command is a one-shot tool, so
// the level is one process-wide value instead of an injected configuration.
var level = new(slog.LevelVar)

// SetLevel sets the lowest level the loggers print.
func SetLevel(l slog.Level) {
	level.Set(l)
}

// Logger writes the plain console log of the command. The application logger of
// the app the tool serves has a user interface leg, a throttle and hashed
// records; a one-shot command has no use for any of them, so this logger keeps
// the shape of a line and leaves the rest out.
type Logger struct {
	log *slog.Logger
}

// New returns a logger that renders its records with the given component name.
func New(component string) *Logger {
	return &Logger{log: slog.New(&consoleHandler{component: component})}
}

// Info logs a status line.
func (l *Logger) Info(msg string, args ...any) {
	l.log.Info(msg, args...)
}

// Warn logs an abnormal situation the command handled and continued from.
func (l *Logger) Warn(msg string, args ...any) {
	l.log.Warn(msg, args...)
}

// Error logs an operation that did not achieve its goal. Prefer Fail, which
// marks the line the way the rest of the project does.
func (l *Logger) Error(msg string, args ...any) {
	l.log.Error(msg, args...)
}

// Success logs a step that reached its goal, marked with a ✓.
func (l *Logger) Success(msg string, args ...any) {
	l.log.Info("✓ "+msg, args...)
}

// Fail logs an operation that did not reach its goal, marked with a ✕.
func (l *Logger) Fail(msg string, args ...any) {
	l.log.Error("✕ "+msg, args...)
}

// consoleHandler renders a record as a single line on standard error, which is
// where the log of a command belongs: the QR codes are the only thing this tool
// writes to standard output, so they stay scannable while the log scrolls
// beside them.
//
//	2026/09/28 15:45:03 INF [fdroidrepo] ✓ built the repository dir=/tmp/repo files=6
type consoleHandler struct {
	component string
	attrs     []slog.Attr
	groups    []string
}

var _ slog.Handler = (*consoleHandler)(nil)

// Enabled reports whether the shared level allows the record.
func (h *consoleHandler) Enabled(_ context.Context, l slog.Level) bool {
	return l >= level.Level()
}

// Handle formats the record and writes the line.
func (h *consoleHandler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	b.WriteString(r.Time.Format(timeLayout))
	b.WriteString(" ")
	b.WriteString(levelShort(r.Level))
	if h.component != "" {
		b.WriteString(" [" + h.component + "]")
	}
	b.WriteString(" ")
	b.WriteString(r.Message)
	for _, a := range h.attrs {
		appendAttr(&b, h.groups, a)
	}
	r.Attrs(func(a slog.Attr) bool {
		appendAttr(&b, h.groups, a)
		return true
	})
	b.WriteString("\n")
	_, err := os.Stderr.WriteString(b.String())
	return err
}

// WithAttrs returns a handler with the attributes pre-applied.
func (h *consoleHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	c := *h
	c.attrs = append(slices.Clip(h.attrs), attrs...)
	return &c
}

// WithGroup returns a handler that qualifies the following attributes with name.
func (h *consoleHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	c := *h
	c.groups = append(slices.Clip(h.groups), name)
	return &c
}

// appendAttr renders one attribute as "key=value", quoting a value that would
// otherwise blur into the surrounding text.
func appendAttr(b *strings.Builder, groups []string, a slog.Attr) {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return
	}
	key := a.Key
	if len(groups) > 0 {
		key = strings.Join(groups, ".") + "." + key
	}
	b.WriteString(" ")
	b.WriteString(key)
	b.WriteString("=")
	b.WriteString(formatValue(a.Value))
}

// formatValue renders an attribute value the way a terminal line wants it.
func formatValue(v slog.Value) string {
	if v.Kind() == slog.KindTime {
		return v.Time().Format(time.RFC3339)
	}
	s := fmt.Sprint(v.Any())
	if needsQuoting(s) {
		return strconv.Quote(s)
	}
	return s
}

// needsQuoting reports whether a value must be quoted to stay unambiguous.
func needsQuoting(s string) bool {
	if s == "" {
		return true
	}
	for _, r := range s {
		if r <= ' ' || r == 0x7f || r == '"' || r == '=' || !unicode.IsPrint(r) {
			return true
		}
	}
	return false
}

// levelShort maps a level to a three-letter abbreviation so levels align.
func levelShort(l slog.Level) string {
	switch l {
	case slog.LevelDebug:
		return "DBG"
	case slog.LevelInfo:
		return "INF"
	case slog.LevelWarn:
		return "WRN"
	case slog.LevelError:
		return "ERR"
	default:
		return l.String()
	}
}
