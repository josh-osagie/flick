package logging

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	LogFileName = "flickd.log"

	ansiReset   = "\x1b[0m"
	ansiBold    = "\x1b[1m"
	ansiDim     = "\x1b[90m"
	ansiRed     = "\x1b[31m"
	ansiBoldRed = "\x1b[1;31m"
	ansiYellow  = "\x1b[33m"
	ansiCyan    = "\x1b[36m"
	ansiMagenta = "\x1b[35m"
)

// Config controls how flickd's structured logger is initialized.
type Config struct {
	Level        slog.Level
	LogDir       string
	Console      io.Writer
	MaxFileBytes int64
	MaxBackups   int
	Color        *bool
}

// ParseLevel converts a level string (debug, info, warn, error) into an slog.Level.
func ParseLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// ShortFingerprint returns a safe, concise 12-hex-character prefix of a SHA-256 fingerprint
// (preserving any "sha256:" prefix) so logs remain readable without dumping raw full hashes.
func ShortFingerprint(fp string) string {
	trimmed := strings.TrimSpace(fp)
	prefix := ""
	if strings.HasPrefix(trimmed, "sha256:") {
		prefix = "sha256:"
		trimmed = strings.TrimPrefix(trimmed, "sha256:")
	}
	if len(trimmed) <= 12 {
		return prefix + trimmed
	}
	return prefix + trimmed[:12] + "…"
}

func colorEnvOverride() (bool, bool) {
	if os.Getenv("NO_COLOR") != "" {
		return false, true
	}
	for _, name := range []string{"FLICK_LOG_COLOR", "FORCE_COLOR"} {
		val := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
		switch val {
		case "1", "true", "yes", "always":
			return true, true
		case "0", "false", "no", "never":
			return false, true
		}
	}
	return false, false
}

// Setup builds a dual-sink structured logger:
//   - A beautified, colorized console handler on cfg.Console (defaults to os.Stderr).
//   - A rotating JSON Lines file handler at <cfg.LogDir>/flickd.log (when cfg.LogDir != "").
//
// Both sinks pass every attribute through RedactAttr as defense-in-depth against PII/secret leaks.
func Setup(cfg Config) (*slog.Logger, string, func() error, error) {
	consoleWriter := cfg.Console
	if consoleWriter == nil {
		consoleWriter = os.Stderr
	}

	useColor := enableConsoleColor(consoleWriter)
	if cfg.Color != nil {
		useColor = *cfg.Color
	}

	consoleHandler := NewPrettyHandler(consoleWriter, &PrettyOptions{
		Level:       cfg.Level,
		Color:       useColor,
		ReplaceAttr: RedactAttr,
	})

	handlers := []slog.Handler{consoleHandler}
	var (
		logPath    string
		fileWriter *RotatingFileWriter
	)

	if dir := strings.TrimSpace(cfg.LogDir); dir != "" {
		logPath = filepath.Join(dir, LogFileName)
		fw, err := NewRotatingFileWriter(logPath, cfg.MaxFileBytes, cfg.MaxBackups)
		if err != nil {
			return nil, "", func() error { return nil }, err
		}
		fileWriter = fw

		jsonHandler := slog.NewJSONHandler(fw, &slog.HandlerOptions{
			Level: cfg.Level,
			ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
				if len(groups) == 0 && a.Key == slog.TimeKey {
					if t, ok := a.Value.Any().(time.Time); ok {
						return slog.String(slog.TimeKey, t.UTC().Format(time.RFC3339Nano))
					}
				}
				return RedactAttr(groups, a)
			},
		})
		handlers = append(handlers, jsonHandler)
	}

	var rootHandler slog.Handler = consoleHandler
	if len(handlers) > 1 {
		rootHandler = NewTeeHandler(handlers...)
	}

	closeFn := func() error {
		if fileWriter != nil {
			return fileWriter.Close()
		}
		return nil
	}

	return slog.New(rootHandler), logPath, closeFn, nil
}

// StdErrorLogger adapts a structured *slog.Logger into a *log.Logger suitable for http.Server.ErrorLog.
func StdErrorLogger(logger *slog.Logger, component string) *log.Logger {
	if logger == nil {
		logger = slog.Default()
	}
	return slog.NewLogLogger(logger.With("component", component).Handler(), slog.LevelWarn)
}

var sensitiveKeySegments = map[string]struct{}{
	"token":         {},
	"secret":        {},
	"password":      {},
	"passwd":        {},
	"pem":           {},
	"authorization": {},
	"cookie":        {},
	"credential":    {},
	"credentials":   {},
	"private":       {},
	"apikey":        {},
	"key":           {},
}

