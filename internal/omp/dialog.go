package omp

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	rpc "github.com/can1357/oh-my-pi/sdk/go/omp-rpc"
	"github.com/happyaspic-byte/CatDori/internal/redact"
	"golang.org/x/net/html"
)

type dialog struct {
	method  string
	name    string
	options []string
}

func (t *turn) observedUsage(o observation) error {
	var entry struct {
		ID    string
		Model string
		Usage rpc.Usage
	}
	if err := json.Unmarshal(o.Value, &entry); err != nil || entry.Model == "" || entry.ID == "" {
		return errors.New("invalid usage from OMP observer")
	}
	return t.addJournalCharge(entry.ID, ModelUsage{Model: entry.Model, Usage: usage(entry.Usage)})
}

// Only a scoped observer notification can block a turn here. Handle it
// identically in the live stream and in the final frames during shutdown.
func (t *turn) costNotice(o observation) string {
	if string(o.Value) == "true" {
		switch o.Key {
		case "cost_refused":
			t.costRefused = true
			return "OMP cost limit reached during delegation"
		case CostUnconfirmedCode:
			t.costUnconfirmed = true
			return "OMP task label cost unconfirmed"
		}
	}
	return ""
}

func (t *turn) dialog(msg rpc.ExtensionUiRequestVariant) error {
	event := Event{Kind: "question"}
	var d dialog
	switch v := msg.(type) {
	case rpc.NotifyUiRequest:
		observation := t.observe(v.Message)
		if text := t.costNotice(observation); text != "" {
			return t.emit(Event{Kind: "error", Text: text})
		}
		if observation.Key == "usage" {
			return t.observedUsage(observation)
		}
		if (observation.Key == "super" || observation.Key == "superstack") && string(observation.Value) == "true" {
			return t.proof(observation.Key)
		}
		if value(v.NotifyType) == "error" {
			return t.emit(Event{Kind: "error", Text: redact.Text(v.Message)})
		}
		return nil
	case rpc.CancelUiRequest:
		if _, pending := t.dialogs[v.TargetID]; !pending {
			return nil
		}
		delete(t.dialogs, v.TargetID)
		return t.emit(Event{Kind: "dialog_closed", ID: v.TargetID})
	case rpc.SelectUiRequest:
		if value(v.SelectionMarker) == rpc.SelectUiRequestSelectionMarkerCheckbox {
			return t.decline(v.ID, "unsupported multi-answer dialog")
		}
		event.ID, event.Text = v.ID, v.Title
		if value(v.Approval) {
			if !slices.Contains(v.Options, "Approve Once") && !slices.Contains(v.Options, "Approve") {
				return t.decline(v.ID, "no single-call approval option")
			}
			d.method, event.Kind = "approval", "approval"
			d.options = v.Options
		} else {
			d.method = "select"
			event.Options = v.Options
		}
	case rpc.ConfirmUiRequest:
		d.method, event.Kind = "confirm", "approval"
		event.ID, event.Text = v.ID, v.Title+"\n"+v.Message
	case rpc.InputUiRequest:
		if value(v.Secret) {
			return t.decline(v.ID, "secret input is disabled")
		}
		d.method = "input"
		event.ID, event.Text = v.ID, v.Title
	case rpc.EditorUiRequest:
		d.method = "input"
		event.ID, event.Text = v.ID, v.Title
	case rpc.FormUiRequest:
		var ok bool
		d, event.Text, ok = simpleForm(v.HTML)
		if !ok {
			return t.decline(v.ID, "unsupported OMP form")
		}
		event.ID, event.Options = v.ID, d.options
	case rpc.AskUiRequest:
		if len(v.Questions) != 1 || v.Questions[0].Multi {
			return t.decline(v.ID, "unsupported multi-answer dialog")
		}
		question := v.Questions[0]
		d.method, d.name = "ask", question.ID
		event.ID, event.Text = v.ID, question.Question
		for _, item := range question.Options {
			event.Options = append(event.Options, item.Label)
		}
	default:
		return nil
	}
	if t.inbox == nil {
		return t.decline(event.ID, "no OMP dialog inbox")
	}
	if event.ID == "" || len(t.dialogs) >= 128 {
		return errors.New("invalid or excessive OMP dialog requests")
	}
	if _, pending := t.dialogs[event.ID]; pending {
		return errors.New("duplicate OMP dialog")
	}
	if len(event.Text) > 64<<10 || len(event.Options) > 100 {
		return t.decline(event.ID, "oversized OMP dialog")
	}
	event.Text = redact.Text(event.Text)
	for _, label := range event.Options {
		if len(label) > 4096 || label != redact.Text(label) {
			return t.decline(event.ID, "unsupported OMP option")
		}
	}
	if d.method != "approval" {
		d.options = slices.Clone(event.Options)
	}
	t.dialogs[event.ID] = d
	return t.emit(event)
}

