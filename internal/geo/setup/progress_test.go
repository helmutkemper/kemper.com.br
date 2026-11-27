package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// states writes the steps and their states on one line: "extract:done stores:done".
func states(p *Progress) string {
	var words []string
	for _, step := range p.Steps() {
		words = append(words, step.Name+":"+step.State)
	}
	return strings.Join(words, " ")
}

// stepOf returns the step of a name, failing the test when there is none.
func stepOf(t *testing.T, p *Progress, name string) Step {
	t.Helper()
	for _, step := range p.Steps() {
		if step.Name == name {
			return step
		}
	}
	t.Fatalf("no step %q in %q", name, states(p))
	return Step{}
}

func TestProgress(t *testing.T) {
	// Nobody watching: everything is taken and nothing is kept.
	var nobody *Progress
	nobody.plan(StepExtract)
	nobody.start(StepExtract)
	nobody.size(StepExtract, 1, 2)
	nobody.advance(StepExtract, 1)
	nobody.end(StepExtract)
	nobody.fail()
	if steps := nobody.Steps(); steps != nil {
		t.Errorf("a nil Progress has steps: %v", steps)
	}

	p := &Progress{}
	if steps := p.Steps(); len(steps) != 0 {
		t.Errorf("steps before the setup starts: %v", steps)
	}
	p.plan(StepExtract, StepStores, StepIndex)
	if got := states(p); got != "extract:waiting stores:waiting index:waiting" {
		t.Errorf("planned: %s", got)
	}

	// A step that is not of this setup changes nothing.
	p.start(StepMap)
	p.end(StepMap)
	if got := states(p); got != "extract:waiting stores:waiting index:waiting" {
		t.Errorf("after a step that is not here: %s", got)
	}

	// Ended without having started: there was nothing to do.
	p.end(StepExtract)
	if step := stepOf(t, p, StepExtract); step.State != Skipped || !step.Started.IsZero() || !step.Finished.IsZero() {
		t.Errorf("skipped: %+v", step)
	}

	before := time.Now()
	p.start(StepStores)
	p.size(StepStores, 10, 100)
	p.advance(StepStores, 5)
	p.advance(StepStores, 0)
	step := stepOf(t, p, StepStores)
	if step.State != Running || step.BytesDone != 15 || step.BytesTotal != 100 || step.Started.Before(before) || !step.Finished.IsZero() {
		t.Errorf("running: %+v", step)
	}
	p.end(StepStores)
	step = stepOf(t, p, StepStores)
	if step.State != Done || step.BytesDone != 15 || step.Finished.Before(step.Started) {
		t.Errorf("done: %+v", step)
	}
	// Ending it again changes nothing.
	p.end(StepStores)
	if again := stepOf(t, p, StepStores); again != step {
		t.Errorf("ended twice: %+v, was %+v", again, step)
	}

	// What Steps returns is a copy.
	copied := p.Steps()
	copied[0].State = Failed
	if got := states(p); got != "extract:skipped stores:done index:waiting" {
		t.Errorf("after changing a copy: %s", got)
	}

	// A step started again starts from nothing.
	p.start(StepStores)
	if step := stepOf(t, p, StepStores); step.State != Running || step.BytesDone != 0 || step.BytesTotal != 0 || !step.Finished.IsZero() {
		t.Errorf("started again: %+v", step)
	}
}

func TestProgressFail(t *testing.T) {
	tests := []struct {
		name string
		do   func(p *Progress)
		want string
	}{
		{"the one being done", func(p *Progress) { p.end(StepExtract); p.start(StepStores) }, "extract:skipped stores:failed index:waiting map:waiting"},
		{"the next one, when none is being done", func(p *Progress) { p.start(StepExtract); p.end(StepExtract) }, "extract:done stores:failed index:waiting map:waiting"},
		{"the first one, before anything", func(p *Progress) {}, "extract:failed stores:waiting index:waiting map:waiting"},
		{"the one being done, not a waiting one before it", func(p *Progress) { p.start(StepIndex) }, "extract:waiting stores:waiting index:failed map:waiting"},
		{"none, when all are over", func(p *Progress) {
			for _, name := range []string{StepExtract, StepStores, StepIndex, StepMap} {
				p.end(name)
			}
		}, "extract:skipped stores:skipped index:skipped map:skipped"},
	}
	for _, test := range tests {
		p := &Progress{}
		p.plan(StepExtract, StepStores, StepIndex, StepMap)
		test.do(p)
		p.fail()
		if got := states(p); got != test.want {
			t.Errorf("%s: %s, want %s", test.name, got, test.want)
		}
		for _, step := range p.Steps() {
			if step.State == Failed && step.Finished.IsZero() {
				t.Errorf("%s: %+v: the step that failed has no end", test.name, step)
			}
			if step.State == Waiting && !step.Finished.IsZero() {
				t.Errorf("%s: %+v: a step that waits has an end", test.name, step)
			}
		}
	}
}

