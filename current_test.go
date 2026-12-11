package main

import (
	"testing"
	"time"
)

func ptr(s string) *string { return &s }

func day(id int, typ, slug string, pos int) MealPlanEntry {
	e := MealPlanEntry{ID: id, Date: "2026-12-11", EntryType: typ, Position: pos}
	if slug != "" {
		e.Recipe = &MealRecipe{ID: slug, Slug: slug}
	}
	return e
}

func week(id int, slug string) MealPlanEntry {
	e := day(id, "dinner", slug, 0)
	e.Date, e.EndDate = "2026-12-06", ptr("2026-12-12")
	return e
}

func at(h, m int) time.Time { return time.Date(2026, 12, 11, h, m, 0, 0, time.Local) }

func TestPickCurrent(t *testing.T) {
	all := map[string]bool{"b": true, "l": true, "d": true, "s": true, "w1": true, "w2": true, "x": true}
	full := []MealPlanEntry{day(1, "dinner", "d", 0), day(2, "breakfast", "b", 0), day(3, "lunch", "l", 0)}
	tests := []struct {
		name    string
		entries []MealPlanEntry
		now     time.Time
		built   map[string]bool
		want    string
	}{
		{"morning", full, at(8, 0), all, "b"},
		{"before 11:30", full, at(11, 29), all, "b"},
		{"at 11:30", full, at(11, 30), all, "l"},
		{"noon", full, at(12, 0), all, "l"},
		{"16:29", full, at(16, 29), all, "l"},
		{"16:30", full, at(16, 30), all, "d"},
		{"evening", full, at(19, 0), all, "d"},
		{"only dinner at noon", []MealPlanEntry{day(1, "dinner", "d", 0)}, at(12, 0), all, "d"},
		{"only breakfast at night", []MealPlanEntry{day(1, "breakfast", "b", 0)}, at(19, 0), all, "b"},
		{"snack only", []MealPlanEntry{day(1, "snack", "s", 0)}, at(12, 0), all, "s"},
		{"lowest position wins", []MealPlanEntry{day(1, "dinner", "d", 2), day(2, "dinner", "x", 1)}, at(19, 0), all, "x"},
		{"no recipe ignored", []MealPlanEntry{day(1, "dinner", "", 0), day(2, "snack", "s", 0)}, at(19, 0), all, "s"},
		{"unbuilt skipped", full, at(19, 0), map[string]bool{"l": true}, "l"},
		{"other date ignored", []MealPlanEntry{{Date: "2026-12-10", EntryType: "dinner", Recipe: &MealRecipe{Slug: "d"}}}, at(19, 0), all, ""},
		{"day beats week", []MealPlanEntry{week(9, "w1"), day(1, "dinner", "d", 0)}, at(19, 0), all, "d"},
		{"empty", nil, at(12, 0), all, ""},
		{"unsafe slug", []MealPlanEntry{day(1, "dinner", "../x", 0)}, at(19, 0), map[string]bool{"../x": true}, ""},
		{"week out of range", []MealPlanEntry{func() MealPlanEntry { e := week(1, "w1"); e.EndDate = ptr("2026-12-10"); return e }()}, at(12, 0), all, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := pickCurrent(tc.entries, tc.now, tc.built); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPickCurrentWeekStable(t *testing.T) {
	entries := []MealPlanEntry{week(1, "w1"), week(2, "w2")}
	built := map[string]bool{"w1": true, "w2": true}
	a := pickCurrent(entries, at(9, 0), built)
	if a != "w1" && a != "w2" {
		t.Fatalf("got %q", a)
	}
	if b := pickCurrent(entries, at(20, 0), built); a != b {
		t.Errorf("pick changed within a day: %q vs %q", a, b)
	}
}
