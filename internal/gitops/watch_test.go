package gitops

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestOpenPullsListsMetadataWithoutWrites(t *testing.T) {
	g := dummy(t, func(r *http.Request, path string) any {
		if r.Method != http.MethodGet || path != "/pulls" {
			t.Fatalf("unexpected request %s %s", r.Method, path)
		}
		q := r.URL.Query()
		if q.Get("state") != "open" || q.Get("sort") != "updated" || q.Get("direction") != "desc" || q.Get("per_page") != "100" || q.Get("page") != "1" {
			t.Fatal("unexpected pull request query", q)
		}
		return []any{
			fields{
				"number": 49, "title": "Add telemetry", "body": "Body text", "state": "open", "draft": false,
				"updated_at": "2026-12-15T09:54:38Z", "created_at": "2026-12-14T00:00:00Z",
				"user": fields{"login": "alice"}, "labels": []any{fields{"name": "bug"}},
				"head": fields{"ref": "feature/x", "sha": tested, "repo": fields{"full_name": sampleRepo}},
				"base": fields{"ref": "main", "sha": baseSHA},
			},
			fields{
				"number": 50, "title": "Draft change", "body": "From a fork", "state": "open", "draft": true,
				"updated_at": "2026-12-15T10:00:00Z",
				"user":       fields{"login": "bob"}, "labels": []any{},
				"head": fields{"ref": "topic", "sha": mergedSHA, "repo": fields{"full_name": "fork/repository"}},
				"base": fields{"ref": "main", "sha": baseSHA},
			},
		}
	})
	rows, err := g.OpenPulls(context.Background(), sampleRepo)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	first := rows[0]
	if first.Number != 49 || first.URL != "https://github.com/"+sampleRepo+"/pull/49" || first.HeadSHA != tested || first.HeadRef != "feature/x" ||
		first.BaseRef != "main" || first.Author != "alice" || first.Fork || first.Draft || len(first.Labels) != 1 || first.Labels[0] != "bug" ||
		first.UpdatedAt != "2026-12-15T09:54:38Z" {
		t.Fatalf("unexpected pull: %+v", first)
	}
	if second := rows[1]; !second.Draft || !second.Fork || len(second.Labels) != 0 {
		t.Fatalf("fork or draft not detected: %+v", second)
	}
}

func TestOpenPullsRejectsIncompleteRows(t *testing.T) {
	for _, row := range []fields{
		{"number": 49, "state": "open", "draft": false, "updated_at": "now", "head": fields{"ref": "x", "sha": "short"}, "base": fields{"ref": "main"}},
		{"number": 49, "state": "closed", "draft": false, "updated_at": "now", "head": fields{"ref": "x", "sha": tested}, "base": fields{"ref": "main"}},
		{"number": 49, "state": "open", "draft": false, "updated_at": "", "created_at": "", "head": fields{"ref": "x", "sha": tested}, "base": fields{"ref": "main"}},
	} {
		g := dummy(t, func(*http.Request, string) any { return []any{row} })
		if _, err := g.OpenPulls(context.Background(), sampleRepo); err == nil {
			t.Fatalf("accepted incomplete pull row %v", row)
		}
	}
}

func TestOpenIssuesSkipsPullRequests(t *testing.T) {
	g := dummy(t, func(r *http.Request, path string) any {
		if r.Method != http.MethodGet || path != "/issues" {
			t.Fatalf("unexpected request %s %s", r.Method, path)
		}
		q := r.URL.Query()
		if q.Get("state") != "open" || q.Get("sort") != "updated" || q.Get("per_page") != "100" {
			t.Fatal("unexpected issue query", q)
		}
		return []any{
			fields{"number": 7, "title": "PR in issue list", "state": "open", "pull_request": fields{"url": "https://api.github.com/x"}},
			fields{
				"number": 12, "title": "Crash", "body": "Steps", "state": "open",
				"updated_at": "2026-12-19T01:00:00Z", "user": fields{"login": "carol"},
				"labels": []any{fields{"name": "bug"}, fields{"name": " "}},
			},
		}
	})
	rows, err := g.OpenIssues(context.Background(), sampleRepo)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if rows[0].Number != 12 || rows[0].URL != "https://github.com/"+sampleRepo+"/issues/12" || rows[0].Author != "carol" ||
		rows[0].UpdatedAt != "2026-12-19T01:00:00Z" || len(rows[0].Labels) != 1 || rows[0].Labels[0] != "bug" {
		t.Fatalf("unexpected issue: %+v", rows[0])
	}
}

func TestCommentWritesOnceAndRequiresToken(t *testing.T) {
	posts := 0
	g := dummy(t, func(r *http.Request, path string) any {
		if r.Method != http.MethodPost || path != "/issues/49/comments" {
			t.Fatalf("unexpected request %s %s", r.Method, path)
		}
		body := readWrite(t, r)
		if !strings.Contains(body["body"], "CatDori watch") {
			t.Fatal(body)
		}
		posts++
		return fields{"id": 12345}
	})
	id, err := g.Comment(context.Background(), sampleRepo, 49, "CatDori watch summary")
	if err != nil || id != 12345 || posts != 1 {
		t.Fatal(id, posts, err)
	}
	g.Token = ""
	if _, err := g.Comment(context.Background(), sampleRepo, 49, "CatDori watch summary"); err == nil {
		t.Fatal("comment without token accepted")
	}
	for _, bad := range []struct {
		repo   string
		number int
		body   string
	}{{sampleRepo, 0, "x"}, {sampleRepo, 49, "  "}, {sampleRepo, 49, "a\x00b"}, {"bad", 49, "x"}, {sampleRepo, 49, strings.Repeat("x", 60001)}} {
		if _, err := (GitHub{Token: "fixture"}).Comment(context.Background(), bad.repo, bad.number, bad.body); err == nil {
			t.Fatalf("accepted invalid comment %+v", bad)
		}
	}
	// A failed write is never retried.
	calls := 0
	failing := GitHub{Token: "fixture", Transport: fixture(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, "private", 503)
	})}
	if _, err := failing.Comment(context.Background(), sampleRepo, 49, "x"); err == nil || calls != 1 {
		t.Fatal("comment write was retried", calls, err)
	}
}
