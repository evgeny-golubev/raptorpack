package deliver

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/evgeny-golubev/raptorpack/internal/agent"
	"github.com/evgeny-golubev/raptorpack/internal/rex"
	"github.com/evgeny-golubev/raptorpack/internal/threads"
	"github.com/evgeny-golubev/raptorpack/internal/wire"
)

// Process is an agent's run in its pane.
type Process struct {
	Block string
	Agent agent.Identity
}

// Offer is a request that a hook may take.
type Offer struct {
	Request int64
	To      Process
	Text    string
}

// Inbox is where hooks take their texts.
type Inbox interface {
	// Offer replaces all requests that hooks may take. It gives those that a hook has
	// taken already, as saving that may have failed.
	Offer(offers []Offer) (taken []int64)
	// Withdraw keeps a request from the hooks until the next Offer. It's false when a
	// hook has it.
	Withdraw(request int64) bool
	// Session is the ID of the agent's session that its hooks have told, or empty.
	Session(of Process) string
}

// Parts is what a Delivery works with.
type Parts struct {
	Threads   *threads.Threads
	Inbox     Inbox
	Status    func() wire.Status
	Rex       func() rex.API // only used while Status is connected
	Adapters  map[agent.Kind]agent.Adapter
	Processes func(context.Context, int) (map[int]agent.Process, error)
	Next      func() <-chan struct{} // closed at the next change of a request or an agent
	Tell      func()                 // says that a request changed
	Delivered func(ctx context.Context, request int64) error
	// Typing has the panes, by block ID, where a text waits for its Enter or is just being
	// typed. Who finds a pane there leaves it alone and doesn't wait, or two texts would
	// become one message.
	Typing *sync.Map
	Now    func() time.Time
	Log    *slog.Logger
	Binary string // raptorpack's full path
}

// Delivery gets each pending request to its agent: through a hook where that route is
// on, else with `codex queue` or the doorbell. Only the goroutine of Run may use it.
type Delivery struct {
	Parts

	every    time.Duration // between two looks while a request waits
	patience time.Duration // for the hooks of an idle agent. Pi asks every 5 seconds
	settle   time.Duration // idle before a line is typed, as one that quits is idle for a moment too
	cooldown time.Duration // between two lines in a pane, as its state lags behind Enter
	pause    time.Duration // before Enter, which some agents drop right after a paste
	limit    time.Duration // of what is asked before a step, and of a step

	jobs   map[int64]*job   // by request, all that wait
	bells  map[string]*bell // by pane
	failed lastFailure

	cantTypeTold bool   // in the log, for the Rex Server of cantTypeIn
	cantTypeIn   string // an instance ID
}

// lastFailure keeps the same failure from being logged again and again.
type lastFailure string

func (l *lastFailure) isNew(err error) bool {
	before := *l
	if *l = ""; err != nil {
		*l = lastFailure(err.Error())
	}
	return *l != "" && *l != before
}

// EnterPause comes between a paste and its Enter, which some agents drop right after a paste.
const EnterPause = 500 * time.Millisecond

func New(parts Parts) *Delivery {
	return &Delivery{
		Parts: parts, every: 2 * time.Second, patience: 10 * time.Second, settle: time.Second,
		cooldown: 10 * time.Second, pause: EnterPause, limit: 5 * time.Second,
	}
}

// job is a waiting request, with what isn't in the database.
type job struct {
	threads.Waiting
	to        Process
	text      string // for a hook, the same each time
	counted   bool   // as a wake-up
	idleSince time.Time

	line        step // what to has got, also when that couldn't be saved
	lineTo      Process
	queueFailed bool // for lineTo
}

// Run delivers until ctx ends.
func (d *Delivery) Run(ctx context.Context) {
	for ctx.Err() == nil {
		next := d.Next()
		err := d.look(ctx)
		if d.failed.isNew(err) && ctx.Err() == nil {
			d.Log.Error("requests not delivered", "err", err)
		}
		var again <-chan time.Time
		if err != nil || len(d.jobs) > 0 {
			again = time.After(d.every)
		}
		select {
		case <-ctx.Done():
		case <-next:
		case <-again:
		}
	}
}