// TestProgressFromManyGoroutines is for the race detector: a setup writes
// while a page reads.
func TestProgressFromManyGoroutines(t *testing.T) {
	p := &Progress{}
	p.plan(StepExtract, StepStores)
	p.start(StepExtract)
	var readers sync.WaitGroup
	stop := make(chan struct{})
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
					p.Steps()
				}
			}
		}()
	}
	for range 10_000 {
		p.advance(StepExtract, 1)
	}
	close(stop)
	readers.Wait()
	if step := stepOf(t, p, StepExtract); step.BytesDone != 10_000 {
		t.Errorf("%d bytes counted, want 10000", step.BytesDone)
	}
}

func TestRunTellsItsSteps(t *testing.T) {
	m := newMachine(t)
	// The extract is kept, so that the steps of a build from a copy that is
	// here can be told apart from those of a download.
	m.options.KeepExtract = true
	size := int64(len(m.origin.content))
	run := func(options Options) (*Progress, error) {
		t.Helper()
		options.Progress = &Progress{}
		_, _, err := m.run(options)
		return options.Progress, err
	}
	// inOrder fails the test unless the steps that were done ran one after
	// the other, each with a start and an end.
	inOrder := func(p *Progress) {
		t.Helper()
		var last time.Time
		for _, step := range p.Steps() {
			switch step.State {
			case Done:
				if step.Started.IsZero() || step.Finished.Before(step.Started) || step.Started.Before(last) {
					t.Errorf("%+v, after a step that ended at %s", step, last)
				}
				last = step.Finished
			case Skipped, Waiting:
				if !step.Started.IsZero() || !step.Finished.IsZero() {
					t.Errorf("%+v has instants", step)
				}
			}
		}
	}

	// From nothing: every step is done, and the two that read a file say
	// how much of it they read.
	p, err := run(m.options)
	if err != nil {
		t.Fatalf("%v\n%s", err, m.out)
	}
	if got := states(p); got != "extract:done stores:done index:done map:done" {
		t.Errorf("from nothing: %s", got)
	}
	inOrder(p)
	for _, name := range []string{StepExtract, StepStores} {
		if step := stepOf(t, p, name); step.BytesDone != size || step.BytesTotal != size {
			t.Errorf("%s: %d of %d bytes, want %d of %d", name, step.BytesDone, step.BytesTotal, size, size)
		}
	}
	for _, name := range []string{StepIndex, StepMap} {
		if step := stepOf(t, p, name); step.BytesDone != 0 || step.BytesTotal != 0 {
			t.Errorf("%s has a size: %+v", name, step)
		}
	}

	// All is here: nothing to do in any of them.
	if p, err = run(m.options); err != nil || states(p) != "extract:skipped stores:skipped index:skipped map:skipped" {
		t.Errorf("complete: %v, %s", err, states(p))
	}
	inOrder(p)

	// One thing missing: that one is done.
	m.remove(MapName)
	if p, err = run(m.options); err != nil || states(p) != "extract:skipped stores:skipped index:skipped map:done" {
		t.Errorf("without the map: %v, %s", err, states(p))
	}
	m.remove("near.*")
	if p, err = run(m.options); err != nil || states(p) != "extract:skipped stores:skipped index:done map:skipped" {
		t.Errorf("without the index: %v, %s", err, states(p))
	}
	inOrder(p)

	// A store missing, the extract still here: nothing is downloaded, the
	// stores are built again and so is the index, which is of other stores now.
	m.remove("ways.meta.json")
	if p, err = run(m.options); err != nil || states(p) != "extract:skipped stores:done index:done map:skipped" {
		t.Errorf("without a store: %v, %s", err, states(p))
	}
	if step := stepOf(t, p, StepStores); step.BytesDone != size || step.BytesTotal != size {
		t.Errorf("stores from the copy that was here: %d of %d bytes, want %d", step.BytesDone, step.BytesTotal, size)
	}
	if step := stepOf(t, p, StepExtract); step.BytesTotal != 0 {
		t.Errorf("an extract that was not downloaded has a size: %+v", step)
	}

	// An extract given as a file is not downloaded either.
	m.remove("ways.meta.json")
	given := m.options
	given.Extract = filepath.Join(m.dir, dayName)
	if p, err = run(given); err != nil || states(p) != "extract:skipped stores:done index:done map:skipped" {
		t.Errorf("with the extract given as a file: %v, %s", err, states(p))
	}

	// A download of which a part was here goes on from there, and the size
	// told at the end is that of the whole file.
	m.remove("nodes.meta.json")
	m.remove("*.osm.pbf")
	if err := os.WriteFile(filepath.Join(m.dir, dayName+partSuffix), m.origin.content[:100], 0o644); err != nil {
		t.Fatal(err)
	}
	if p, err = run(m.options); err != nil || states(p) != "extract:done stores:done index:done map:skipped" {
		t.Errorf("with half an extract: %v, %s", err, states(p))
	}
	if step := stepOf(t, p, StepExtract); step.BytesDone != size || step.BytesTotal != size {
		t.Errorf("half an extract: %d of %d bytes, want %d", step.BytesDone, step.BytesTotal, size)
	}

	// A download that was complete and only not checked: the check is
	// what is done.
	m.remove("nodes.meta.json")
	if err := os.Rename(filepath.Join(m.dir, dayName), filepath.Join(m.dir, dayName+partSuffix)); err != nil {
		t.Fatal(err)
	}
	if p, err = run(m.options); err != nil || states(p) != "extract:done stores:done index:done map:skipped" {
		t.Errorf("with an extract not checked: %v, %s", err, states(p))
	}
	if step := stepOf(t, p, StepExtract); step.BytesDone != size || step.BytesTotal != size {
		t.Errorf("an extract not checked: %d of %d bytes, want %d", step.BytesDone, step.BytesTotal, size)
	}
}

