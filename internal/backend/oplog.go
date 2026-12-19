package backend

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

// ScriptCall is one PowerShell invocation made while performing an operation.
type ScriptCall struct {
	Script string          `json:"script"`
	Args   json.RawMessage `json:"args,omitempty"`
}

// OpRecord is one change operation (power, create, delete, SDN write, ...) with the PowerShell it ran.
type OpRecord struct {
	Time       time.Time    `json:"time"`
	Operator   string       `json:"operator"`
	Client     string       `json:"client"`
	Op         string       `json:"op"`
	Result     string       `json:"result"` // "ok" | "error"
	Error      string       `json:"error,omitempty"`
	DurationMs int64        `json:"durationMs"`
	Scripts    []ScriptCall `json:"scripts,omitempty"`
}

type opCollector struct {
	mu    sync.Mutex
	calls []ScriptCall
}

type opCtxKey struct{}

// WithOpCollector makes PowerShell.run record every script it executes under ctx.
func WithOpCollector(ctx context.Context) (context.Context, func() []ScriptCall) {
	c := &opCollector{}
	return context.WithValue(ctx, opCtxKey{}, c), func() []ScriptCall {
		c.mu.Lock()
		defer c.mu.Unlock()
		return append([]ScriptCall(nil), c.calls...)
	}
}

func recordScript(ctx context.Context, script string, args any) {
	c, ok := ctx.Value(opCtxKey{}).(*opCollector)
	if !ok {
		return
	}
	call := ScriptCall{Script: script}
	if args != nil {
		if b, err := json.Marshal(args); err == nil {
			call.Args = redactJSON(b)
		}
	}
	c.mu.Lock()
	c.calls = append(c.calls, call)
	c.mu.Unlock()
}

var secretKey = regexp.MustCompile(`(?i)pass|secret|token|credential|apikey|privatekey`)

func redactValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if secretKey.MatchString(k) {
				t[k] = "***"
			} else {
				t[k] = redactValue(x)
			}
		}
	case []any:
		for i := range t {
			t[i] = redactValue(t[i])
		}
	}
	return v
}

var secretText = regexp.MustCompile(`(?i)((?:pass(?:word)?|secret|token|credential|apikey)\w*["']?\s*[=:]\s*)("[^"]*"|'[^']*'|\S+)`)

// RedactText masks "password=..."-style fragments in free text such as error messages.
func RedactText(s string) string { return secretText.ReplaceAllString(s, "${1}***") }

func redactJSON(b []byte) json.RawMessage {
	var v any
	if json.Unmarshal(b, &v) != nil {
		return json.RawMessage(`"(unparsable)"`)
	}
	out, err := json.Marshal(redactValue(v))
	if err != nil {
		return nil
	}
	return out
}

// OpLog keeps recent operation records in memory and appends them to daily JSON-lines files.
type OpLog struct {
	mu      sync.Mutex
	dir     string
	entries []OpRecord
}

const maxOpEntries = 1000

// NewOpLog loads today's file (if any). An empty dir keeps the log in memory only.
func NewOpLog(dir string) *OpLog {
	l := &OpLog{dir: dir}
	if dir == "" {
		return l
	}
	_ = os.MkdirAll(dir, 0o700)
	files, _ := filepath.Glob(filepath.Join(dir, "hvcm-oplog-*.jsonl"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		start := 0
		for i := 0; i <= len(b); i++ {
			if i == len(b) || b[i] == '\n' {
				var r OpRecord
				if i > start && json.Unmarshal(b[start:i], &r) == nil {
					l.entries = append(l.entries, r)
				}
				start = i + 1
			}
		}
	}
	if len(l.entries) > maxOpEntries {
		l.entries = l.entries[len(l.entries)-maxOpEntries:]
	}
	return l
}

func (l *OpLog) Add(r OpRecord) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, r)
	if len(l.entries) > maxOpEntries {
		l.entries = l.entries[len(l.entries)-maxOpEntries:]
	}
	if l.dir == "" {
		return
	}
	b, err := json.Marshal(r)
	if err != nil {
		return
	}
	name := filepath.Join(l.dir, "hvcm-oplog-"+r.Time.Format("20060102")+".jsonl")
	f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

// List returns records newest first.
func (l *OpLog) List() []OpRecord {
	out := []OpRecord{}
	if l == nil {
		return out
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := len(l.entries) - 1; i >= 0; i-- {
		out = append(out, l.entries[i])
	}
	return out
}
