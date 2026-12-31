package daemon

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// questionForms are the options of the question floats that were opened.
func (d *routineTrial) questionForms() []map[string]string {
	d.t.Helper()
	var all []map[string]string
	for _, c := range d.rex.Calls("session.new_layer") {
		var p struct {
			Focus  bool
			Layout struct {
				Block struct {
					Flavor  string
					Options map[string]string
				}
			}
		}
		uiMust(d.t, json.Unmarshal(c.Payload, &p))
		if p.Layout.Block.Flavor != questionFormFlavor {
			continue
		}
		if !p.Focus {
			d.t.Error("the float doesn't take the focus")
		}
		all = append(all, p.Layout.Block.Options)
	}
	return all
}

func TestQuestionAsk(t *testing.T) {
	d := newRoutineTrial(t)
	q, _ := d.serves()
	const first, second = "AAAAAAAA1", "BBBBBBBB2"
	q.mu.Lock()
	for i, id := range []string{first, second, "answered", "over"} {
		state := []string{wire.QuestionOpen, wire.QuestionOpen, wire.QuestionAnswered, wire.QuestionOver}[i]
		q.held[claude(int64(i+1))] = &question{id: id, texts: plainColour, state: state}
	}
	q.mu.Unlock()
	ask := func(from talkPane, id, block string) error {
		return d.asks(from, wire.MethodQuestionAsk, wire.QuestionAsk{QuestionName: wire.QuestionName{ID: id}, Block: block}, nil)
	}

	wantRefused(t, "an agent", ask(d.claude, first, d.shell.block), wire.CodeFailed, "only the user")
	wantRefused(t, "from under an agent", ask(talkPane{"", 102}, first, d.shell.block), wire.CodeFailed, "only the user")
	wantRefused(t, "an answered one", ask(d.shell, "answered", ""), wire.CodeFailed, "is over")
	wantRefused(t, "one that is over", ask(d.shell, "over", ""), wire.CodeFailed, "is over")
	wantRefused(t, "an unknown one at the start", ask(d.shell, "none", ""), wire.CodeFailed, "try again")
	q.mu.Lock()
	q.began = time.Now().Add(-q.limit)
	q.mu.Unlock()
	wantRefused(t, "an unknown one", ask(d.shell, "none", ""), wire.CodeFailed, "is over")
	wantRefused(t, "no pane", ask(talkPane{}, first, "block:none"), wire.CodeFailed, "name one with --block")
	if got := d.questionForms(); len(got) != 0 {
		t.Fatalf("opened %q", got)
	}

	uiMust(t, ask(d.shell, first, d.shell.block))
	got := d.questionForms()
	if len(got) != 1 || got[0]["name"] != first || got[0]["session_id"] != d.work || got[0]["back"] == "" {
		t.Fatalf("opened %q", got)
	}
	uiMust(t, ask(d.shell, first, d.claude.block))
	if got := d.questionForms(); len(got) != 1 || len(d.rex.Calls("session.focus_block")) != 1 {
		t.Errorf("asked twice it opened %q, and doesn't go to the first", got)
	}
	uiMust(t, ask(d.shell, second, ""))
	if got := d.questionForms(); len(got) != 2 || got[1]["name"] != second {
		t.Errorf("for another question with the same text it opened %q", got)
	}

	d.h.closeForms()
	views, err := d.h.views()
	uiMust(t, err)
	if left := openForms(views); len(left) != 0 {
		t.Errorf("after an uninstall %v are open", left)
	}
	uiMust(t, ask(d.shell, first, ""))
	if got := d.questionForms(); len(got) != 3 {
		t.Errorf("after it was closed it opened %q", got)
	}
}
