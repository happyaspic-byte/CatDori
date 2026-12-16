package omp

import (
	"slices"
	"strings"
	"testing"

	rpc "github.com/can1357/oh-my-pi/sdk/go/omp-rpc"
)

func TestApprovalIsSingleUse(t *testing.T) {
	tr, events := collectingTurn()
	sel := rpc.SelectUiRequest{
		ID: "a", Title: "Allow tool? token=private", Approval: rpc.Ptr(true),
		Options: []string{"Approve File", "Always Approve File", "Approve Once", "Deny"},
	}
	if err := tr.dialog(sel); err != nil {
		t.Fatal(err)
	}
	e := (*events)[0]
	if e.Kind != "approval" || len(e.Options) > 0 || strings.Contains(e.Text, "private") {
		t.Fatalf("bad projection %#v", e)
	}
	if err := tr.dialog(sel); err == nil {
		t.Fatal("accepted duplicate approval")
	}
	d := tr.dialogs["a"]
	approve := Control{ID: e.ID, Approved: true, Text: "Always Approve File"}
	if d.reply(approve) != (rpc.ValueUiResponse{ID: "a", Value: "Approve Once"}) {
		t.Fatal("chose a persistent grant")
	}
	if d.reply(Control{ID: "a", Text: "Approve"}) != (rpc.CancelUiResponse{ID: "a"}) {
		t.Fatal("free text approved a call")
	}
	d.options = []string{"Always Approve"}
	if d.reply(approve) != (rpc.CancelUiResponse{ID: "a"}) {
		t.Fatal("unknown grant persisted")
	}
	if err := tr.dialog(rpc.CancelUiRequest{TargetID: "a"}); err != nil || len(tr.dialogs) != 0 || (*events)[1].Kind != "dialog_closed" {
		t.Fatal("missing dialog closure")
	}
	if err := tr.respond(approve); err != nil || (*events)[2].Kind != "notice" {
		t.Fatal("accepted stale approval")
	}
}

func TestSimpleForm(t *testing.T) {
	for _, v := range []struct {
		source, name, question string
		options                []string
	}{
		{`<form><label>Color &amp; shade <input name="c" required></label></form>`, "c", "Color & shade", nil},
		{`<textarea name="message"></textarea>`, "message", "message", nil},
		{`<select name="lang"><option value="en">English</option><option>한국어</option></select>`, "lang", "English 한국어", []string{"en", "한국어"}},
		{`<input type="radio" name="opt" value="a">A <input type="radio" name="opt" value="b">B`, "opt", "A B", []string{"a", "b"}},
	} {
		d, q, ok := simpleForm(v.source)
		if !ok || d.name != v.name || q != v.question || !slices.Equal(d.options, v.options) {
			t.Fatalf("input %q -> %+v %q", v.source, d, q)
		}
		answer := "text"
		if len(v.options) > 0 {
			if _, ok := d.reply(Control{Approved: true, Text: answer}).(rpc.CancelUiResponse); !ok {
				t.Fatal("accepted unknown option")
			}
			answer = v.options[0]
		}
		out, ok := d.reply(Control{Approved: true, Text: answer}).(rpc.DataUiResponse)
		if !ok || string(out.Data[d.name]) != "\""+answer+"\"" {
			t.Fatal("invalid form reply")
		}
	}
	for _, invalid := range []string{
		`<input name="a" type="password">`,
		`<input name="a" type="hidden">`,
		`<input name="a"><script>example</script>`,
		`<input name="a"><input name="b">`,
		`<input type="checkbox" name="error">`,
		`<input name="a" pattern="a*">`,
		`<select name="a" multiple><option>1</option></select>`,
		`<select name="a"><option value="">choose</option></select>`,
		`<fieldset disabled><input name="a"></fieldset>`,
		`<p style="display:none"><input name="a"></p>`,
		strings.Repeat(" ", 1<<17),
	} {
		if _, _, ok := simpleForm(invalid); ok {
			t.Fatal("accepted unsupported form")
		}
	}
}

func TestAnswerTypes(t *testing.T) {
	c := Control{ID: "id", Approved: true, Text: "other"}
	d := dialog{method: "select", options: []string{"one", "two"}}
	if _, ok := d.reply(c).(rpc.CancelUiResponse); !ok {
		t.Fatal("accepted unknown select")
	}
	d.method = "ask"
	d.name = "pick"
	if answer := d.reply(c).(rpc.AnswersUiResponse).Answers[0]; value(answer.CustomInput) != "other" || len(answer.SelectedOptions) != 0 {
		t.Fatal("expected custom answer")
	}
	c.Text = "two"
	if answer := d.reply(c).(rpc.AnswersUiResponse).Answers[0]; answer.CustomInput != nil || !slices.Equal(answer.SelectedOptions, []string{"two"}) {
		t.Fatal("expected selected answer")
	}
	d.method = "confirm"
	if d.reply(Control{ID: "id", Text: "yes"}) != (rpc.ConfirmUiResponse{ID: "id", Confirmed: false}) {
		t.Fatal("confirmation failed open")
	}
}
