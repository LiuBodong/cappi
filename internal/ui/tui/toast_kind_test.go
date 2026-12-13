package tui

import (
	"strings"
	"testing"
)

func TestToastKindsUseDistinctIcons(t *testing.T) {
	m := testModel(t, Config{Cwd: "/tmp"})
	m.addSuccess("ok")
	m.addWarn("careful")
	m.addError("bad")
	if len(m.toasts) != 3 {
		t.Fatalf("toasts = %d", len(m.toasts))
	}
	cases := []struct {
		kind toastKind
		icon string
	}{
		{toastSuccess, m.glyphs.Done},
		{toastWarn, m.glyphs.Stall},
		{toastError, m.glyphs.Deleted},
	}
	for i, tc := range cases {
		if m.toasts[i].kind != tc.kind {
			t.Fatalf("toast %d kind = %v", i, m.toasts[i].kind)
		}
		box := stripANSI(m.toastBox(m.toasts[i], 24))
		if !strings.Contains(box, tc.icon) {
			t.Fatalf("toast %d missing icon %q: %s", i, tc.icon, box)
		}
	}
}
