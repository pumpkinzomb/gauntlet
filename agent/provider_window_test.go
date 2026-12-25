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

// An unset window follows the catalog, a model the catalog does not list keeps
// the assumed 200K, and a window set on the profile wins over both.
func TestUnsetWindowFollowsTheCatalog(t *testing.T) {
	for model, want := range map[string]int{
		"glm-5.3":             1_000_000, // listed as 1,048,576: capped at 1M
		"z-ai/glm-5.3:free":   1_000_000,
		"glm-5.3-flash":       1_000_000,
		"deepseek-v4.1-flash": 1_000_000,
		"deepseek-flash":      1_000_000,
		"gpt-5.3-codex":       400_000,
		"glm-5.1":             200_000,
		"never-heard-of-it":   200_000,
		"":                    200_000,
	} {
		unset := Config{Model: model}
		if got := unset.CompactionWindow(); got != want {
			t.Errorf("%q unset: CompactionWindow()=%d, want %d", model, got, want)
		}
		if got := unset.ContextWindowTokens(); got != want {
			t.Errorf("%q unset: ContextWindowTokens()=%d, want %d", model, got, want)
		}
		for _, k := range []int{96, 1000} {
			set := Config{Model: model, ContextWindowK: k}
			if got := set.CompactionWindow(); got != k*1000 {
				t.Errorf("%q set to %dK: CompactionWindow()=%d", model, k, got)
			}
		}
	}
}
