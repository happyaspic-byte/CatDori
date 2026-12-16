package gitops

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// GitHub exposes two independent sources of CI evidence. Check runs use
// filter=latest and the combined status API supplies the latest status per
// context. Do not accept a passing subset when pagination fails or drifts.
func (g GitHub) checks(ctx context.Context, repo, sha string) ([]Check, error) {
	checks := make([]Check, 0)
	for _, source := range []string{"check", "status"} {
		seen := make(map[int64]bool)
		start := len(checks)
		count := -1
		for page := 1; ; page++ {
			if page > 10 {
				return nil, errors.New("GitHub check listing exceeds safe pagination limit")
			}
			var result struct {
				Count *int   `json:"total_count"`
				SHA   string `json:"sha"`
				State string `json:"state"`
				Runs  []struct {
					ID         int64  `json:"id"`
					Name       string `json:"name"`
					SHA        string `json:"head_sha"`
					Status     string `json:"status"`
					Conclusion string `json:"conclusion"`
				} `json:"check_runs"`
				Statuses []struct {
					ID      int64  `json:"id"`
					Context string `json:"context"`
					State   string `json:"state"`
				} `json:"statuses"`
			}
			path := "/commits/" + sha + "/"
			if source == "check" {
				path += "check-runs?filter=latest&"
			} else {
				path += "status?"
			}
			path += fmt.Sprintf("per_page=100&page=%d", page)
			if err := g.get(ctx, repo, path, &result); err != nil {
				return nil, err
			}
			if result.Count == nil || *result.Count < 0 || (count >= 0 && count != *result.Count) {
				return nil, errors.New("incomplete or changing GitHub check count")
			}
			count = *result.Count
			add := func(id int64, name, state string) error {
				if id <= 0 || seen[id] || strings.TrimSpace(name) == "" {
					return errors.New("invalid or duplicate GitHub check")
				}
				seen[id] = true
				checks = append(checks, Check{Source: source, Name: name, State: state})
				return nil
			}
			if source == "check" {
				if result.Runs == nil {
					return nil, errors.New("missing GitHub check runs")
				}
				for _, run := range result.Runs {
					if run.SHA != sha {
						return nil, errors.New("GitHub check run SHA mismatch")
					}
					state := "pending"
					if run.Status == "completed" {
						switch run.Conclusion {
						case "success":
							state = "success"
						case "skipped", "neutral":
							state = "skipped"
						default:
							state = "failure"
						}
					}
					if err := add(run.ID, run.Name, state); err != nil {
						return nil, err
					}
				}
			} else {
				if result.SHA != sha || result.Statuses == nil {
					return nil, errors.New("missing or stale GitHub commit status")
				}
				if count > 0 && result.State != "success" && result.State != "failure" && result.State != "pending" {
					return nil, errors.New("invalid GitHub status summary")
				}
				for _, status := range result.Statuses {
					state := status.State
					if state == "error" {
						state = "failure"
					}
					if state != "success" && state != "pending" && state != "failure" {
						return nil, errors.New("unknown GitHub commit status")
					}
					if err := add(status.ID, status.Context, state); err != nil {
						return nil, err
					}
				}
			}
			if len(seen) == count {
				if source == "status" && count > 0 && summarize(checks[start:]) != result.State {
					return nil, errors.New("GitHub status summary disagrees with individual results")
				}
				break
			}
			if len(seen) > count || len(result.Runs)+len(result.Statuses) != 100 {
				return nil, errors.New("incomplete GitHub check pagination")
			}
		}
	}
	sort.Slice(checks, func(i, j int) bool {
		if checks[i].Name != checks[j].Name {
			return checks[i].Name < checks[j].Name
		}
		return checks[i].Source < checks[j].Source
	})
	return checks, nil
}

// A skipped check is not passing evidence. Optional skipped jobs may coexist
// with passing jobs. A configured required check must explicitly succeed.
func summarize(checks []Check) string {
	state := "missing"
	for _, check := range checks {
		switch check.State {
		case "success":
			if state == "missing" {
				state = "success"
			}
		case "skipped":
		case "pending":
			state = "pending"
		default:
			return "failure"
		}
	}
	return state
}

func (g GitHub) reviews(ctx context.Context, repo string, number int, sha string) (string, error) {
	type vote struct {
		ID   int64 `json:"id"`
		User struct {
			Login string `json:"login"`
		} `json:"user"`
		State     string    `json:"state"`
		SHA       string    `json:"commit_id"`
		Submitted time.Time `json:"submitted_at"`
	}
	latest := map[string]vote{}
	for page := 1; ; page++ {
		if page > 20 {
			return "", errors.New("too many reviews to verify")
		}
		var rows []vote
		if err := g.get(ctx, repo, fmt.Sprintf("/pulls/%d/reviews?per_page=100&page=%d", number, page), &rows); err != nil {
			return "", err
		}
		if rows == nil {
			return "", errors.New("missing GitHub review listing")
		}
		for _, row := range rows {
			switch row.State {
			case "COMMENTED", "PENDING":
				continue
			case "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
			default:
				return "", errors.New("unknown GitHub review state")
			}
			login := strings.ToLower(row.User.Login)
			if row.ID <= 0 || login == "" {
				return "", errors.New("missing review identity")
			}
			last := latest[login]
			if row.Submitted.After(last.Submitted) || (row.Submitted.Equal(last.Submitted) && row.ID > last.ID) {
				latest[login] = row
			}
		}
		if len(rows) < 100 {
			break
		}
	}
	state := "none"
	for _, row := range latest {
		if row.State == "CHANGES_REQUESTED" {
			return "changes_requested", nil
		}
		if row.State == "APPROVED" && row.SHA == sha {
			state = "approved"
		}
	}
	return state, nil
}
