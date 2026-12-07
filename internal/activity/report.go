// Package activity aggregates GitHub commit data into a repository activity
// report: per-branch commit counts and a GitHub-style daily heatmap.
package activity

import (
	"math"
	"sort"
	"time"
)

// DateLayout is the layout used for calendar days in reports.
const DateLayout = "2006-01-02"

// Repository describes the repository a report was generated for.
type Repository struct {
	FullName      string `json:"fullName"`
	Description   string `json:"description,omitempty"`
	URL           string `json:"url,omitempty"`
	DefaultBranch string `json:"defaultBranch"`
	Private       bool   `json:"private"`
	Archived      bool   `json:"archived"`
	Stars         int    `json:"stars"`
	Forks         int    `json:"forks"`
}

// Range is the calendar window covered by a report.
type Range struct {
	Start string `json:"start"`
	End   string `json:"end"`
	Weeks int    `json:"weeks"`
	Days  int    `json:"days"`
}

// Day is the commit count for a single calendar day.
type Day struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
	Level int    `json:"level"`
}

// Branch contains commit statistics for one branch.
type Branch struct {
	Name               string `json:"name"`
	SHA                string `json:"sha"`
	Default            bool   `json:"default"`
	Protected          bool   `json:"protected"`
	Commits            int    `json:"commits"`
	LastCommitInWindow string `json:"lastCommitInWindow,omitempty"`
	Error              string `json:"error,omitempty"`
}

// Summary contains aggregate activity statistics.
type Summary struct {
	TotalCommits               int     `json:"totalCommits"`
	BranchCount                int     `json:"branchCount"`
	BranchCommitSum            int     `json:"branchCommitSum"`
	ActiveDays                 int     `json:"activeDays"`
	AverageCommitsPerActiveDay float64 `json:"averageCommitsPerActiveDay"`
	BusiestDay                 *Day    `json:"busiestDay,omitempty"`
	CurrentStreak              int     `json:"currentStreak"`
	LongestStreak              int     `json:"longestStreak"`
	FirstCommitDate            string  `json:"firstCommitDate,omitempty"`
	LastCommitDate             string  `json:"lastCommitDate,omitempty"`
}

// Report is the complete activity report returned by the API and used to
// render the SVG heatmap.
type Report struct {
	Repository  Repository `json:"repository"`
	Range       Range      `json:"range"`
	Summary     Summary    `json:"summary"`
	Branches    []Branch   `json:"branches"`
	Days        []Day      `json:"days"`
	Warnings    []string   `json:"warnings,omitempty"`
	GeneratedAt time.Time  `json:"generatedAt"`
}

// AssignLevels sets Day.Level to a GitHub-like intensity from 0 to 4.
func AssignLevels(days []Day) {
	var counts []int
	for _, day := range days {
		if day.Count > 0 {
			counts = append(counts, day.Count)
		}
	}
	if len(counts) == 0 {
		return
	}

	sort.Ints(counts)
	minimum, maximum := counts[0], counts[len(counts)-1]
	if minimum == maximum {
		for i := range days {
			if days[i].Count > 0 {
				days[i].Level = 1
			}
		}
		return
	}

	q1 := counts[len(counts)/4]
	q2 := counts[len(counts)/2]
	q3 := counts[(3*len(counts))/4]

	for i := range days {
		count := days[i].Count
		switch {
		case count == 0:
			days[i].Level = 0
		case count >= maximum:
			days[i].Level = 4
		case count <= q1:
			days[i].Level = 1
		case count <= q2:
			days[i].Level = 2
		case count <= q3:
			days[i].Level = 3
		default:
			days[i].Level = 4
		}
	}
}

func summarize(days []Day) Summary {
	var summary Summary
	var currentRun int
	var firstActive, lastActive string

	for _, day := range days {
		summary.TotalCommits += day.Count
		if day.Count > 0 && (summary.BusiestDay == nil || day.Count > summary.BusiestDay.Count) {
			busiest := day
			summary.BusiestDay = &busiest
		}
		if day.Count > 0 {
			summary.ActiveDays++
			currentRun++
			if currentRun > summary.LongestStreak {
				summary.LongestStreak = currentRun
			}
			if firstActive == "" {
				firstActive = day.Date
			}
			lastActive = day.Date
		} else {
			currentRun = 0
		}
	}

	if summary.ActiveDays > 0 {
		summary.AverageCommitsPerActiveDay = math.Round(float64(summary.TotalCommits)/float64(summary.ActiveDays)*100) / 100
	}

	// A zero on the current day should not reset today's streak until the day
	// is over. Start counting from yesterday in that case.
	index := len(days) - 1
	if index >= 0 && days[index].Count == 0 {
		index--
	}
	for ; index >= 0 && days[index].Count > 0; index-- {
		summary.CurrentStreak++
	}

	summary.FirstCommitDate = firstActive
	summary.LastCommitDate = lastActive
	return summary
}

func sortBranches(branches []Branch) {
	sort.SliceStable(branches, func(i, j int) bool {
		left, right := branches[i], branches[j]
		if left.Default != right.Default {
			return left.Default
		}
		if left.Commits != right.Commits {
			return left.Commits > right.Commits
		}
		return left.Name < right.Name
	})
}

func validateWeeks(weeks int) int {
	if weeks <= 0 {
		return 53
	}
	if weeks > 53 {
		return 53
	}
	return weeks
}

func formatDay(value time.Time) string {
	return value.UTC().Format(DateLayout)
}

func ensureUTC(value time.Time) time.Time {
	return time.Date(value.Year(), value.Month(), value.Day(), 0, 0, 0, 0, time.UTC)
}

func daysInclusive(start, end time.Time) int {
	return int(end.Sub(start).Hours()/24) + 1
}
