package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

type prefs struct {
	Page          string    `json:"page,omitempty"`
	Task          string    `json:"task,omitempty"`
	SidebarWidth  float32   `json:"sidebarWidth,omitempty"`
	SidebarHidden bool      `json:"sidebarHidden,omitempty"`
	Appearance    string    `json:"appearance,omitempty"`
	Theme         string    `json:"theme,omitempty"`
	TaskGroups    string    `json:"taskGroups,omitempty"`
	ClosedGroups  []string  `json:"closedGroups,omitempty"`
	Unread        []string  `json:"unread,omitempty"`
	SeenAt        time.Time `json:"seenAt,omitzero"`
	WorkflowView  string    `json:"workflowView,omitempty"`
}

const (
	defaultSidebar = 268
	minSidebar     = 200
	maxSidebar     = 440
)

func loadPrefs(path string) prefs {
	var p prefs
	if path != "" {
		if b, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(b, &p)
		}
	}
	if p.SidebarWidth == 0 {
		p.SidebarWidth = defaultSidebar
	}
	p.SidebarWidth = min(max(p.SidebarWidth, minSidebar), maxSidebar)
	if _, ok := looks[p.Theme]; !ok {
		p.Theme = defaultTheme
	}
	if !validGrouping(p.TaskGroups) {
		p.TaskGroups = defaultGrouping
	}
	if !validPage(p.Page) {
		p.Page = pageChat
	}
	return p
}

func (p prefs) save(path string) error {
	if path == "" {
		return nil
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
