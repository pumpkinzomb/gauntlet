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

// An unset window is the catalog's, at most 256K. A model the catalog does not
// list keeps the assumed 200K, and a window set on the profile, up to 1M, wins.
func TestUnsetWindowIsTheCatalogUpTo256K(t *testing.T) {
	for model, want := range map[string]int{
		"glm-5.3":             256_000, // listed as 1,048,576
		"z-ai/glm-5.3:free":   256_000,
		"glm-5.3-flash":       256_000,
		"deepseek-v4.1-flash": 256_000,
		"deepseek-flash":      256_000,
		"gpt-5.3-codex":       256_000,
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

// The API serves ResolveWindow, so it must agree with what the engine uses.
func TestResolveWindow(t *testing.T) {
	for _, tc := range []struct {
		model string
		k     int
		want  Window
	}{
		{"glm-5.3", 0, Window{256, 1000, "catalog"}},
		{"glm-5.3", 1000, Window{1000, 1000, "manual"}},
		{"glm-5.3", 5000, Window{1000, 1000, "manual"}},
		{"never-heard-of-it", 0, Window{200, 0, "assumed"}},
		{"never-heard-of-it", 96, Window{96, 0, "manual"}},
	} {
		if got := ResolveWindow(tc.model, tc.k); got != tc.want {
			t.Errorf("ResolveWindow(%q, %d) = %+v, want %+v", tc.model, tc.k, got, tc.want)
		}
		if got := (Config{Model: tc.model, ContextWindowK: tc.k}).ContextWindowTokens(); got != tc.want.EffectiveK*1000 {
			t.Errorf("%q, %d: engine uses %d", tc.model, tc.k, got)
		}
	}
}
