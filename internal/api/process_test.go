package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"portfolio/internal/metrics"
)

// The item of /v1/metrics/process, with every key it has.
type programItem struct {
	Since                  *string
	Goroutines, Processors *int
	HeapBytes, SystemBytes *uint64
}

// holding asks what the server holds and returns the one item, checked to
// have all its keys.
func holding(t *testing.T, site http.Handler) (programItem, *httptest.ResponseRecorder) {
	t.Helper()
	recorder := ask(site, "GET", "/v1/metrics/process")
	answer := read[programItem](t, recorder)
	if recorder.Code != http.StatusOK || len(*answer.Data) != 1 || answer.Meta.Next != "" || answer.Meta.Error != nil {
		t.Fatalf("status %d, %s", recorder.Code, recorder.Body)
	}
	item := (*answer.Data)[0]
	if item.Since == nil || item.Goroutines == nil || item.Processors == nil || item.HeapBytes == nil || item.SystemBytes == nil {
		t.Fatalf("the item lacks a key: %s", recorder.Body)
	}
	return item, recorder
}

// held keeps memory the test wants the program to hold.
var held []byte

func TestProcess(t *testing.T) {
	site := town(t)
	item, recorder := holding(t, site)
	since, err := time.Parse(time.RFC3339, *item.Since)
	if err != nil || !regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`).MatchString(*item.Since) || since.After(time.Now()) || time.Since(since) > 20*time.Minute {
		t.Errorf("started %q", *item.Since)
	}
	if *item.Goroutines < 1 || *item.Processors != runtime.GOMAXPROCS(0) || *item.HeapBytes == 0 || *item.SystemBytes < *item.HeapBytes || *item.SystemBytes > 8<<30 {
		t.Errorf("numbers that cannot be: %s", recorder.Body)
	}
	if !regexp.MustCompile(`^\{"meta":\{\},"data":\[\{"since":"[^"]+","goroutines":\d+,"processors":\d+,"heapBytes":\d+,"systemBytes":\d+\}\]\}$`).MatchString(recorder.Body.String()) {
		t.Errorf("the form of the answer: %s", recorder.Body)
	}
	// The program started before its endpoints were counted, or in the same second.
	counts, _ := totals(t, site)
	if counted := *counts["GET /v1/metrics/process"].Since; *item.Since > counted {
		t.Errorf("the program started %s, and its endpoints are counted since %s", *item.Since, counted)
	}

	// 32 MB that the program keeps show in the answer. What the making of
	// the town left behind is collected first, so that it is not collected
	// in between and taken for a heap that shrank.
	const large = 32 << 20
	runtime.GC()
	before, _ := holding(t, site)
	held = make([]byte, large)
	for i := 0; i < len(held); i += 4096 {
		held[i] = 1
	}
	more, _ := holding(t, site)
	held = nil
	if *more.HeapBytes < *before.HeapBytes+large*9/10 || *more.HeapBytes > *before.HeapBytes+large*2 || *more.SystemBytes < *more.HeapBytes || *more.Since != *item.Since {
		t.Errorf("with 32 MB more: a heap of %d bytes, and it was %d", *more.HeapBytes, *before.HeapBytes)
	}

	// Five goroutines more are five more in the answer, and the processors
	// are as many as before.
	stop := make(chan struct{})
	for i := 0; i < 5; i++ {
		go func() { <-stop }()
	}
	busier, _ := holding(t, site)
	close(stop)
	if *busier.Goroutines != *more.Goroutines+5 || *busier.Processors != *item.Processors {
		t.Errorf("with five goroutines more: %d goroutines (there were %d) and %d processors", *busier.Goroutines, *more.Goroutines, *busier.Processors)
	}

	// It has no parameters, and says so.
	refused := ask(site, "GET", "/v1/metrics/process?pid=1")
	if failure := read[programItem](t, refused).Meta.Error; refused.Code != http.StatusBadRequest || failure == nil || failure.Code != "bad_parameter" || failure.Parameter != "pid" {
		t.Errorf("with a parameter: status %d, %s", refused.Code, refused.Body)
	}
}

// The item of /v1/metrics/volume, with every key it has.
type volumeItem struct {
	Bytes, BytesFree *uint64
}

func TestVolume(t *testing.T) {
	site, _, dir := townIn(t)
	recorder := ask(site, "GET", "/v1/metrics/volume")
	answer := read[volumeItem](t, recorder)
	if recorder.Code != http.StatusOK || answer.Meta.Next != "" || answer.Meta.Error != nil {
		t.Fatalf("status %d, %s", recorder.Code, recorder.Body)
	}
	size, free, known, err := metrics.Volume(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !known {
		// A system that cannot be asked: the list is there, and empty.
		if len(*answer.Data) != 0 || recorder.Body.String() != `{"meta":{},"data":[]}` {
			t.Errorf("on a system that cannot be asked: %s", recorder.Body)
		}
		return
	}
	if len(*answer.Data) != 1 || (*answer.Data)[0].Bytes == nil || (*answer.Data)[0].BytesFree == nil {
		t.Fatalf("one item with its two keys was expected: %s", recorder.Body)
	}
	item := (*answer.Data)[0]
	// The volume of the folder of the data: its size, and its free room,
	// which other programs change a little between two readings.
	difference := int64(*item.BytesFree) - int64(free)
	if *item.Bytes != size || *item.Bytes == 0 || *item.BytesFree > *item.Bytes || difference > 64<<20 || difference < -(64<<20) {
		t.Errorf("%s, and the system says %d bytes with %d free", recorder.Body, size, free)
	}
	if !regexp.MustCompile(`^\{"meta":\{\},"data":\[\{"bytes":\d+,"bytesFree":\d+\}\]\}$`).MatchString(recorder.Body.String()) {
		t.Errorf("the form of the answer: %s", recorder.Body)
	}

	// It has no parameters, and says so.
	refused := ask(site, "GET", "/v1/metrics/volume?path=/")
	if failure := read[volumeItem](t, refused).Meta.Error; refused.Code != http.StatusBadRequest || failure == nil || failure.Code != "bad_parameter" || failure.Parameter != "path" {
		t.Errorf("with a parameter: status %d, %s", refused.Code, refused.Body)
	}

	// A folder that is gone is a failure of the server, and its name stays
	// in the log.
	gone := httptest.NewRecorder()
	service{dataDir: filepath.Join(t.TempDir(), "no such folder")}.volume(gone, httptest.NewRequest("GET", "/v1/metrics/volume", nil))
	if failure := read[volumeItem](t, gone).Meta.Error; gone.Code != http.StatusInternalServerError || failure == nil || failure.Code != "internal" || strings.Contains(gone.Body.String(), "no such folder") {
		t.Errorf("a folder that is gone: status %d, %s", gone.Code, gone.Body)
	}
}