var sensitiveExactKeys = map[string]struct{}{
	"text":           {},
	"clipboard":      {},
	"clipboard_text": {},
	"preview_text":   {},
	"body":           {},
	"payload":        {},
}

// IsSensitiveKey reports whether an attribute key may carry secrets, credentials, or raw clipboard data.
func IsSensitiveKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	if lower == "" {
		return false
	}
	if _, ok := sensitiveExactKeys[lower]; ok {
		return true
	}
	segments := strings.FieldsFunc(lower, func(r rune) bool {
		return r == '_' || r == '-' || r == '.' || r == ' '
	})
	for _, seg := range segments {
		if _, ok := sensitiveKeySegments[seg]; ok {
			return true
		}
	}
	return false
}

// RedactAttr replaces any attribute whose key indicates sensitive data with "[REDACTED]".
func RedactAttr(groups []string, a slog.Attr) slog.Attr {
	if IsSensitiveKey(a.Key) {
		return slog.String(a.Key, "[REDACTED]")
	}
	if a.Value.Kind() == slog.KindGroup {
		attrs := a.Value.Group()
		sanitized := make([]slog.Attr, len(attrs))
		nextGroups := append(groups, a.Key)
		for i, child := range attrs {
			sanitized[i] = RedactAttr(nextGroups, child)
		}
		return slog.GroupAttrs(a.Key, sanitized...)
	}
	return a
}

// PrettyOptions configures the human-readable console slog.Handler.
type PrettyOptions struct {
	Level       slog.Leveler
	Color       bool
	ReplaceAttr func(groups []string, a slog.Attr) slog.Attr
}

// PrettyHandler formats slog records as clean, aligned, colorized terminal lines.
type PrettyHandler struct {
	w           io.Writer
	mu          *sync.Mutex
	level       slog.Leveler
	color       bool
	replaceAttr func(groups []string, a slog.Attr) slog.Attr
	attrs       []slog.Attr
	groups      []string
}

func NewPrettyHandler(w io.Writer, opts *PrettyOptions) *PrettyHandler {
	h := &PrettyHandler{
		w:     w,
		mu:    &sync.Mutex{},
		level: slog.LevelInfo,
	}
	if opts != nil {
		if opts.Level != nil {
			h.level = opts.Level
		}
		h.color = opts.Color
		h.replaceAttr = opts.ReplaceAttr
	}
	return h
}

func (h *PrettyHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level.Level()
}

func (h *PrettyHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	cloned := make([]slog.Attr, len(h.attrs), len(h.attrs)+len(attrs))
	copy(cloned, h.attrs)
	for _, a := range attrs {
		cloned = append(cloned, prefixAttrGroup(h.groups, a))
	}
	return &PrettyHandler{
		w:           h.w,
		mu:          h.mu,
		level:       h.level,
		color:       h.color,
		replaceAttr: h.replaceAttr,
		attrs:       cloned,
		groups:      append([]string(nil), h.groups...),
	}
}

func (h *PrettyHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	groups := make([]string, len(h.groups), len(h.groups)+1)
	copy(groups, h.groups)
	groups = append(groups, name)
	return &PrettyHandler{
		w:           h.w,
		mu:          h.mu,
		level:       h.level,
		color:       h.color,
		replaceAttr: h.replaceAttr,
		attrs:       append([]slog.Attr(nil), h.attrs...),
		groups:      groups,
	}
}

func prefixAttrGroup(groups []string, a slog.Attr) slog.Attr {
	if len(groups) == 0 || a.Key == "" {
		return a
	}
	return slog.Attr{
		Key:   strings.Join(groups, ".") + "." + a.Key,
		Value: a.Value,
	}
}