func (t *turn) decline(id, reason string) error {
	if err := t.Send(rpc.CancelUiResponse{ID: id}); err != nil {
		return err
	}
	return t.emit(Event{Kind: "notice", Text: "Dialog canceled: " + reason})
}

func (t *turn) respond(c Control) error {
	d, pending := t.dialogs[c.ID]
	if !pending {
		return t.emit(Event{Kind: "notice", Text: "Stale OMP dialog response ignored"})
	}
	delete(t.dialogs, c.ID)
	return t.Send(d.reply(c))
}

func (d dialog) reply(c Control) rpc.RpcInboundVariant {
	cancel := rpc.CancelUiResponse{ID: c.ID}
	if d.method == "confirm" {
		return rpc.ConfirmUiResponse{ID: c.ID, Confirmed: c.Approved}
	}
	if !c.Approved || len(c.Text) > 64<<10 {
		return cancel
	}
	switch d.method {
	case "approval":
		// Other choices include grants lasting for an entire session,
		// directory or longer. Never select by position or trust user text.
		for _, label := range []string{"Approve Once", "Approve"} {
			if slices.Contains(d.options, label) {
				return rpc.ValueUiResponse{ID: c.ID, Value: label}
			}
		}
	case "select":
		if slices.Contains(d.options, c.Text) {
			return rpc.ValueUiResponse{ID: c.ID, Value: c.Text}
		}
	case "input":
		return rpc.ValueUiResponse{ID: c.ID, Value: c.Text}
	case "ask":
		a := rpc.AskAnswer{ID: d.name, SelectedOptions: []string{}}
		if slices.Contains(d.options, c.Text) {
			a.SelectedOptions = append(a.SelectedOptions, c.Text)
		} else if strings.TrimSpace(c.Text) != "" {
			a.CustomInput = &c.Text
		} else {
			return cancel
		}
		return rpc.AnswersUiResponse{ID: c.ID, Answers: []rpc.AskAnswer{a}}
	case "form":
		if strings.TrimSpace(c.Text) == "" || len(d.options) > 0 && !slices.Contains(d.options, c.Text) {
			return cancel
		}
		encoded, _ := json.Marshal(c.Text)
		return rpc.DataUiResponse{ID: c.ID, Data: map[string]json.RawMessage{d.name: encoded}}
	}
	return cancel
}

// OMP's ask tool sends HTML via rpc-ui. Offer the intersection of supported
// web and messenger dialogs, a single unconstrained text field, radio group,
// or single select. Do not render HTML, follow URLs or accept hidden fields.
func simpleForm(source string) (dialog, string, bool) {
	var invalid dialog
	if len(source) > 64<<10 {
		return invalid, "", false
	}
	root, err := html.Parse(strings.NewReader(source))
	if err != nil {
		return invalid, "", false
	}
	var d dialog
	var words []string
	var control string
	for node := range root.Descendants() {
		if node.Type == html.TextNode {
			words = append(words, strings.Fields(node.Data)...)
			continue
		}
		if node.Type != html.ElementNode {
			continue
		}
		tag := node.Data
		for _, a := range node.Attr {
			if a.Key == "hidden" || a.Key == "disabled" || a.Key == "style" {
				return invalid, "", false
			}
		}
		switch tag {
		case "input", "textarea", "select", "option":
		case "script", "style", "iframe", "object", "booldeck":
			return invalid, "", false
		default:
			continue
		}
		var name, val, kind string
		var hasValue bool
		for _, a := range node.Attr {
			switch a.Key {
			case "name":
				name = a.Val
			case "value":
				val = a.Val
				hasValue = true
			case "type":
				kind = strings.ToLower(a.Val)
			case "readonly", "multiple", "minlength", "maxlength", "pattern":
				return invalid, "", false
			}
		}
		if tag == "option" {
			if control != "select" {
				return invalid, "", false
			}
			if !hasValue && node.FirstChild != nil && node.FirstChild.Type == html.TextNode {
				val = strings.TrimSpace(node.FirstChild.Data)
			}
		} else {
			if tag == "input" {
				switch kind {
				case "", "text":
				case "radio":
					tag = "radio"
				case "submit", "button":
					continue
				default:
					return invalid, "", false
				}
			}
			if name == "" || control != "" && (name != d.name || control != "radio" || tag != "radio") {
				return invalid, "", false
			}
			d.method, d.name, control = "form", name, tag
		}
		if tag == "radio" || tag == "option" {
			if val == "" || slices.Contains(d.options, val) || len(d.options) >= 100 {
				return invalid, "", false
			}
			d.options = append(d.options, val)
		}
	}
	if control == "" || control == "select" && len(d.options) == 0 {
		return invalid, "", false
	}
	question := strings.Join(words, " ")
	if question == "" {
		question = d.name
	}
	return d, question, true
}
