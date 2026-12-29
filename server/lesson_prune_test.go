package server

import (
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestLessonPruneOptionsFromEnv(t *testing.T) {
	// Default (unset) is OFF: pruning never runs unless explicitly enabled.
	t.Run("off by default", func(t *testing.T) {
		t.Setenv("ARTEX_RSI_LESSON_PRUNE", "")
		if _, ok := lessonPruneOptionsFromEnv(); ok {
			t.Fatal("pruning must be off when ARTEX_RSI_LESSON_PRUNE is unset")
		}
	})

	t.Run("explicit off", func(t *testing.T) {
		t.Setenv("ARTEX_RSI_LESSON_PRUNE", "off")
		if _, ok := lessonPruneOptionsFromEnv(); ok {
			t.Fatal("pruning must be off for a non-truthy value")
		}
	})

	t.Run("on uses conservative defaults", func(t *testing.T) {
		t.Setenv("ARTEX_RSI_LESSON_PRUNE", "on")
		t.Setenv("ARTEX_RSI_LESSON_TTL_DAYS", "")
		t.Setenv("ARTEX_RSI_LESSON_MAX", "")
		opts, ok := lessonPruneOptionsFromEnv()
		if !ok {
			t.Fatal("pruning must be on for \"on\"")
		}
		if opts.TTLDays != db.LessonPruneDefaultTTLDays || opts.MaxCandidates != db.LessonPruneDefaultMaxCandidates {
			t.Fatalf("defaults not applied: %+v", opts)
		}
	})

	t.Run("valid overrides applied", func(t *testing.T) {
		t.Setenv("ARTEX_RSI_LESSON_PRUNE", "1")
		t.Setenv("ARTEX_RSI_LESSON_TTL_DAYS", "30")
		t.Setenv("ARTEX_RSI_LESSON_MAX", "200")
		opts, ok := lessonPruneOptionsFromEnv()
		if !ok {
			t.Fatal("pruning must be on for \"1\"")
		}
		if opts.TTLDays != 30 || opts.MaxCandidates != 200 {
			t.Fatalf("overrides not applied: %+v", opts)
		}
	})

	t.Run("invalid overrides fall back to defaults", func(t *testing.T) {
		t.Setenv("ARTEX_RSI_LESSON_PRUNE", "true")
		t.Setenv("ARTEX_RSI_LESSON_TTL_DAYS", "-5")
		t.Setenv("ARTEX_RSI_LESSON_MAX", "notanumber")
		opts, ok := lessonPruneOptionsFromEnv()
		if !ok {
			t.Fatal("pruning must be on for \"true\"")
		}
		if opts.TTLDays != db.LessonPruneDefaultTTLDays || opts.MaxCandidates != db.LessonPruneDefaultMaxCandidates {
			t.Fatalf("invalid values should fall back to defaults: %+v", opts)
		}
	})
}
