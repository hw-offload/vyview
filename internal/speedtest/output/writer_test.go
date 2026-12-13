package output

import (
	"bytes"
	"testing"
)

func TestSynchronizeIdempotentAndNilSafe(t *testing.T) {
	if Synchronize(nil) == nil {
		t.Fatal("Synchronize(nil) returned nil")
	}
	if _, err := Synchronize(nil).Write([]byte("discarded")); err != nil {
		t.Fatalf("Synchronize(nil).Write failed: %v", err)
	}
	var buf bytes.Buffer
	first := Synchronize(&buf)
	second := Synchronize(first)
	if first != second {
		t.Fatal("Synchronize double-wrapped an already-synchronized writer")
	}
	writer, err := New("json", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Result(map[string]int{"ok": 1}); err != nil {
		t.Fatalf("New with nil writers failed on Result: %v", err)
	}
}
