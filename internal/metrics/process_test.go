package metrics

import (
	"runtime"
	"testing"
	"time"
)

// kept holds memory the test wants the runtime to keep.
var kept []byte

func TestReadProcess(t *testing.T) {
	before := ReadProcess()
	if since := before.Since; since.After(time.Now()) || time.Since(since) > 10*time.Minute || !since.Equal(started) {
		t.Errorf("started %s", since)
	}
	if before.Goroutines < 1 || before.Processors < 1 || before.Processors != runtime.GOMAXPROCS(0) {
		t.Errorf("%d goroutines, %d processors", before.Goroutines, before.Processors)
	}
	if before.HeapBytes == 0 || before.SystemBytes < before.HeapBytes || before.SystemBytes > 4<<30 {
		t.Errorf("a heap of %d bytes in %d bytes from the system", before.HeapBytes, before.SystemBytes)
	}

	// 64 MB that are kept are in the heap, and in what came from the system.
	const large = 64 << 20
	kept = make([]byte, large)
	for i := 0; i < len(kept); i += 4096 {
		kept[i] = 1
	}
	with := ReadProcess()
	if with.HeapBytes < before.HeapBytes+large*9/10 || with.SystemBytes < before.SystemBytes+large/2 || with.SystemBytes < with.HeapBytes {
		t.Errorf("with 64 MB more: a heap of %d bytes (it was %d) in %d from the system (it was %d)", with.HeapBytes, before.HeapBytes, with.SystemBytes, before.SystemBytes)
	}
	// Let go and collected, they are in the heap no more.
	kept = nil
	runtime.GC()
	after := ReadProcess()
	if after.HeapBytes > with.HeapBytes-large*9/10 {
		t.Errorf("after letting go of 64 MB: a heap of %d bytes, and it was %d", after.HeapBytes, with.HeapBytes)
	}

	// A goroutine more is counted, and no longer when it ends.
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() { <-stop; close(stopped) }()
	if more := ReadProcess().Goroutines; more != after.Goroutines+1 {
		t.Errorf("%d goroutines with one more, and there were %d", more, after.Goroutines)
	}
	close(stop)
	<-stopped
	if !after.Since.Equal(before.Since) {
		t.Error("the start of the program moved")
	}
}

func BenchmarkReadProcess(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		ReadProcess()
	}
}
