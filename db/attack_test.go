package db

import (
	"slices"
	"testing"
)

func TestMapAttackTechniques(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []string
	}{
		{"empty", "", nil},
		{"whitespace only", "   \t\n", nil},
		{"no keyword", "general reconnaissance of the target overview", nil},
		{"sqli -> T1190", "Confirmed sqli: union-based extraction", []string{"T1190"}},
		{"xss -> T1189", "reflected xss in search parameter", []string{"T1189"}},
		{"idor -> T1078", "idor on sequential object id", []string{"T1078"}},
		{"jwt -> T1528", "forge a jwt with alg none", []string{"T1528"}},
		{
			"multiple distinct classes dedupe and sort",
			"chained sqli to rce then jwt forgery",
			[]string{"T1190", "T1528"}, // sqli+rce both T1190 (deduped), jwt T1528
		},
		{"case insensitive", "SQL Injection confirmed", []string{"T1190"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := MapAttackTechniques(c.text)
			if !slices.Equal(got, c.want) {
				t.Fatalf("MapAttackTechniques(%q) = %v, want %v", c.text, got, c.want)
			}
		})
	}
}

// Every id the mapper can emit must be in the known set the linter validates
// against; otherwise a mapped tag would be dropped as unknown.
func TestMapAttackTechniquesAllKnown(t *testing.T) {
	for _, kt := range attackKeywordTechnique {
		if !attackTechniqueKnown[kt.technique] {
			t.Fatalf("keyword %q maps to %q which is not in attackTechniqueKnown", kt.keyword, kt.technique)
		}
	}
}

// Output must be deterministic (sorted) regardless of keyword order in the text.
func TestMapAttackTechniquesDeterministicOrder(t *testing.T) {
	a := MapAttackTechniques("jwt theft and then sqli")
	b := MapAttackTechniques("sqli and then jwt theft")
	if !slices.Equal(a, b) {
		t.Fatalf("order-dependent output: %v vs %v", a, b)
	}
	if !slices.IsSorted(a) {
		t.Fatalf("output not sorted: %v", a)
	}
}

// A keyword-dense string must never exceed the per-lesson cap.
func TestMapAttackTechniquesBounded(t *testing.T) {
	dense := "sqli xss idor jwt privilege escalation brute force open redirect " +
		"request smuggling cors misconfiguration session hijack exposed secret"
	got := MapAttackTechniques(dense)
	if len(got) > attackMaxTechniques {
		t.Fatalf("got %d techniques, cap is %d: %v", len(got), attackMaxTechniques, got)
	}
}
