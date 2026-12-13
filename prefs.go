package main

import (
	"github.com/ast3rrr/vidego/internal/pick"

	"encoding/json"
	"os"
	"path/filepath"
)

// prefs are the choices remembered between runs.
type prefs struct {
	pick.Prefs
	Theme string `json:"theme,omitempty"` // "light", "dark", or "" to follow the system
}

func loadPrefs(path string) (p prefs) {
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &p)
	}
	return p
}

func writePrefs(path string, p prefs) {
	b, err := json.Marshal(p)
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0o755) != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, path)
	}
}
