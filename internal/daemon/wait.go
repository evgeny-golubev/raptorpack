package daemon

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// wait keeps nothing that outlives it, so after a restart of the daemon the same call
// goes on with it.
func (t *talk) wait(ctx context.Context, who talker, p wire.TalkWait) (any, error) {
	if (len(p.Requests) > 0) == (p.Thread != 0) || p.Seconds < 0 {
		return nil, errBadTalk
	}
	ids := p.Requests
	if p.Thread != 0 {
		var err error
		if ids, err = t.askedIn(ctx, who, p.Thread); err != nil {
			return nil, err
		}
	}
	var timer <-chan time.Time
	if p.Seconds > 0 {
		timer = time.After(time.Duration(min(p.Seconds, 1_000_000)) * time.Second) // requests expire long before
	}
	timeUp := false
	var atStart map[int64]bool // those that were open
	for {
		changed := t.next()
		requests, err := t.threads.Requests(ctx, who.Caller, ids...)
		if err != nil {
			return nil, err
		}
		blocked, err := t.blocked(ctx, requests)
		if err != nil {
			return nil, err
		}
		if atStart == nil {
			atStart = map[int64]bool{}
			for _, r := range requests {
				atStart[r.ID] = r.State.Open()
				if r.State.Open() && r.Member == who.Member {
					return nil, fmt.Errorf("request %d is for you, so answer it instead of waiting for it", r.ID)
				}
			}
		}
		ended := waitEnd(requests, blocked, atStart)
		if ended == "" && timeUp {
			ended = wire.TalkTimeUp
		}
		if ended != "" {
			return t.waited(ctx, who, ended, requests, blocked, p.JSON)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		case <-time.After(t.waitLook):
		case <-timer:
			timeUp = true
		}
	}
}

// askedIn are the requests that a wait for a thread is about, see wire.TalkWait.
func (t *talk) askedIn(ctx context.Context, who talker, thread int64) ([]int64, error) {
	requests, err := t.threads.RequestsIn(ctx, who.Caller, thread)
	if err != nil {
		return nil, err
	}
	requests = slices.DeleteFunc(requests, func(r threads.Request) bool {
		return who.Member != 0 && r.Member == who.Member
	})
	var last, own int64 // posts that ask
	for _, r := range requests {
		last = max(last, r.Post)
		if r.From.Author == who.Author && r.From.Member == who.Member {
			own = max(own, r.Post)
		}
	}
	if own != 0 {
		last = own
	}
	var ids []int64
	for _, r := range requests {
		if r.Post == last || r.State.Open() {
			ids = append(ids, r.ID)
		}
	}
	if ids == nil {
		return nil, fmt.Errorf("nobody else was asked in thread t%d, so there is nothing to wait for", thread)
	}
	return ids, nil
}

// blocked are the agents asked in requests that wait for the user, by their member ID.
// Some tell that only in their own files.
func (t *talk) blocked(ctx context.Context, requests []threads.Request) (map[int64]bool, error) {
	found, now := map[int64]bool{}, t.model.status()
	if !now.Rex.Connected {
		return found, nil
	}
	var asked []wire.AgentPane
	var members []int64
	for _, a := range now.Agents {
		m, err := t.threads.MemberIn(ctx, a.BlockID)
		if err != nil {
			return nil, err
		}
		switch {
		case !slices.ContainsFunc(requests, func(r threads.Request) bool { return r.Member == m.ID && r.State.Open() }):
		case a.State == rex.PaneBlocked:
			found[m.ID] = true
		default:
			a.State = rex.PaneUnknown // so that the files are read, also when Rex says idle
			asked, members = append(asked, a), append(members, m.ID)
		}
	}
	for i, a := range t.files.withStates(ctx, asked) {
		if a.State == rex.PaneBlocked {
			found[members[i]] = true
		}
	}
	return found, nil
}

// waitEnd is empty while the wait goes on. One that ended without an answer stops it
// only when that happened during the wait, or an old one would end each wait for its
// thread.
func waitEnd(requests []threads.Request, blocked, atStart map[int64]bool) string {
	waiting, answered := false, true
	for _, r := range requests {
		switch {
		case r.State == threads.Answered:
		case !r.State.Open():
			if answered = false; atStart[r.ID] {
				return wire.TalkStopped
			}
		case r.State == threads.Held || r.Closed || blocked[r.Member]:
			return wire.TalkStopped
		default:
			waiting = true
		}
	}
	switch {
	case waiting:
		return ""
	case answered:
		return wire.TalkAnswered
	}
	return wire.TalkStopped
}

// waited has all that was written about the requests, but not the questions.
func (t *talk) waited(
	ctx context.Context, who talker, ended string, requests []threads.Request, blocked map[int64]bool, asJSON bool,
) (any, error) {
	result := wire.TalkWaited{Ended: ended}
	var ids, inThreads []int64
	for _, r := range requests {
		result.Requests = append(result.Requests, wireRequest(r, blocked[r.Member]))
		ids = append(ids, r.ID)
		if !slices.Contains(inThreads, r.Thread) {
			inThreads = append(inThreads, r.Thread)
		}
	}
	var found []threads.Thread
	for _, id := range inThreads {
		thread, err := t.threads.Read(ctx, who.Caller, id, 0)
		if err != nil {
			return nil, err
		}
		thread.Posts = slices.DeleteFunc(thread.Posts, func(p threads.Post) bool { return !slices.Contains(ids, p.Request) })
		found = append(found, thread)
	}
	var err error
	if result.TalkPosts, err = t.posts(found, asJSON); errors.Is(err, errTalkTooLong) {
		result.Text, err = "The answers are too long for one message, so read each request by its number.\n", nil
	}
	return result, err
}
