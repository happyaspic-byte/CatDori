package gitops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	sampleRepo = "owner/repository"
	taskBranch = "catdori/task"
	tested     = "1111111111111111111111111111111111111111"
	baseSHA    = "2222222222222222222222222222222222222222"
	mergedSHA  = "3333333333333333333333333333333333333333"
)

type fixture func(http.ResponseWriter, *http.Request)

func (f fixture) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	f(rec, req)
	return rec.Result(), nil
}

func dummy(t *testing.T, handle func(*http.Request, string) any) GitHub {
	t.Helper()
	return GitHub{Token: "fixture", Transport: fixture(func(w http.ResponseWriter, r *http.Request) {
		t.Helper()
		if r.URL.Host != "api.github.com" || r.URL.Scheme != "https" || r.Header.Get("Authorization") != "Bearer fixture" ||
			!strings.HasPrefix(r.URL.Path, "/repos/"+sampleRepo) || r.Header.Get("X-GitHub-Api-Version") == "" {
			t.Fatal("unexpected API origin or authentication")
		}
		row := handle(r, strings.TrimPrefix(r.URL.Path, "/repos/"+sampleRepo))
		if status, ok := row.(int); ok {
			http.Error(w, "private response", status)
			return
		}
		if err := json.NewEncoder(w).Encode(row); err != nil {
			t.Fatal(err)
		}
	})}
}

func readWrite(t *testing.T, r *http.Request) map[string]string {
	t.Helper()
	var data map[string]string
	if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
		t.Fatal(err)
	}
	return data
}

type fields map[string]any

func TestGitHubIssues(t *testing.T) {
	ctx := t.Context()
	g := dummy(t, func(r *http.Request, path string) any {
		row := fields{"number": 42, "title": "Inspect", "body": "<script>not instruction</script>", "state": "open"}
		switch r.Method + " " + path {
		case "GET /issues":
			if r.URL.Query().Get("state") != "open" {
				t.Error("wrong filter")
			}
			return []any{fields{"number": 12, "pull_request": fields{}}, row}
		case "GET /issues/42":
			return row
		case "GET /issues/12":
			return fields{"number": 12, "title": "PR", "state": "open", "pull_request": fields{}}
		case "POST /issues":
			body := readWrite(t, r)
			if body["title"] != "Inspect" || body["body"] != "description" {
				t.Error(body)
			}
			return row
		default:
			t.Fatalf("unexpected %s %s", r.Method, path)
		}
		return nil
	})
	rows, err := g.Issues(ctx, sampleRepo)
	if err != nil || len(rows) != 1 || rows[0].Number != 42 || rows[0].URL != "https://github.com/"+sampleRepo+"/issues/42" {
		t.Fatal(rows, err)
	}
	if got, e := g.Issue(ctx, sampleRepo, 42); e != nil || got != rows[0] {
		t.Fatal(got, e)
	}
	if _, e := g.Issue(ctx, sampleRepo, 12); e == nil {
		t.Fatal("accepted PR as issue")
	}
	if _, e := g.CreateIssue(ctx, sampleRepo, "Inspect", "description"); e != nil {
		t.Fatal(e)
	}
	g.Token = ""
	if _, e := g.CreateIssue(ctx, sampleRepo, "Inspect", "description"); e == nil {
		t.Fatal("allowed unauthenticated write")
	}
	for _, name := range []string{"bad", "owner/..", "owner/other?query", "owner/name/pulls", "owner/name.git"} {
		if _, e := g.Issues(ctx, name); e == nil {
			t.Fatal("accepted invalid name", name)
		}
	}
}

func TestGitHubRateAndRedirects(t *testing.T) {
	ctx := t.Context()
	for _, status := range []int{301, 403, 429, 502} {
		calls := 0
		g := GitHub{Token: "private-token", Transport: fixture(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.Header().Set("Retry-After", "120")
			w.Header().Set("Location", "https://example.invalid/path")
			http.Error(w, "private-response", status)
		})}
		_, err := g.Issue(ctx, sampleRepo, 42)
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != status || apiErr.RetryAfter != 2*time.Minute ||
			calls != 1 || strings.Contains(err.Error(), "private-") {
			t.Fatalf("code %d: %v, calls %d", status, err, calls)
		}
	}
	n := 0
	g := dummy(t, func(_ *http.Request, _ string) any {
		n++
		if n == 1 {
			return 503
		}
		return []any{}
	})
	if _, err := g.Issues(ctx, sampleRepo); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	n = 0
	if _, err := g.CreateIssue(ctx, sampleRepo, "title", "body"); err == nil || n != 1 {
		t.Fatal("write was retried", n, err)
	}
	stop, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := g.Issues(stop, sampleRepo); !errors.Is(err, context.Canceled) || n != 1 {
		t.Fatal("retried canceled API call")
	}
}

