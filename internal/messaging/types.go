// Package messaging connects CatDori to Discord, Telegram and Slack over
// outbound-only connections. Service IDs are strings, including numeric IDs.
package messaging

import "context"

// Config belongs in a private file. A nil bot disables that service.
type Config struct {
	Discord  *Bot   `json:"discord,omitempty"`
	Telegram *Bot   `json:"telegram,omitempty"`
	Slack    *Bot   `json:"slack,omitempty"`
	Language string `json:"language,omitempty"` // en (default) or ko
}

type Bot struct {
	Token    string  `json:"token"`               // bot token
	AppToken string  `json:"app_token,omitempty"` // Slack Socket Mode
	Routes   []Route `json:"routes"`
}

// Route limits every command, interactive operation and reply to one project.
// The operator must limit membership of the destination channels too.
type Route struct {
	ForumTags []string          `json:"forum_tags,omitempty"` // Discord forum tags for newly opened tasks
	ProjectID string            `json:"project_id"`
	Main      string            `json:"main"`             // chat or channel ID
	Work      string            `json:"work,omitempty"`   // optional channel for tasks
	Ops       string            `json:"ops,omitempty"`    // optional status channel
	Alerts    string            `json:"alerts,omitempty"` // optional alert channel
	Users     map[string]string `json:"users"`            // provider user ID -> viewer, operator, admin
	Topics    bool              `json:"topics,omitempty"` // create Telegram forum topics for tasks
}

// Request has passed transport and role checks. The hub must additionally
// verify ownership of every task, session and approval against ProjectID.
type Request struct {
	Key                              string // stable idempotency key for an inbound command
	Service, UserID, Role, ProjectID string
	Conversation                     string // stable per project, provider, user and discussion
	Action                           string // chat, create, status, pause, resume, cancel, retry, model, approve, reject, answer, artifact
	TaskID                           string // task actions and task-thread followups
	ApprovalID                       string // approve, reject, answer
	Text                             string // chat/create prompt, answer text or model selector (optional thinking after space)
}

// Handler runs outside SQL transactions. Reply.Text holds the user-facing
// response, including safe validation errors. Other errors are kept private.
type Handler func(context.Context, Request) (Reply, error)

type Reply struct {
	TaskID string // bind chat/create results to this task for later updates
	Text   string
	File   *File // only in response to a user-requested artifact
}

// File contains a generated result, never a path provided by a user.
type File struct {
	Name string
	Data []byte
}

// Notice reports one durable state change. Key should identify the event,
// so a replay can be recognized even after a restart.
type Notice struct {
	ChatOrigin        bool // never broadcast a chat task without its saved source
	Incomplete        bool // shortened or withheld dialog, no approval in chat
	Key               string
	ProjectID, TaskID string
	Kind              string // progress, result, alert, ops, approval, question
	Text              string
	ApprovalID        string   // for approval cards
	Options           []string // optional answer choices, otherwise approve/reject
}
