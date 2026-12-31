package daemon

import (
	"cmp"
	"context"
	"errors"

	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

const questionFormFlavor = "dev.raptorpack.question" // the Lua block type of the RaptorPack plugin

// questionFormLabel tells the floats of two questions apart, also after a restart of the
// daemon. It has none of the question's text, which is private, since ui.json keeps labels.
func questionFormLabel(id string) string { return questionFormPrefix + id[:min(len(id), 8)] }

const questionFormPrefix = "Question "

// handleAsk adds the method that opens the float in which the user answers a question.
func (q *questions) handleAsk(s *server, h *hubs, asAgent func(context.Context, talker) (string, error)) {
	h.talk.serve(s, map[string]talkMethod{
		wire.MethodQuestionAsk: taking(func(ctx context.Context, who talker, p wire.QuestionAsk) (any, error) {
			if by, err := asAgent(ctx, who); err != nil {
				return nil, err
			} else if by != "" {
				return nil, errors.New("only the user may answer this question, so nothing was opened")
			}
			shown, err := q.show(p.ID)
			if err != nil {
				return nil, err
			}
			if shown.State != wire.QuestionOpen {
				return nil, errors.New("this question is over, so there is nothing to answer")
			}
			q.opened(p.ID)
			return nil, h.openForm(ctx, routineForm{
				flavor: questionFormFlavor, name: p.ID, focus: true, place: inTabOf(cmp.Or(p.Block, who.pane)),
			})
		}),
	})
}
