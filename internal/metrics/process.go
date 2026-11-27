package metrics

import (
	"runtime"
	runtimemetrics "runtime/metrics"
	"time"
)

// started is when the program started: this is set before main runs.
var started = time.Now()

// Process is what the program holds of the machine at one moment.
type Process struct {
	Since      time.Time // when the program started
	Goroutines int       // goroutines that exist now
	Processors int       // how many may run Go code at the same time

	// HeapBytes is the room the objects of the program take in its heap:
	// those in use and those the collector has not taken back yet.
	HeapBytes uint64
	// SystemBytes is all the memory the Go runtime has from the operating
	// system and has not given back: the heap with its free room, the
	// stacks and what the runtime itself needs. Files that are mapped in
	// memory are not in it: their pages belong to the cache of the system,
	// which takes them back whenever it needs the room.
	SystemBytes uint64
}

// The numbers the runtime is asked for. Reading them does not stop the
// program.
const (
	heapObjects  = "/memory/classes/heap/objects:bytes"
	totalMemory  = "/memory/classes/total:bytes"
	releasedHeap = "/memory/classes/heap/released:bytes"
)

// ReadProcess returns what the program holds now.
func ReadProcess() Process {
	samples := []runtimemetrics.Sample{{Name: heapObjects}, {Name: totalMemory}, {Name: releasedHeap}}
	runtimemetrics.Read(samples)
	value := func(sample runtimemetrics.Sample) uint64 {
		if sample.Value.Kind() != runtimemetrics.KindUint64 {
			return 0 // a runtime that does not know the name
		}
		return sample.Value.Uint64()
	}
	process := Process{
		Since:      started,
		Goroutines: runtime.NumGoroutine(),
		Processors: runtime.GOMAXPROCS(0),
		HeapBytes:  value(samples[0]),
	}
	if total, released := value(samples[1]), value(samples[2]); total > released {
		process.SystemBytes = total - released
	}
	return process
}