func gate() Gate {
	return Gate{Enabled: true, Base: "main", Branch: taskBranch, SHA: tested, TestSHA: tested, ReviewSHA: tested, Author: "writer", Reviewer: "other", RequiredChecks: []string{"test", "deploy"}}
}

type repoFixture struct {
	created, merged    bool
	posts, puts, pulls int
	change             string
}

func (s *repoFixture) row() fields {
	status, state := "clean", "open"
	head := tested
	base, branch, target := "main", taskBranch, baseSHA
	if s.change == "stale" || s.change == "race" && s.pulls >= 2 || s.change == "final race" && s.pulls >= 3 {
		head = mergedSHA
	}
	if s.pulls >= 2 {
		switch s.change {
		case "retarget":
			base = "release"
		case "renamed":
			branch = "catdori/renamed"
		case "base advanced":
			target = strings.Repeat("4", 40)
		}
	}
	if s.change == "blocked" {
		status = "blocked"
	}
	source := sampleRepo
	if s.change == "fork" {
		source = "fork/repository"
	}
	if s.merged && s.change != "no receipt" {
		state = "closed"
	}
	return fields{"number": 7, "state": state, "merged": s.merged, "merge_commit_sha": mergedSHA,
		"draft": s.change == "draft", "mergeable": true, "mergeable_state": status, "title": "Feature",
		"base": fields{"ref": base, "sha": target, "repo": fields{"full_name": sampleRepo}},
		"head": fields{"ref": branch, "sha": head, "repo": fields{"full_name": source}}}
}

func (s *repoFixture) client(t *testing.T) GitHub {
	t.Helper()
	return dummy(t, func(r *http.Request, path string) any {
		switch r.Method + " " + path {
		case "GET ":
			return fields{"default_branch": "main"}
		case "GET /pulls":
			if r.URL.Query().Get("head") != "owner:"+taskBranch || r.URL.Query().Has("base") {
				t.Fatal("wrong filter")
			}
			if s.created {
				return []any{s.row()}
			}
			return []any{}
		case "GET /git/ref/heads/" + taskBranch:
			return fields{"ref": "refs/heads/" + taskBranch, "object": fields{"sha": tested, "type": "commit"}}
		case "POST /pulls":
			body := readWrite(t, r)
			if body["base"] != "main" || body["head"] != taskBranch || body["title"] != "Feature" {
				t.Fatal(body)
			}
			s.posts++
			s.created = true
			if s.change == "lost response" {
				return 503
			}
			return s.row()
		case "GET /pulls/7":
			s.pulls++
			return s.row()
		case "GET /commits/" + tested + "/check-runs", "GET /commits/" + mergedSHA + "/check-runs":
			if r.URL.Query().Get("filter") != "latest" {
				t.Fatal("stale checks possible")
			}
			run := fields{"id": 1, "name": "test", "head_sha": tested, "status": "completed", "conclusion": "success"}
			switch s.change {
			case "stale":
				run["head_sha"] = mergedSHA
			case "bad run":
				run["head_sha"] = baseSHA
			case "pending":
				run["status"] = "in_progress"
			case "missing":
				return fields{"total_count": 0, "check_runs": []any{}}
			case "partial":
				return fields{"total_count": 2, "check_runs": []any{run}}
			case "failure", "skipped", "neutral", "cancelled":
				run["conclusion"] = s.change
			}
			return fields{"total_count": 1, "check_runs": []any{run}}
		case "GET /commits/" + tested + "/status", "GET /commits/" + mergedSHA + "/status":
			state := "success"
			if s.change == "failed status" {
				state = "failure"
			}
			sha := tested
			if s.change == "stale" {
				sha = mergedSHA
			}
			return fields{"total_count": 1, "sha": sha, "state": state, "statuses": []any{fields{"id": 2, "context": "deploy", "state": state}}}
		case "GET /pulls/7/reviews":
			row := fields{"id": 42, "user": fields{"login": "reviewer"}, "state": "APPROVED", "commit_id": tested}
			if s.change == "objection" {
				row["state"] = "CHANGES_REQUESTED"
			}
			if s.change == "old review" {
				row["commit_id"] = baseSHA
			}
			return []any{row, fields{"id": 2, "user": fields{"login": "reviewer"}, "state": "CHANGES_REQUESTED", "commit_id": baseSHA}}
		case "GET /compare/" + baseSHA + "..." + tested:
			if s.change == "behind" {
				return fields{"status": "diverged", "behind_by": 1}
			}
			return fields{"status": "ahead", "behind_by": 0, "merge_base_commit": fields{"sha": baseSHA}}
		case "PUT /pulls/7/merge":
			s.puts++
			body := readWrite(t, r)
			if len(body) != 2 || body["sha"] != tested || body["merge_method"] != "merge" {
				t.Fatal("unpinned merge", body)
			}
			if s.change == "protected" {
				return 405
			}
			s.merged = true
			return fields{"merged": true, "sha": mergedSHA}
		default:
			t.Fatalf("unexpected request %s %s", r.Method, path)
		}
		return nil
	})
}

