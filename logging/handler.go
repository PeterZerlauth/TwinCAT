package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// timeLayout stamps log lines in local time.
const timeLayout = "2006-01-02 15:04:05.000"

// presetAttr is one WithAttrs attribute with its key
// already qualified by the group active at add time.
type presetAttr struct {
	key string
	val slog.Value
}

// lineHandler renders each record as one line:
// "<time> LEVEL message key=value ...".
// Build it with newLineHandler; the zero value is unusable.
type lineHandler struct {
	w     io.Writer      // sink; one Write per record
	lv    *slog.LevelVar // level gate, shared with Logger
	attrs []presetAttr   // attrs added via WithAttrs
	group string         // WithGroup key prefix
	mu    sync.Mutex     // keeps records from interleaving
}

// newLineHandler returns the handler behind Logger.
func newLineHandler(w io.Writer, lv *slog.LevelVar) *lineHandler {
	return &lineHandler{w: w, lv: lv}
}

// Enabled reports whether level passes the gate.
func (h *lineHandler) Enabled(_ context.Context, level slog.Level) bool {
	return h.lv.Level() <= level
}

// Handle writes one formatted line for the record.
func (h *lineHandler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	b.WriteString(r.Time.Format(timeLayout))
	b.WriteByte(' ')
	b.WriteString(shortLevel(r.Level))
	b.WriteByte(' ')
	b.WriteString(r.Message)
	h.appendAttrs(&b, r)
	b.WriteByte('\n')
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := io.WriteString(h.w, b.String())
	return err
}

// WithAttrs returns a copy carrying extra attrs. Keys
// are qualified with the group active right now, so
// attrs added before a group keep their plain keys.
func (h *lineHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	merged := make([]presetAttr, 0, len(h.attrs)+len(attrs))
	merged = append(merged, h.attrs...)
	for _, a := range attrs {
		merged = append(merged, presetAttr{key: h.key(a.Key), val: a.Value})
	}
	return &lineHandler{w: h.w, lv: h.lv, attrs: merged, group: h.group}
}

// WithGroup returns a copy prefixing later keys with name.
func (h *lineHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	group := name
	if h.group != "" {
		group = h.group + "." + name
	}
	return &lineHandler{w: h.w, lv: h.lv, attrs: h.attrs, group: group}
}

// appendAttrs renders preset attrs then record attrs.
func (h *lineHandler) appendAttrs(b *strings.Builder, r slog.Record) {
	for _, a := range h.attrs {
		appendAttr(b, a.key, a.val)
	}
	r.Attrs(func(a slog.Attr) bool {
		appendAttr(b, h.key(a.Key), a.Value)
		return true
	})
}

// key prefixes name with the active group, if any.
func (h *lineHandler) key(name string) string {
	if h.group == "" {
		return name
	}
	return h.group + "." + name
}

// appendAttr writes " key=value". Attrs whose key and
// value are both zero are skipped, per the Handler
// contract; empty values render as key="".
func appendAttr(b *strings.Builder, key string, v slog.Value) {
	if key == "" && v.Equal(slog.Value{}) {
		return
	}
	v = v.Resolve()
	b.WriteByte(' ')
	b.WriteString(key)
	b.WriteByte('=')
	writeValue(b, v.Any())
}

// writeValue renders v bare when safe, quoted and
// escaped otherwise (strconv.Quote, like slog's text
// handler), so lines never break or misparse.
func writeValue(b *strings.Builder, v any) {
	s, ok := v.(string)
	if !ok {
		s = fmt.Sprintf("%+v", v)
	}
	if needsQuote(s) {
		b.WriteString(strconv.Quote(s))
		return
	}
	b.WriteString(s)
}

// needsQuote reports whether s must be quoted: it is
// empty, or holds space, quote, backslash, equals, or
// a non-printing character.
func needsQuote(s string) bool {
	if s == "" {
		return true
	}
	for _, r := range s {
		if r == ' ' || r == '=' || r == '"' || r == '\\' || !unicode.IsPrint(r) {
			return true
		}
	}
	return false
}

// shortLevel renders the padded, fixed-width level
// tag: TRACE/DEBUG/INFO/WARN/ERROR/CRIT.
func shortLevel(level slog.Level) string {
	var name string
	switch level {
	case LevelTrace:
		name = "TRACE"
	case slog.LevelDebug:
		name = "DEBUG"
	case slog.LevelInfo:
		name = "INFO"
	case slog.LevelWarn:
		name = "WARN"
	case slog.LevelError:
		name = "ERROR"
	case slog.LevelError + 4:
		name = "CRIT"
	default:
		return "LVL(" + strconv.Itoa(int(level)) + ")"
	}
	return fmt.Sprintf("%-5s", name)
}