// look does all that can be done now.
func (d *Delivery) look(ctx context.Context) error {
	now := d.Now()
	// Waiting would let requests expire too, but doesn't say so.
	changed, err := d.Threads.Refresh(ctx, now)
	if changed {
		d.Tell()
	}
	if err != nil {
		return err
	}
	waiting, err := d.Threads.Waiting(ctx, now)
	if err != nil {
		return err
	}
	known := d.jobs
	d.jobs = map[int64]*job{}
	var jobs []*job
	for _, w := range waiting {
		j := known[w.ID]
		if j == nil {
			j = &job{}
		}
		j.update(w)
		d.jobs[w.ID] = j
		jobs = append(jobs, j)
	}
	if err := d.offer(ctx, jobs); err != nil {
		return err
	}
	d.ringAll(ctx, jobs)
	return nil
}

func (j *job) update(w threads.Waiting) {
	j.Waiting = w
	j.to = Process{w.To.Block, agent.Identity{Kind: agent.Kind(w.To.Agent), PID: w.To.PID, Started: w.To.Started}}
	if j.lineTo != j.to {
		j.line, j.lineTo, j.queueFailed, j.idleSince = nothing, j.to, false, time.Time{}
	}
	if j.line == nothing && w.Pasted != 0 {
		j.line = pasted
	}
}

// offer gives the hooks what they may take.
func (d *Delivery) offer(ctx context.Context, jobs []*job) error {
	var offers []Offer
	for _, j := range jobs {
		if j.State != threads.Pending || j.line != nothing || j.to.Agent.Started == 0 || !hasHooks(j.to.Agent.Kind) {
			continue
		}
		counted, err := d.count(ctx, j)
		if err != nil {
			return err
		}
		if !counted {
			continue
		}
		if j.text == "" {
			j.text = Request(j.Request, j.Text, d.Binary)
		}
		offers = append(offers, Offer{j.ID, j.to, j.text})
	}
	for _, request := range d.Inbox.Offer(offers) {
		if err := d.Delivered(ctx, request); err != nil {
			return err
		}
	}
	return nil
}

// count is false when the agent had all its wake-ups for now. A request counts once,
// also when its hook doesn't take it and the doorbell rings.
func (d *Delivery) count(ctx context.Context, j *job) (bool, error) {
	if j.counted {
		return true, nil
	}
	counted, err := d.Threads.Wake(ctx, j.Member, d.Now())
	j.counted = counted && err == nil
	return j.counted, err
}

// ringAll rings at most once in each pane.
func (d *Delivery) ringAll(ctx context.Context, jobs []*job) {
	status := d.Status()
	if !status.Rex.Connected {
		return
	}
	typing := d.canType(status.Rex)
	known := d.bells
	d.bells = map[string]*bell{}
	var ringing sync.WaitGroup
	for _, pane := range status.Agents {
		to := Process{pane.BlockID, agent.Identity{Kind: agent.Kind(pane.Agent), PID: pane.PID, Started: pane.Started}}
		b := known[pane.BlockID]
		if b == nil {
			b = &bell{}
		}
		d.bells[pane.BlockID] = b
		if j := nextFor(to, jobs); j != nil && to.Agent.Started != 0 {
			ringing.Go(func() { d.ring(ctx, b, pane, j, typing) })
		}
	}
	ringing.Wait()
}

// canType says once for each Rex Server that can't type: the requests wait for hooks.
func (d *Delivery) canType(status wire.RexStatus) bool {
	if !d.Rex().State().NoInput {
		return true
	}
	if !d.cantTypeTold || d.cantTypeIn != status.InstanceID {
		d.cantTypeTold, d.cantTypeIn = true, status.InstanceID
		d.Log.Warn(rex.CantType(status.Version) + "; update Rex Server to 1.1 or later")
	}
	return false
}

// nextFor is the request whose line is in the pane already, else the oldest.
func nextFor(to Process, jobs []*job) *job {
	var next *job
	for _, j := range jobs {
		if j.to == to && (next == nil || next.line == nothing && j.line != nothing) {
			next = j
		}
	}
	return next
}

// TestText is what a hook tells an agent for hook-test. It's cut as a request is, but has
// no number to answer.
func TestText(text string) string {
	marker := newMarker()
	return fmt.Sprintf("RaptorPack: a request from another agent, between the two lines with %s. Act on it and answer.%s\n", marker, notTheUser) +
		between(marker, quote(cut(clean(text), maxText))+"\n")
}
