package tui

import (
	"testing"

	"github.com/LiuBodong/cappi/internal/config"
)

func TestSwitchModelUpdatesProviderAndCost(t *testing.T) {
	m := testModel(t, Config{
		Model:  "m1",
		Models: []ModelChoice{{Selector: "p/m2", ID: "m2", Name: "M2"}},
		SwitchModel: func(selector string) (ModelInfo, error) {
			return ModelInfo{Label: "m2", Provider: "p", Cost: config.ModelCost{Input: 1}}, nil
		},
	})
	if cmd := m.cycleModel(1); cmd != nil {
		_ = cmd()
	}
	if m.cfg.Model != "m2" || m.cfg.Provider != "p" || m.cfg.Cost.Input != 1 {
		t.Fatalf("model config = %+v provider=%q cost=%+v", m.cfg.Model, m.cfg.Provider, m.cfg.Cost)
	}
}
