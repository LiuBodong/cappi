package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"charm.land/bubbletea/v2"
)

func TestModelPickerCtrlSSetsDefault(t *testing.T) {
	m := testModel(t, Config{
		Cwd:      "/tmp",
		Model:    "y",
		Provider: "a",
		Models: []ModelChoice{
			{Selector: "a/x", ID: "x", Name: "X"},
			{Selector: "a/y", ID: "y", Name: "Y"},
		},
	})
	var saved string
	m.cfg.SwitchModel = func(string) (ModelInfo, error) {
		return ModelInfo{Label: "y", Provider: "a"}, nil
	}
	m.cfg.SetDefaultModel = func(selector string) error {
		saved = selector
		return nil
	}

	m.cmdModel("")
	if m.picker == nil {
		t.Fatal("expected model picker")
	}
	if !m.picker.items[1].current {
		t.Fatal("current model is not marked")
	}
	if m.picker.index != 1 {
		t.Fatalf("picker should start on current model, index = %d", m.picker.index)
	}
	view := stripANSI(m.picker.view(m))
	if !strings.Contains(view, "ctrl+s 设为默认") {
		t.Fatalf("picker hint missing: %s", view)
	}
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})

	if saved != "a/y" {
		t.Fatalf("saved = %q", saved)
	}
	if m.picker != nil {
		t.Fatal("picker should close after ctrl+s")
	}
	if m.cfg.Model != "y" || m.cfg.Provider != "a" {
		t.Fatalf("model = %s/%s", m.cfg.Provider, m.cfg.Model)
	}
}

func TestThinkPickerCtrlSSetsDefault(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.cfg.Agent.ConfigureThinking("low", map[string]json.RawMessage{
		"low":  json.RawMessage("\"low\""),
		"high": json.RawMessage("\"high\""),
	})
	var saved string
	m.cfg.SetDefaultThinking = func(level string) error {
		saved = level
		return nil
	}

	m.cmdThink("")
	if m.picker == nil {
		t.Fatal("expected thinking picker")
	}
	currentIndex := -1
	for i, item := range m.picker.filtered {
		if item.value == m.cfg.Agent.ThinkingLevel() {
			currentIndex = i
		}
	}
	if currentIndex < 0 || m.picker.index != currentIndex {
		t.Fatalf("picker should start on current level, index = %d, want %d", m.picker.index, currentIndex)
	}
	index := -1
	for i, item := range m.picker.filtered {
		if item.value == "high" {
			index = i
		}
	}
	if index < 0 {
		t.Fatal("high level missing")
	}
	m.picker.index = index
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})

	if saved != "high" {
		t.Fatalf("saved = %q", saved)
	}
	if got := m.cfg.Agent.ThinkingLevel(); got != "high" {
		t.Fatalf("thinking level = %q", got)
	}
}
