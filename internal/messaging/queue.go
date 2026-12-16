package messaging

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	maxPayload = 256 << 10
	maxFile    = 4 << 20
	maxTries   = 6
)

var errQueueFull = errors.New("messaging: delivery queue full")

// The inbox and outbox journal provider IDs, not API requests. Terminal records
// retain only deduplication metadata, never a credential, prompt or file.
const schema = `
CREATE TABLE IF NOT EXISTS msg_rx (
 key TEXT PRIMARY KEY, service TEXT NOT NULL, scope TEXT NOT NULL, actor TEXT NOT NULL,
 arrived INTEGER NOT NULL, state TEXT NOT NULL DEFAULT 'pending', body BLOB
);
CREATE INDEX IF NOT EXISTS msg_rx_ready ON msg_rx(service,state);
CREATE INDEX IF NOT EXISTS msg_rx_rate ON msg_rx(service,actor,arrived);
CREATE TABLE IF NOT EXISTS msg_tx (
 key TEXT PRIMARY KEY, service TEXT NOT NULL, scope TEXT NOT NULL, arrived INTEGER NOT NULL,
 state TEXT NOT NULL DEFAULT 'pending', body BLOB, file BLOB, tries INTEGER NOT NULL DEFAULT 0,
 next_ms INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS msg_tx_ready ON msg_tx(service,state);
CREATE TABLE IF NOT EXISTS msg_links (
 scope TEXT NOT NULL, service TEXT NOT NULL, project TEXT NOT NULL, task TEXT NOT NULL,
 room TEXT NOT NULL, thread TEXT NOT NULL, isolated INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(project,task)
);
CREATE UNIQUE INDEX IF NOT EXISTS msg_thread ON msg_links(service,room,thread) WHERE isolated=1;
CREATE TABLE IF NOT EXISTS msg_choices (
 id TEXT PRIMARY KEY, scope TEXT NOT NULL, room TEXT NOT NULL, thread TEXT NOT NULL,
 expires INTEGER NOT NULL, value BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS msg_cursor (
 scope TEXT PRIMARY KEY, seq INTEGER NOT NULL, changed INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS msg_cooldown (
 account TEXT PRIMARY KEY, until_ms INTEGER NOT NULL
);
`

func (b *Bridge) initialize() error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, schema); err != nil {
		return err
	}
	// A crash could have happened after a remote write or a task command.
	// Conservatively keep its receipt and never replay it automatically.
	interrupted := false
	for _, q := range []string{
		"UPDATE msg_tx SET state='unknown', body=NULL, file=NULL WHERE state='active'",
		"UPDATE msg_rx SET state='unknown', body=NULL WHERE state='active'",
	} {
		r, err := tx.ExecContext(ctx, q)
		if err != nil {
			return err
		}
		if n, err := r.RowsAffected(); err != nil {
			return err
		} else if n > 0 {
			interrupted = true
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if interrupted {
		b.log("messaging: interrupted commands or deliveries have unknown outcomes. Check task status before resubmitting.")
	}
	return b.prune(ctx)
}

func (b *Bridge) prune(ctx context.Context) error {
	now := time.Now()
	for _, q := range []string{
		"DELETE FROM msg_rx WHERE state!='active' AND arrived<?",
		"DELETE FROM msg_tx WHERE state!='active' AND arrived<?",
		"DELETE FROM msg_cursor WHERE changed<?",
	} {
		if _, err := b.db.ExecContext(ctx, q, now.Add(-7*24*time.Hour).UnixMilli()); err != nil {
			return err
		}
	}
	if _, err := b.db.ExecContext(ctx, "DELETE FROM msg_cooldown WHERE until_ms<=?", now.UnixMilli()); err != nil {
		return err
	}
	_, err := b.db.ExecContext(ctx, "DELETE FROM msg_choices WHERE expires<=?", now.UnixMilli())
	return err
}

type outgoing struct {
	Notice
	destination
	Open     bool
	FileName string
}

type executor interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func (c *client) enqueue(ctx context.Context, exec executor, scope, key string, body, file []byte) error {
	if len(body) > maxPayload || len(file) > maxFile {
		return errors.New("messaging: delivery exceeds limit")
	}
	// A command can enqueue both a thread and a receipt. Reserve those
	// slots before accepting more out-of-band project notices.
	limit := 2046
	if _, reply := exec.(*sql.Tx); reply {
		limit = 2048
	}
	r, err := exec.ExecContext(ctx, `INSERT INTO msg_tx(key, service, scope, arrived, body, file)
		SELECT ?,?,?,?,?,? WHERE (SELECT count(*) FROM msg_tx
		WHERE service=? AND state IN ('pending','active'))<?
		AND (?=0 OR (SELECT coalesce(sum(length(file)),0) FROM msg_tx
		WHERE service=? AND state IN ('pending','active'))+?<=33554432)
		ON CONFLICT(key) DO NOTHING`, key, c.service, scope, time.Now().UnixMilli(), body, file, c.service, limit, len(file), c.service, len(file))
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		// Conflict is success. For a full queue the caller must know the
		// event wasn't accepted. This query works inside the reply tx too.
		var exists int
		err := exec.QueryRowContext(ctx, "SELECT count(*) FROM msg_tx WHERE key=?", key).Scan(&exists)
		if err != nil {
			return err
		}
		if exists == 0 {
			return errQueueFull
		}
	}
	return nil
}

