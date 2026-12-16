// Package gitops coordinates task-owned linked checkouts on workers and
// SHA-bound GitHub operations on the hub. It never executes a model-supplied
// shell command or changes the user's active checkout.
package gitops

import "net/http"

// Worktree describes one managed checkout. SHA is the HEAD observed when it
// was opened. Commit returns the new SHA. Consumers must scope every review,
// test and publication to a specific SHA, even after reopening a checkout.
type Worktree struct {
	Repo   string `json:"repo"`
	Path   string `json:"path"`
	Branch string `json:"branch"`
	Base   string `json:"base"` // original commit, independent of subsequent base branch movement
	SHA    string `json:"sha"`
}

// TestResult records the outcome of an operator-selected command. Store
// hashes in the task log instead of the potentially sensitive test output.
type TestResult struct {
	SHA           string `json:"sha"`
	Passed        bool   `json:"passed"`
	ExitCode      int    `json:"exit_code"`
	DurationMS    int64  `json:"duration_ms"`
	OutputSHA256  string `json:"output_sha256"`
	CommandSHA256 string `json:"command_sha256"`
}

// GitHub uses the public GitHub API. Configure the API token on the hub
// only. Workers use their own Git credentials for the selected origin.
type GitHub struct {
	Token     string            `json:"-"`
	Transport http.RoundTripper `json:"-"`
}

type Issue struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	State  string `json:"state"`
}

type Check struct {
	Name   string `json:"name"`
	Source string `json:"source"` // check or status
	State  string `json:"state"`
}

type Pull struct {
	Number    int     `json:"number"`
	URL       string  `json:"url"`
	Title     string  `json:"title"`
	State     string  `json:"state"`
	SHA       string  `json:"sha"`
	Base      string  `json:"base"`
	BaseSHA   string  `json:"base_sha"`
	Branch    string  `json:"branch"`
	MergeSHA  string  `json:"merge_sha,omitempty"`
	CI        string  `json:"ci"` // success, failure, pending or missing
	Review    string  `json:"review"`
	Mergeable bool    `json:"mergeable"`
	Merged    bool    `json:"merged"`
	Draft     bool    `json:"draft"`
	Checks    []Check `json:"checks"`
}

// Gate is constructed by the hub from its own durable evidence. Populate
// TestSHA only after successful build/tests and ReviewSHA only after an
// independent positive review. It is not a client-supplied approval.
type Gate struct {
	Enabled        bool     `json:"enabled"`
	Base           string   `json:"base"`
	Branch         string   `json:"branch"`
	SHA            string   `json:"sha"`
	TestSHA        string   `json:"test_sha"`
	ReviewSHA      string   `json:"review_sha"`
	Author         string   `json:"author"`
	Reviewer       string   `json:"reviewer"`
	RequiredChecks []string `json:"required_checks,omitempty"`
	ExpectedMerge  string   `json:"expected_merge,omitempty"`
}
