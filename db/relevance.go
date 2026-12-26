package db

import (
	"sort"
	"strings"
)

// relevanceStopwords are high-frequency tokens that carry no targeting signal,
// so they are dropped before scoring lesson relevance. The list is deliberately
// small: real targeting terms (wordpress, django, ssti, sqli, redis, ...) must
// survive, only generic filler is removed.
var relevanceStopwords = map[string]struct{}{
	"the": {}, "and": {}, "for": {}, "with": {}, "this": {}, "that": {}, "from": {},
	"into": {}, "via": {}, "use": {}, "using": {}, "run": {}, "step": {}, "steps": {},
	"when": {}, "where": {}, "which": {}, "your": {}, "you": {}, "are": {}, "was": {},
	"not": {}, "its": {}, "can": {}, "will": {}, "has": {}, "have": {}, "they": {},
	"then": {}, "than": {}, "but": {}, "any": {}, "all": {}, "one": {}, "two": {},
	"get": {}, "put": {}, "out": {}, "off": {}, "see": {}, "try": {}, "also": {},
	"target": {}, "response": {}, "request": {}, "server": {}, "http": {}, "https": {},
}

// relevanceTokens lowercases s, splits on any non-alphanumeric run, and returns
// the set of significant tokens: length >= 3 and not a stopword. Deterministic
// and allocation-light; used for both task context and lesson text.
func relevanceTokens(s string) map[string]struct{} {
	out := map[string]struct{}{}
	var cur strings.Builder
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		t := cur.String()
		cur.Reset()
		if len(t) < 3 {
			return
		}
		if _, skip := relevanceStopwords[t]; skip {
			return
		}
		out[t] = struct{}{}
	}
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

// lessonRelevanceScore counts how many distinct context tokens appear in the
// lesson text. A cue hit scores 2 and an action hit scores 1, because the cue
// states the situation the lesson applies to, so matching it is the stronger
// signal that the lesson fits the current task.
func lessonRelevanceScore(l Lesson, ctx map[string]struct{}) int {
	if len(ctx) == 0 {
		return 0
	}
	cueToks := relevanceTokens(l.Cue)
	actToks := relevanceTokens(l.Action)
	score := 0
	for t := range ctx {
		if _, ok := cueToks[t]; ok {
			score += 2
			continue
		}
		if _, ok := actToks[t]; ok {
			score++
		}
	}
	return score
}

// rankLessonsByRelevance stably re-orders lessons by descending relevance to
// contextText, keeping the incoming order as the tiebreaker so equally-relevant
// lessons retain their prior ranking (kind, support, id). With no significant
// context tokens, or fewer than two lessons, it returns the input unchanged so
// the caller's existing ordering is preserved exactly.
func rankLessonsByRelevance(lessons []Lesson, contextText string) []Lesson {
	ctx := relevanceTokens(contextText)
	if len(ctx) == 0 || len(lessons) < 2 {
		return lessons
	}
	type scored struct {
		l     Lesson
		score int
		idx   int
	}
	arr := make([]scored, len(lessons))
	for i, l := range lessons {
		arr[i] = scored{l: l, score: lessonRelevanceScore(l, ctx), idx: i}
	}
	sort.SliceStable(arr, func(i, j int) bool {
		if arr[i].score != arr[j].score {
			return arr[i].score > arr[j].score
		}
		return arr[i].idx < arr[j].idx
	})
	out := make([]Lesson, len(lessons))
	for i := range arr {
		out[i] = arr[i].l
	}
	return out
}
