package main

import (
	"cmp"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"
)

// Preference order of meal types per time-of-day window; remaining types
// follow in Mealie's enum order.
var enumOrder = []string{"breakfast", "lunch", "dinner", "side", "snack", "drink", "dessert"}

func mealPreference(now time.Time) []string {
	mins := now.Hour()*60 + now.Minute()
	var first []string
	switch {
	case mins < 11*60+30:
		first = []string{"breakfast", "lunch", "dinner"}
	case mins < 16*60+30:
		first = []string{"lunch", "dinner", "breakfast"}
	default:
		first = []string{"dinner", "lunch", "breakfast"}
	}
	out := slices.Clone(first)
	for _, t := range enumOrder {
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

func safeSlug(s string) bool {
	return s != "" && s != "." && s != ".." && filepath.Base(s) == s
}

// pickCurrent chooses the slug of the meal that is "on" at the given local
// time, or "" if none. built is the set of slugs that exist in the output.
func pickCurrent(entries []MealPlanEntry, now time.Time, built map[string]bool) string {
	today := now.Format("2006-01-02")
	var days, weeks []MealPlanEntry
	for _, e := range entries {
		if e.Recipe == nil || !safeSlug(e.Recipe.Slug) || !built[e.Recipe.Slug] {
			continue
		}
		if e.EndDate == nil || *e.EndDate == "" {
			if e.Date == today {
				days = append(days, e)
			}
		} else if e.Date <= today && today <= *e.EndDate {
			weeks = append(weeks, e)
		}
	}

	if len(days) > 0 {
		for _, typ := range mealPreference(now) {
			var best *MealPlanEntry
			for i := range days {
				if days[i].EntryType != typ {
					continue
				}
				if best == nil || days[i].Position < best.Position {
					best = &days[i]
				}
			}
			if best != nil {
				return best.Recipe.Slug
			}
		}
		// Unknown entry type: fall back to the first entry.
		return days[0].Recipe.Slug
	}

	if len(weeks) > 0 {
		slices.SortStableFunc(weeks, func(a, b MealPlanEntry) int {
			if c := cmp.Compare(a.Position, b.Position); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})
		seed, _ := strconv.ParseUint(now.Format("20060102"), 10, 64)
		r := rand.New(rand.NewPCG(seed, 0))
		return weeks[r.IntN(len(weeks))].Recipe.Slug
	}
	return ""
}

// linkCurrent points OutDir/current at the current recipe's folder via a
// relative symlink, or removes a stale link when there is none.
func (s *Site) linkCurrent() error {
	target := filepath.Join(s.OutDir, "current")
	fi, err := os.Lstat(target)
	exists := err == nil
	if exists && fi.Mode()&os.ModeSymlink == 0 {
		slog.Warn("output/current exists and is not a symlink; leaving it alone", "path", target)
		return nil
	}
	if s.Current == "" {
		if exists {
			if err := os.Remove(target); err != nil {
				return fmt.Errorf("remove stale current link: %w", err)
			}
		}
		return nil
	}
	if s.Current == "current" || !safeSlug(s.Current) {
		slog.Warn("cannot link current to this slug", "slug", s.Current)
		return nil
	}
	if st, err := os.Stat(filepath.Join(s.OutDir, s.Current)); err != nil || !st.IsDir() {
		slog.Warn("current recipe folder missing; not linking", "slug", s.Current)
		return nil
	}
	tmp := target + ".tmp"
	_ = os.Remove(tmp)
	if err := os.Symlink(s.Current, tmp); err != nil {
		return fmt.Errorf("create current symlink: %w", err)
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace current symlink: %w", err)
	}
	return nil
}