func (c *client) drain(ctx context.Context, inbound bool) {
	wake := c.out
	if inbound {
		wake = c.in
	}
	for ctx.Err() == nil {
		var delay time.Duration
		var err error
		if inbound {
			delay, err = c.command(ctx)
		} else {
			delay, err = c.transmit(ctx)
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			c.log(c.service + " local queue failed. Check database health and delivery state.")
			if !wait(ctx, 5*time.Second) {
				return
			}
		} else if delay < 0 {
			// A wake-up is coalesced across a batch. Also rescan in case a
			// transaction committed as a caller was canceled.
			select {
			case <-wake:
			case <-ctx.Done():
				return
			case <-time.After(30 * time.Second):
			}
		} else if delay > 0 && !wait(ctx, delay) {
			return
		}
	}
}

func (c *client) command(ctx context.Context) (time.Duration, error) {
	c.dispatch.RLock()
	defer c.dispatch.RUnlock()
	var key, scope string
	var arrived int64
	var raw []byte
	err := c.db.QueryRowContext(ctx, `UPDATE msg_rx SET state='active'
		WHERE rowid=(SELECT rowid FROM msg_rx WHERE service=? AND state='pending' ORDER BY rowid LIMIT 1)
		AND (SELECT count(*) FROM msg_tx WHERE service=? AND state IN ('active','pending'))<=2046
		RETURNING key,scope,arrived,body`, c.service, c.service).Scan(&key, &scope, &arrived, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return -1, nil
	}
	if err != nil {
		return 0, err
	}
	s, ok := c.scopes[scope]
	var p incoming
	if !ok || json.Unmarshal(raw, &p) != nil || p.ProjectID != s.ProjectID || p.Service != c.service ||
		!permitted(s.Users[p.UserID], p.Action) || time.Since(time.UnixMilli(arrived)) > 24*time.Hour {
		_, err := c.db.ExecContext(ctx, "UPDATE msg_rx SET state='dropped',body=NULL WHERE key=?", key)
		return 0, err
	}
	reply, handlerErr := c.handle(ctx, s, p, arrived)
	if handlerErr != nil {
		c.log(c.service + " command failed. Check task status before retrying.")
		reply = Reply{Text: c.local("Command failed. Check task status before retrying.", "명령을 처리하지 못했습니다. 재시도 전에 작업 상태를 확인하세요.")}
	}
	err = c.finish(ctx, s, p, reply)
	if err == nil {
		signal(c.out)
	}
	return 0, err
}

