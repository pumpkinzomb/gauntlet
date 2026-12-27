package db

import "testing"

func TestRelevanceTokensFiltersNoiseAndCase(t *testing.T) {
	toks := relevanceTokens("WordPress Backup Migration plugin RCE via the content-dir header")
	for _, want := range []string{"wordpress", "backup", "migration", "plugin", "rce", "content", "dir", "header"} {
		if _, ok := toks[want]; !ok {
			t.Fatalf("expected token %q in %v", want, toks)
		}
	}
	for _, drop := range []string{"via", "the"} { // stopwords
		if _, ok := toks[drop]; ok {
			t.Fatalf("stopword %q should be dropped", drop)
		}
	}
}

func TestLessonRelevanceScoreCueWeightedOverAction(t *testing.T) {
	ctx := relevanceTokens("wordpress backup plugin")
	cueHit := Lesson{Cue: "WordPress Backup Migration plugin detected", Action: "do something generic"}
	actHit := Lesson{Cue: "generic situation", Action: "exploit the wordpress backup plugin"}
	none := Lesson{Cue: "django template", Action: "info disclosure"}
	cs := lessonRelevanceScore(cueHit, ctx)
	as := lessonRelevanceScore(actHit, ctx)
	ns := lessonRelevanceScore(none, ctx)
	if !(cs > as && as > ns) {
		t.Fatalf("expected cueHit(%d) > actionHit(%d) > none(%d)", cs, as, ns)
	}
	if ns != 0 {
		t.Fatalf("irrelevant lesson should score 0, got %d", ns)
	}
	if lessonRelevanceScore(cueHit, nil) != 0 {
		t.Fatal("empty context must score 0")
	}
}

func TestRankLessonsByRelevancePromotesMatchAndIsStable(t *testing.T) {
	// Incoming order mimics the DB order (newest/positive first): a Django
	// lesson and two generic ones ahead of the WordPress one.
	lessons := []Lesson{
		{ID: 50, Cue: "Django template SSTI suspected", Action: "use debug tag"},
		{ID: 40, Cue: "generic recon", Action: "enumerate endpoints"},
		{ID: 30, Cue: "generic auth", Action: "try default creds"},
		{ID: 20, Cue: "WordPress Backup Migration plugin at vulnerable version", Action: "exploit content-dir include for RCE"},
	}
	got := rankLessonsByRelevance(lessons, "Target runs WordPress with the Backup Migration plugin")
	if got[0].ID != 20 {
		t.Fatalf("WordPress lesson (20) should rank first, got id=%d", got[0].ID)
	}
	// The three zero-score lessons must keep their original relative order.
	var zeros []int64
	for _, l := range got {
		if l.ID != 20 {
			zeros = append(zeros, l.ID)
		}
	}
	want := []int64{50, 40, 30}
	for i := range want {
		if zeros[i] != want[i] {
			t.Fatalf("stable tiebreak broken: got %v want %v", zeros, want)
		}
	}
}

func TestRankLessonsByRelevanceNoContextUnchanged(t *testing.T) {
	lessons := []Lesson{{ID: 3}, {ID: 2}, {ID: 1}}
	got := rankLessonsByRelevance(lessons, "   .,  ") // no significant tokens
	for i := range lessons {
		if got[i].ID != lessons[i].ID {
			t.Fatalf("order changed with empty context: %v", got)
		}
	}
}