func TestRunTellsWithoutTheMap(t *testing.T) {
	m := newMachine(t)
	options := m.options
	options.NoMap = true
	options.Progress = &Progress{}
	if _, _, err := m.run(options); err != nil {
		t.Fatalf("%v\n%s", err, m.out)
	}
	// The map is not a step of this setup.
	if got := states(options.Progress); got != "extract:done stores:done index:done" {
		t.Errorf("without the map: %s", got)
	}
}

func TestRunTellsWhereItFailed(t *testing.T) {
	// The extract arrives damaged.
	m := newMachine(t)
	m.origin.wrongSum = true
	options := m.options
	options.Progress = &Progress{}
	if _, _, err := m.run(options); err == nil {
		t.Fatal("a damaged extract was accepted")
	}
	if got := states(options.Progress); got != "extract:failed stores:waiting index:waiting map:waiting" {
		t.Errorf("damaged extract: %s", got)
	}
	if step := stepOf(t, options.Progress, StepExtract); step.Started.IsZero() || step.Finished.Before(step.Started) {
		t.Errorf("the step that failed: %+v", step)
	}

	// The extract cannot be imported: it is not one.
	m = newMachine(t)
	m.origin.content = []byte("this is not an extract of OpenStreetMap")
	options = m.options
	options.Progress = &Progress{}
	if _, _, err := m.run(options); err == nil {
		t.Fatal("a file that is not an extract was imported")
	}
	if got := states(options.Progress); got != "extract:done stores:failed index:waiting map:waiting" {
		t.Errorf("not an extract: %s", got)
	}

	// The map cannot be fetched: the rest is done.
	m = newMachine(t)
	m.world.toolFails = errors.New("exit status 1")
	options = m.options
	options.Progress = &Progress{}
	if _, _, err := m.run(options); err == nil {
		t.Fatal("a map that could not be fetched went unnoticed")
	}
	if got := states(options.Progress); got != "extract:done stores:done index:done map:failed" {
		t.Errorf("no map: %s", got)
	}

	// Nothing can even begin: the folder cannot be made.
	blocked := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(blocked, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	options = Options{Dir: filepath.Join(blocked, "data"), Progress: &Progress{}}
	if err := Run(context.Background(), options); err == nil {
		t.Fatal("a folder inside a file was made")
	}
	if got := states(options.Progress); got != "extract:failed stores:waiting index:waiting map:waiting" {
		t.Errorf("no folder: %s", got)
	}
}

// TestFetchTellsHowMuchCame watches a download while it is on its way: the
// server sends a part and stops, and what came is told before the rest does.
func TestFetchTellsHowMuchCame(t *testing.T) {
	const size, first = 300_000, 120_000
	o, server := newOrigin(t, size)
	o.stallAfter = first
	d, out := newDownloader(server)
	d.steps = &Progress{}
	d.steps.plan(StepExtract)

	seen := make(chan Step, 1)
	go func() {
		// The server stands still for as long as the downloader waits,
		// two seconds: time enough to look.
		for deadline := time.Now().Add(1500 * time.Millisecond); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			if step := d.steps.Steps()[0]; step.BytesDone == first {
				seen <- step
				return
			}
		}
		seen <- d.steps.Steps()[0]
	}()

	dir := t.TempDir()
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	check(t, dir, o)
	if step := <-seen; step.State != Running || step.BytesDone != first || step.BytesTotal != size || step.Started.IsZero() {
		t.Errorf("while the server stood still: %+v, want %d of %d, running", step, first, size)
	}
	// The step is ended by whoever asked for the download, not by it.
	if step := d.steps.Steps()[0]; step.State != Running || step.BytesDone != size || step.BytesTotal != size {
		t.Errorf("after the download: %+v, want %d of %d", step, size, size)
	}

	// A file that is here, complete, is not asked for again: nothing is done.
	d.steps.plan(StepExtract)
	if _, err := d.fetch(context.Background(), server.URL+latestPath, dir); err != nil {
		t.Fatal(err)
	}
	if step := d.steps.Steps()[0]; step.State != Waiting {
		t.Errorf("a file that was here: %+v", step)
	}
}
