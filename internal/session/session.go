package session

import (
	"fmt"
	"slices"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/transcript"
	"github.com/evgeny-golubev/raptorpack/internal/ui"
)

// Rows is the whole tab in cols columns, at now and in its time zone.
func Rows(s *Snapshot, cols int, now time.Time, pane Pane) []ui.Row {
	v := view{Pane: pane, cols: cols, now: now}
	if s.Agent == "" && len(s.Members) == 0 {
		return []ui.Row{dim("No " + agentName(s) + " session found for this pane.").Clip(cols)}
	}

	var out []ui.Row
	for _, row := range header(s, v) {
		out = append(out, row.Clip(cols))
	}
	add := func(rows []ui.Row) {
		if len(rows) > 0 {
			out = slices.Concat(out, []ui.Row{nil}, rows)
		}
	}
	add(membersBox(s, v))
	add(chatBox(s, v))
	if s.Reading != nil {
		add([]ui.Row{dim(fmt.Sprintf("Reading %s's session… %d%%", agentName(s), *s.Reading)).Clip(cols)})
		return out
	}
	add(mainBox(s, v))
	add(advisorBox(s, v))
	add(gateBox(s, v))
	add(planBox(s, v))
	add(agentsBox(s, v))
	add(processesBox(s, v))
	add(openBox(s, v))
	add(receiptBox(s, v))
	v.above = len(out)
	add(logBox(s, v))
	return out
}

// turnFrame is the time between two pictures of a running turn.
const turnFrame = 50 * time.Millisecond

// NextRedraw is how long what Rows drew at now stays right, always more than 0.
// The ages in ADVISOR only follow by the minute, or a tab where nothing runs
// would be drawn every second.
func NextRedraw(s *Snapshot, now time.Time) time.Duration {
	untilSecond := time.Second - time.Duration(now.Nanosecond())
	wait := time.Duration(59-now.Second())*time.Second + untilSecond
	if s.Reading != nil {
		return wait
	}
	if s.Turn.running() {
		return turnFrame
	}
	if len(s.Processes) > 0 || slices.ContainsFunc(s.Agents, func(a *transcript.Agent) bool { return AgentRunning(a, now) }) ||
		slices.ContainsFunc(s.Runs, func(r Run) bool { return r.External && r.Running() }) {
		return untilSecond
	}
	for _, limit := range s.Limits {
		if left := limit.ResetsAt - now.Unix(); left > 0 {
			wait = min(wait, time.Duration((left-1)%60)*time.Second+untilSecond)
		}
	}
	return wait
}
