package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// prefs are the choices remembered between runs.
type prefs struct {
	Set        bool   `json:"set"`
	Dir        string `json:"dir"`
	Mode       int    `json:"mode"`
	VContainer string `json:"videoContainer"`
	AContainer string `json:"audioContainer"`
	VCodec     string `json:"videoCodec"`
	ACodec     string `json:"audioCodec"`
	Theme      string `json:"theme,omitempty"` // "light", "dark", or "" to follow the system
	Meta       bool   `json:"meta,omitempty"`  // write tags, chapters and cover art into the files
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