// Commit the originating room, response and inbox receipt together. Subsequent
// notifications look up this binding at delivery time, never from model text.
func (c *client) finish(ctx context.Context, s scope, p incoming, reply Reply) error {
	result := outgoing{Notice: Notice{Kind: "reply", TaskID: reply.TaskID, Text: c.clean(reply.Text)}, destination: p.destination}
	var file []byte
	if reply.File != nil && p.Action == "artifact" {
		f := reply.File
		if len(f.Data) == 0 || len(f.Data) > maxFile {
			result.Text = c.local("Artifact empty or larger than 4 MiB.", "결과물이 비어 있거나 4 MiB를 초과합니다.")
		} else {
			file = c.fileData(f.Data)
			if len(file) == 0 || len(file) > maxFile {
				file = nil
				result.Text = c.local("File withheld. Review the result in CatDori.", "파일을 보류했습니다. CatDori에서 결과를 확인하세요.")
			} else {
				result.FileName = filename(c.clean(f.Name))
			}
		}
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if idChars.MatchString(reply.TaskID) && (p.Action == "create" || p.Action == "chat") {
		inserted, err := tx.ExecContext(ctx, `INSERT INTO msg_links(scope,service,project,task,room,thread)
			VALUES(?,?,?,?,?,?) ON CONFLICT(project,task) DO NOTHING`,
			s.key, c.service, s.ProjectID, reply.TaskID, p.Room, p.Thread)
		if err != nil {
			return err
		}
		n, err := inserted.RowsAffected()
		if err != nil {
			return err
		}
		if p.Action == "create" && n == 1 && (c.service == slack ||
			(c.service == discord && s.Work != "") || (c.service == telegram && s.Topics)) {
			line, _, _ := strings.Cut(p.Text, "\n")
			title := prefix(strings.Join(strings.Fields(line), " "), 62)
			open := outgoing{Open: true, Notice: Notice{TaskID: reply.TaskID, Text: title}}
			data, err := json.Marshal(open)
			if err != nil {
				return err
			}
			if err = c.enqueue(ctx, tx, s.key, digest("thread", p.Key), data, nil); err != nil {
				return err
			}
		}
	}
	if result.Text != "" || len(file) > 0 {
		enqueueReply := func() error {
			raw, err := json.Marshal(result)
			if err != nil {
				return err
			}
			return c.enqueue(ctx, tx, s.key, digest("receipt", p.Key), raw, file)
		}
		err = enqueueReply()
		if errors.Is(err, errQueueFull) && len(file) > 0 {
			// The text receipt fits in its reserved slot even if the file
			// budget is exhausted. Finish this command without a stuck claim.
			file, result.FileName = nil, ""
			result.Text = c.local("File queue full. Request the artifact later.", "파일 전송 대기열이 가득 찼습니다. 잠시 후 결과물을 다시 요청하세요.")
			err = enqueueReply()
		}
		if err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE msg_rx SET state='done',body=NULL WHERE key=?", p.Key); err != nil {
		return err
	}
	return tx.Commit()
}

func (c *client) transmit(ctx context.Context) (time.Duration, error) {
	var key, scope string
	var raw, file []byte
	var tries int
	var next int64
	// One sender per provider keeps order across retries and rate limits.
	account := digest(c.service, c.token)
	err := c.db.QueryRowContext(ctx, `SELECT key,scope,body,file,tries,
		max(next_ms,coalesce((SELECT until_ms FROM msg_cooldown WHERE account=?),0))
		FROM msg_tx WHERE service=? AND state='pending' ORDER BY rowid LIMIT 1`, account, c.service).Scan(&key, &scope, &raw, &file, &tries, &next)
	if errors.Is(err, sql.ErrNoRows) {
		return -1, nil
	}
	if err != nil {
		return 0, err
	}
	var m outgoing
	s, ok := c.scopes[scope]
	if !ok || json.Unmarshal(raw, &m) != nil {
		return 0, c.closeDelivery(ctx, key, "dropped")
	}
	if delay := time.Until(time.UnixMilli(next)); delay > 0 {
		return delay, nil
	}
	claim, err := c.db.ExecContext(ctx, `UPDATE msg_tx SET state='active',tries=tries+1
		WHERE key=? AND state='pending'`, key)
	if err != nil {
		return 0, err
	}
	if n, err := claim.RowsAffected(); err != nil || n == 0 {
		return 0, err
	}
	failure := c.deliver(ctx, s, key, m, file)
	if failure == suppressed {
		return 0, c.closeDelivery(ctx, key, "suppressed")
	}
	if failure != nil {
		c.deliveryError(failure.Error())
		if failure.after > 0 {
			// A provider's delay still applies to the next item when this
			// delivery has exhausted its retries, including across restarts.
			if _, err := c.db.ExecContext(ctx, `INSERT INTO msg_cooldown (account,until_ms)
				VALUES (?,?) ON CONFLICT(account) DO UPDATE SET until_ms=max(until_ms,excluded.until_ms)`,
				account, time.Now().Add(failure.after).UnixMilli()); err != nil {
				return 0, err
			}
		}
		if failure.retry && tries+1 < maxTries {
			delay := max(failure.after, backoff(tries))
			_, err = c.db.ExecContext(ctx, `UPDATE msg_tx SET state='pending',next_ms=? WHERE key=?`,
				time.Now().Add(delay).UnixMilli(), key)
			return delay, err
		}
		state := "failed"
		if failure.unknown {
			state = "unknown"
		}
		return 0, c.closeDelivery(ctx, key, state)
	}
	delay := time.Second
	if c.service == discord {
		delay = 250 * time.Millisecond
	}
	return delay, c.closeDelivery(ctx, key, "sent")
}

func (c *client) closeDelivery(ctx context.Context, key, state string) error {
	_, err := c.db.ExecContext(ctx, "UPDATE msg_tx SET state=?,body=NULL,file=NULL WHERE key=?", state, key)
	if err == nil {
		signal(c.in)
	}
	return err
}