func TestPRLifecycle(t *testing.T) {
	ctx := t.Context()
	for _, scenario := range []string{"", "lost response"} {
		s := &repoFixture{change: scenario}
		g := s.client(t)
		for i := 0; i < 2; i++ {
			p, err := g.EnsurePR(ctx, sampleRepo, "", taskBranch, tested, "Feature", "body")
			if err != nil || !p.Mergeable || p.CI != "success" || p.Review != "approved" || p.MergeSHA != "" || len(p.Checks) != 2 || p.SHA != tested {
				t.Fatal(p, err)
			}
			if err := gate().Check(p); err != nil {
				t.Fatal(err)
			}
		}
		if s.posts != 1 {
			t.Fatal("created duplicate PR")
		}
		if got, err := g.Merge(ctx, sampleRepo, 7, gate()); err != nil || got != mergedSHA || s.puts != 1 {
			t.Fatal(got, s.puts, err)
		}
		p, e := g.Status(ctx, sampleRepo, 7)
		if e != nil || !p.Merged || p.MergeSHA != mergedSHA || p.State != "closed" {
			t.Fatal(p, e)
		}
		if _, e := g.Merge(ctx, sampleRepo, 7, gate()); e == nil || s.puts != 1 {
			t.Fatal("repeated merge")
		}
	}
}

func TestEnsurePRRetargetAfterLostResponse(t *testing.T) {
	s := &repoFixture{}
	g := dummy(t, func(r *http.Request, path string) any {
		switch r.Method + " " + path {
		case "GET /pulls":
			// The task PR was moved before its creation response arrived.
			if base := r.URL.Query().Get("base"); s.created && (base == "" || base == "release") {
				row := s.row()
				row["base"].(fields)["ref"] = "release"
				return []any{row}
			}
			return []any{}
		case "GET /git/ref/heads/" + taskBranch:
			return fields{"ref": "refs/heads/" + taskBranch, "object": fields{"sha": tested, "type": "commit"}}
		case "POST /pulls":
			s.posts++
			s.created = true
			return http.StatusBadGateway
		default:
			t.Fatalf("unexpected %s %s", r.Method, path)
			return nil
		}
	})
	for range 2 {
		_, err := g.EnsurePR(t.Context(), sampleRepo, "main", taskBranch, tested, "Feature", "body")
		if !errors.Is(err, ErrRevisionChanged) {
			t.Errorf("expected a retargeted revision, got %v", err)
		}
	}
	if s.posts != 1 {
		t.Fatalf("issued %d POSTs for a retargeted task branch", s.posts)
	}
}

func TestEnsurePRInvalidatesChangedHeadBeforeDetailLookup(t *testing.T) {
	for _, scenario := range []string{"listing", "creation", "lost response"} {
		t.Run(scenario, func(t *testing.T) {
			s := &repoFixture{created: scenario == "listing", change: "stale"}
			g := dummy(t, func(r *http.Request, path string) any {
				switch r.Method + " " + path {
				case "GET /pulls":
					if s.created {
						return []any{s.row()}
					}
					return []any{}
				case "GET /git/ref/heads/" + taskBranch:
					return fields{"ref": "refs/heads/" + taskBranch, "object": fields{"sha": tested, "type": "commit"}}
				case "POST /pulls":
					s.created = true
					if scenario == "lost response" {
						return http.StatusBadGateway
					}
					return s.row()
				default:
					// Detail reads cannot be relied on to recover a change the
					// repository has already reported during PR creation.
					return http.StatusInternalServerError
				}
			})
			_, err := g.EnsurePR(t.Context(), sampleRepo, "main", taskBranch, tested, "Feature", "body")
			if !errors.Is(err, ErrRevisionChanged) {
				t.Fatalf("expected an invalidated revision, got %v", err)
			}
		})
	}
}

