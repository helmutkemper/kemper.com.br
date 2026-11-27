package tags

import (
	"errors"
	"reflect"
	"testing"
)

func TestRecordRoundTrip(t *testing.T) {
	cases := [][]Tag{
		nil,
		{{"name", "Praça da República"}},
		{{"", ""}, {"empty value", ""}, {"", "empty key"}},
		{{"highway", "residential"}, {"surface", "paving_stones"}, {"name", "Rua da Aurora"}},
	}
	// Records are written back to back; each must decode on its own and
	// report its size so the next one can be found.
	var data []byte
	for _, list := range cases {
		data = AppendRecord(data, list)
	}
	offset := 0
	for _, want := range cases {
		got, size, err := DecodeRecord(data[offset:], nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(want) == 0 && len(got) == 0 {
			got = nil
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		offset += size
	}
	if offset != len(data) {
		t.Fatalf("decoded %d of %d bytes", offset, len(data))
	}
}

func TestDecodeRejectsDamage(t *testing.T) {
	record := AppendRecord(nil, []Tag{{"name", "Recife"}, {"place", "city"}})
	for cut := 0; cut < len(record); cut++ {
		if _, _, err := DecodeRecord(record[:cut], nil); !errors.Is(err, ErrMalformed) {
			t.Fatalf("record cut at %d bytes: got %v, want ErrMalformed", cut, err)
		}
	}
	if _, _, err := DecodeRecord([]byte{0xFF, 0xFF, 0xFF, 0xFF, 0x0F}, nil); !errors.Is(err, ErrMalformed) {
		t.Fatalf("absurd tag count: got %v", err)
	}
}

func TestValue(t *testing.T) {
	list := []Tag{{"highway", "residential"}, {"name", "Rua da Aurora"}, {"empty", ""}, {"name", "a second name"}, {"", "no key"}}
	// The record is followed by another: Value must stay inside its own.
	record := AppendRecord(nil, list)
	data := AppendRecord(record, []Tag{{"after", "the record"}})
	for key, want := range map[string]string{"highway": "residential", "name": "Rua da Aurora", "": "no key"} {
		if got, err := Value(data, key); err != nil || string(got) != want {
			t.Fatalf("Value(%q) = %q, %v; want %q", key, got, err, want)
		}
	}
	// A key with an empty value is there; one the record lacks is not.
	if got, err := Value(data, "empty"); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("Value of a key with an empty value = %v, %v", got, err)
	}
	for _, key := range []string{"after", "nam", "names", "Name"} {
		if got, err := Value(data, key); err != nil || got != nil {
			t.Fatalf("Value(%q) = %q, %v for a key the record does not have", key, got, err)
		}
	}
	if got, err := Value(AppendRecord(nil, nil), "name"); err != nil || got != nil {
		t.Fatalf("Value in a record without tags = %q, %v", got, err)
	}
	// The value is a piece of the record, not a copy of it.
	got, _ := Value(data, "name")
	got[0] = 'P'
	if again, _, _ := DecodeRecord(data, nil); again[1].Value != "Pua da Aurora" {
		t.Fatalf("Value returned a copy: the record still says %q", again[1].Value)
	}

	// A damaged record is refused, unless the key came before the damage.
	for cut := 0; cut < len(record); cut++ {
		if _, err := Value(record[:cut], "missing"); !errors.Is(err, ErrMalformed) {
			t.Fatalf("record cut at %d bytes: got %v, want ErrMalformed", cut, err)
		}
	}
	if _, err := Value([]byte{0xFF, 0xFF, 0xFF, 0xFF, 0x0F}, "name"); !errors.Is(err, ErrMalformed) {
		t.Fatalf("absurd tag count: got %v", err)
	}
}