func (h *PrettyHandler) Handle(_ context.Context, r slog.Record) error {
	var buf bytes.Buffer

	ts := r.Time
	if ts.IsZero() {
		ts = time.Now()
	}
	timeStr := ts.Local().Format("15:04:05.000")
	h.writeStyled(&buf, ansiDim, timeStr)
	buf.WriteString("  ")

	levelText, levelColor := formatLevel(r.Level)
	h.writeStyled(&buf, levelColor, levelText)
	buf.WriteString("  ")

	// Collect all attributes, extracting "component" for the aligned tag column.
	var (
		component string
		fields    []slog.Attr
	)

	appendAttr := func(a slog.Attr) {
		a.Value = a.Value.Resolve()
		if h.replaceAttr != nil {
			a = h.replaceAttr(h.groups, a)
		}
		if a.Equal(slog.Attr{}) {
			return
		}
		if a.Key == "component" && component == "" {
			component = a.Value.String()
			return
		}
		fields = append(fields, a)
	}

	for _, a := range h.attrs {
		appendAttr(a)
	}
	r.Attrs(func(a slog.Attr) bool {
		appendAttr(prefixAttrGroup(h.groups, a))
		return true
	})

	if component != "" {
		tag := fmt.Sprintf("%-11s", "["+component+"]")
		h.writeStyled(&buf, ansiMagenta, tag)
		buf.WriteByte(' ')
	}

	if r.Level >= slog.LevelWarn {
		h.writeStyled(&buf, ansiBold, r.Message)
	} else {
		buf.WriteString(r.Message)
	}

	for _, a := range fields {
		h.appendField(&buf, "", a)
	}

	buf.WriteByte('\n')

	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := h.w.Write(buf.Bytes())
	return err
}

func (h *PrettyHandler) appendField(buf *bytes.Buffer, prefix string, a slog.Attr) {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return
	}
	key := a.Key
	if prefix != "" {
		key = prefix + "." + key
	}

	if a.Value.Kind() == slog.KindGroup {
		for _, child := range a.Value.Group() {
			h.appendField(buf, key, child)
		}
		return
	}

	buf.WriteString("  ")
	h.writeStyled(buf, ansiDim, key+"=")
	val := formatValue(a.Value)
	if key == "err" || key == "error" {
		h.writeStyled(buf, ansiRed, val)
	} else {
		buf.WriteString(val)
	}
}

func (h *PrettyHandler) writeStyled(buf *bytes.Buffer, code, text string) {
	if !h.color || code == "" {
		buf.WriteString(text)
		return
	}
	buf.WriteString(code)
	buf.WriteString(text)
	buf.WriteString(ansiReset)
}

func formatLevel(l slog.Level) (string, string) {
	switch {
	case l < slog.LevelInfo:
		return "DEBUG", ansiDim
	case l < slog.LevelWarn:
		return "INFO ", ansiCyan
	case l < slog.LevelError:
		return "WARN ", ansiYellow
	default:
		return "ERROR", ansiBoldRed
	}
}

func formatValue(v slog.Value) string {
	switch v.Kind() {
	case slog.KindString:
		return quoteIfNeeded(v.String())
	case slog.KindInt64:
		return strconv.FormatInt(v.Int64(), 10)
	case slog.KindUint64:
		return strconv.FormatUint(v.Uint64(), 10)
	case slog.KindFloat64:
		return strconv.FormatFloat(v.Float64(), 'f', -1, 64)
	case slog.KindBool:
		return strconv.FormatBool(v.Bool())
	case slog.KindDuration:
		return v.Duration().String()
	case slog.KindTime:
		return v.Time().UTC().Format(time.RFC3339)
	default:
		return quoteIfNeeded(fmt.Sprint(v.Any()))
	}
}

func quoteIfNeeded(s string) string {
	if s == "" {
		return `""`
	}
	for _, r := range s {
		if r <= ' ' || r == '"' || r == '=' {
			return strconv.Quote(s)
		}
	}
	return s
}

// TeeHandler dispatches each log record to multiple underlying slog.Handlers.
type TeeHandler struct {
	handlers []slog.Handler
}

func NewTeeHandler(handlers ...slog.Handler) *TeeHandler {
	cp := make([]slog.Handler, len(handlers))
	copy(cp, handlers)
	return &TeeHandler{handlers: cp}
}

func (t *TeeHandler) Enabled(ctx context.Context, level slog.Level) bool {
	for _, h := range t.handlers {
		if h.Enabled(ctx, level) {
			return true
		}
	}
	return false
}

func (t *TeeHandler) Handle(ctx context.Context, r slog.Record) error {
	var firstErr error
	for _, h := range t.handlers {
		if !h.Enabled(ctx, r.Level) {
			continue
		}
		if err := h.Handle(ctx, r.Clone()); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (t *TeeHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := make([]slog.Handler, len(t.handlers))
	for i, h := range t.handlers {
		next[i] = h.WithAttrs(attrs)
	}
	return &TeeHandler{handlers: next}
}

func (t *TeeHandler) WithGroup(name string) slog.Handler {
	next := make([]slog.Handler, len(t.handlers))
	for i, h := range t.handlers {
		next[i] = h.WithGroup(name)
	}
	return &TeeHandler{handlers: next}
}