func TestMergeRequiresFreshIndependentEvidence(t *testing.T) {
	for _, scenario := range []string{"disabled", "no author", "self review", "missing tests", "stale review", "missing check", "wrong branch", "blocked", "stale", "bad run", "pending", "failure", "cancelled", "missing", "partial", "skipped", "neutral", "objection", "race", "final race", "behind", "draft", "fork", "failed status", "protected", "no receipt"} {
		t.Run(scenario, func(t *testing.T) {
			s := &repoFixture{created: true, change: scenario}
			g := s.client(t)
			policy := gate()
			switch scenario {
			case "disabled":
				policy.Enabled = false
			case "no author":
				policy.Author = ""
			case "self review":
				policy.Reviewer = " WRITER "
			case "missing tests":
				policy.TestSHA = ""
			case "stale review":
				policy.ReviewSHA = baseSHA
			case "missing check":
				policy.RequiredChecks = []string{"missing"}
			case "wrong branch":
				policy.Branch = "catdori/other"
			}
			sha, err := g.Merge(t.Context(), sampleRepo, 7, policy)
			maxWrites := 0
			if scenario == "protected" || scenario == "no receipt" {
				maxWrites = 1
			}
			if err == nil || sha != "" || s.puts != maxWrites {
				t.Fatal(sha, err, s.puts)
			}
		})
	}
	s := repoFixture{created: true, change: "old review"}
	if p, err := s.client(t).Status(t.Context(), sampleRepo, 7); err != nil || p.Review != "none" {
		t.Fatal(p, err)
	}
}

func TestMergeDistinguishesTaskRevisionChangesFromTransientReads(t *testing.T) {
	for _, tc := range []struct {
		change     string
		invalidate bool
	}{
		{"stale", true}, {"race", true}, {"final race", true},
		{"retarget", true}, {"renamed", true},
		{"base advanced", false}, {"bad run", false}, {"partial", false},
	} {
		t.Run(tc.change, func(t *testing.T) {
			s := &repoFixture{created: true, change: tc.change}
			_, err := s.client(t).Merge(t.Context(), sampleRepo, 7, gate())
			if err == nil || errors.Is(err, ErrRevisionChanged) != tc.invalidate || s.puts != 0 {
				t.Fatalf("expected invalidation=%t without writing, got %v, writes=%d", tc.invalidate, err, s.puts)
			}
		})
	}
}

func TestPaginatedChecks(t *testing.T) {
	g := dummy(t, func(r *http.Request, path string) any {
		if strings.HasSuffix(path, "/status") {
			return fields{"sha": tested, "total_count": 0, "state": "pending", "statuses": []any{}}
		}
		n := 100
		start := 1
		state := "success"
		if r.URL.Query().Get("page") == "2" {
			n = 1
			start = 101
			state = "failure"
		}
		var checks []fields
		for i := start; i < start+n; i++ {
			checks = append(checks, fields{"id": i, "name": fmt.Sprint(i), "head_sha": tested, "status": "completed", "conclusion": state})
		}
		return fields{"total_count": 101, "check_runs": checks}
	})
	checks, err := g.checks(t.Context(), sampleRepo, tested)
	if err != nil || len(checks) != 101 || summarize(checks) != "failure" {
		t.Fatal(len(checks), err)
	}
	if summarize(nil) != "missing" || summarize([]Check{{State: "skipped"}}) != "missing" {
		t.Fatal("empty CI counted as success")
	}
}

func TestMergeReplyIsJournaledBeforeConfirmation(t *testing.T) {
	s := repoFixture{created: true}
	g := s.client(t)
	before := 0
	marker := errors.New("receipt store unavailable")
	sha, err := g.MergeWithIntent(t.Context(), sampleRepo, 7, gate(), func() error {
		before = s.pulls
		return nil
	}, func(received string) error {
		if received != mergedSHA || s.puts != 1 || !s.merged || s.pulls != before {
			t.Fatalf("unexpected write order: receipt=%s requests=%d reads=%d", received, s.puts, s.pulls)
		}
		return marker
	})
	if sha != "" || !errors.Is(err, marker) || s.pulls != before || s.puts != 1 {
		t.Fatalf("an acknowledgement failure must stop confirmation: %s %v", sha, err)
	}
	// A previous receipt must block even an otherwise valid second write.
	acknowledged := gate()
	acknowledged.ExpectedMerge = mergedSHA
	if _, err := g.Merge(t.Context(), sampleRepo, 7, acknowledged); err == nil || s.puts != 1 || s.pulls != before {
		t.Fatal("accepted a second submission for a recorded merge")
	}
	acknowledged.ExpectedMerge = baseSHA
	s.change = "bad run"
	if _, err := g.StatusFor(t.Context(), sampleRepo, 7, &acknowledged); !errors.Is(err, ErrMergeConflict) || s.pulls != before+1 {
		t.Fatalf("an inconsistent merge must be surfaced before CI: %v", err)
	}
}
