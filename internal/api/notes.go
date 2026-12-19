package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"hvcm/internal/backend"
)

// Note is an administrator's free-form memo, e.g. "system A uses 10.1.0.0/24".
type Note struct {
	System string `json:"system"`
	Range  string `json:"range"`
	Memo   string `json:"memo"`
}

const (
	maxNotes     = 500
	maxNoteField = 2000
)

// notesPath is stored next to the connection settings; empty means notes live only in memory.
func (s *Server) notesPath() string {
	if s.ConfigPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(s.ConfigPath), "hvcm-notes.json")
}

func (s *Server) notesGet(w http.ResponseWriter, r *http.Request) {
	s.notesMu.Lock()
	defer s.notesMu.Unlock()
	if s.notes == nil {
		s.notes = []Note{}
		if p := s.notesPath(); p != "" {
			if b, err := os.ReadFile(p); err == nil {
				_ = json.Unmarshal(b, &s.notes)
			}
		}
	}
	writeJSON(w, http.StatusOK, s.notes)
}

func (s *Server) notesPut(w http.ResponseWriter, r *http.Request) {
	var in []Note
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if len(in) > maxNotes {
		writeErr(w, backend.ErrBadRequest)
		return
	}
	out := make([]Note, 0, len(in))
	for _, n := range in {
		n.System, n.Range, n.Memo = strings.TrimSpace(n.System), strings.TrimSpace(n.Range), strings.TrimSpace(n.Memo)
		if len(n.System) > maxNoteField || len(n.Range) > maxNoteField || len(n.Memo) > maxNoteField {
			writeErr(w, backend.ErrBadRequest)
			return
		}
		if n.System != "" || n.Range != "" || n.Memo != "" {
			out = append(out, n)
		}
	}
	s.notesMu.Lock()
	defer s.notesMu.Unlock()
	if p := s.notesPath(); p != "" {
		b, _ := json.MarshalIndent(out, "", "  ")
		if err := os.WriteFile(p, b, 0o600); err != nil {
			writeErr(w, err)
			return
		}
	}
	s.notes = out
	writeJSON(w, http.StatusOK, out)
}
