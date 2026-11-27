package setup

import (
	"io"
	"sync"
	"time"
)

// The steps of a setup, in the order they are done.
const (
	StepExtract = "extract" // the OpenStreetMap extract is downloaded
	StepStores  = "stores"  // the stores are built from the extract
	StepIndex   = "index"   // the index of what is around a point is built
	StepMap     = "map"     // the tiles of the map of the region are fetched
)

// The states of a step.
const (
	Waiting = "waiting" // its turn has not come
	Running = "running" // it is being done
	Done    = "done"    // it was done, and went well
	Skipped = "skipped" // there was nothing to do: what it makes was already here, or was not needed
	Failed  = "failed"  // it did not end well, and the setup stopped at it
)

// Step is one of the things a setup does, and how far it is.
type Step struct {
	Name     string    // one of the steps above
	State    string    // one of the states above
	Started  time.Time // zero until it starts, and in a step that was skipped
	Finished time.Time // zero until it ends, and in a step that was skipped

	// How much there is to download or to read, and how much of it already
	// was. Both are zero in a step that has no size to tell.
	BytesDone, BytesTotal int64
}

// Progress is where a setup says how far it is, for whoever shows that while
// it runs. It may be read from any goroutine at any time. A nil Progress
// takes everything and keeps nothing: a setup nobody watches needs none.
type Progress struct {
	mu    sync.Mutex
	steps []Step
}

// Steps returns the steps as they are now, in the order they are done. It is
// empty until the setup starts.
func (p *Progress) Steps() []Step {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Step(nil), p.steps...)
}

// plan says which steps the setup has. All of them are waiting.
func (p *Progress) plan(names ...string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.steps = make([]Step, len(names))
	for i, name := range names {
		p.steps[i] = Step{Name: name, State: Waiting}
	}
}

// change does something to the step of a name, if the setup has that step.
func (p *Progress) change(name string, do func(step *Step)) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.steps {
		if p.steps[i].Name == name {
			do(&p.steps[i])
			return
		}
	}
}

// start says that a step is being done from now on.
func (p *Progress) start(name string) {
	p.change(name, func(step *Step) {
		*step = Step{Name: name, State: Running, Started: time.Now()}
	})
}

// size says how much a step has to download or to read, and how much of it
// already was.
func (p *Progress) size(name string, done, total int64) {
	p.change(name, func(step *Step) { step.BytesDone, step.BytesTotal = done, total })
}

// advance says that a step downloaded or read that much more.
func (p *Progress) advance(name string, bytes int64) {
	p.change(name, func(step *Step) { step.BytesDone += bytes })
}

// end says that a step is over and went well: done, if it had been started,
// and skipped if it turned out that there was nothing to do.
func (p *Progress) end(name string) {
	p.change(name, func(step *Step) {
		switch step.State {
		case Running:
			step.State, step.Finished = Done, time.Now()
		case Waiting:
			step.State = Skipped
		}
	})
}

// fail says that the setup stopped with an error. The step that failed is
// the one that was being done or, when none was, the next one to be done:
// what stopped the setup then was something that step needed.
func (p *Progress) fail() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	failed := -1
	for i := range p.steps {
		if p.steps[i].State == Running {
			failed = i
			break
		}
		if p.steps[i].State == Waiting && failed < 0 {
			failed = i
		}
	}
	if failed >= 0 {
		p.steps[failed].State, p.steps[failed].Finished = Failed, time.Now()
	}
}

// counted reads for a step and tells how much was read.
type counted struct {
	input io.Reader
	steps *Progress
	step  string
}

func (c counted) Read(buffer []byte) (int, error) {
	n, err := c.input.Read(buffer)
	c.steps.advance(c.step, int64(n))
	return n, err
}
