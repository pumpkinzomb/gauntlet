package agent

import "testing"

func TestContextWindowTokensDoesNotApplyCompactionFloor(t *testing.T) {
	cases := []struct {
		k, wantTokens, wantCompaction int
	}{
		{0, 200_000, 200_000},
		{-1, 200_000, 200_000},
		{8, 8_000, 32_000},
		{16, 16_000, 32_000},
		{31, 31_000, 32_000},
		{32, 32_000, 32_000},
		{200, 200_000, 200_000},
		{1000, 1_000_000, 1_000_000},
		{2000, 1_000_000, 1_000_000},
	}
	for _, tc := range cases {
		cfg := Config{ContextWindowK: tc.k}
		if got := cfg.ContextWindowTokens(); got != tc.wantTokens {
			t.Errorf("ContextWindowK=%d: ContextWindowTokens()=%d, want %d", tc.k, got, tc.wantTokens)
		}
		if got := cfg.CompactionWindow(); got != tc.wantCompaction {
			t.Errorf("ContextWindowK=%d: CompactionWindow()=%d, want %d", tc.k, got, tc.wantCompaction)
		}
	}
}

// The catalog may lower the default window but never raises it, and a model it
// does not list keeps the 200K that existing profiles rely on.
func TestUnsetWindowNeverExceedsTheDefault(t *testing.T) {
	for _, model := range []string{"", "never-heard-of-it", "glm-5.3", "glm-5.3-flash", "deepseek-v4.1-flash", "deepseek-flash", "deepseek-v4-pro", "claude-opus-5-5", "glm-5.1"} {
		if got := (Config{Model: model}).CompactionWindow(); got != 200_000 {
			t.Errorf("%q: CompactionWindow()=%d, want 200000", model, got)
		}
		if got := (Config{Model: model, ContextWindowK: 1000}).CompactionWindow(); got != 1_000_000 {
			t.Errorf("%q with its own window: CompactionWindow()=%d, want 1000000", model, got)
		}
	}
}
