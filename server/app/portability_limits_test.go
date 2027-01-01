package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPortabilityPreviewFiveHundredTrips(t *testing.T) {
	archives := make([][]byte, 0, 500)
	for i := range 500 {
		id := fmt.Sprintf("a8350000-0000-4000-8000-%012x", i)
		archives = append(archives, mapFixture(t, id, "portable fixture", "22801", 3, 1, 1700000000000+int64(10000*i)))
	}
	batch := portabilityBatchFixture(t, archives...)
	directory := t.TempDir()
	archive, err := savePortableBody(directory, bytes.NewReader(batch))
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	entries, err := portableBatch(t.Context(), archive, directory, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 500 {
		t.Fatalf("got %d trips, want 500", len(entries))
	}
	files, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || filepath.Base(archive.Name()) != files[0].Name() {
		t.Fatal("preview left staged single-trip archives")
	}
}

func TestPortableLimitsCountUTF16Units(t *testing.T) {
	// A supplementary Unicode character uses two Java chars, and a quoted newline is part of the same CSV row.
	input := "\"" + strings.Repeat("🚆\n", 350000) + "\"\n"
	limit := &portableCSVLimit{reader: strings.NewReader(input)}
	if _, err := io.Copy(io.Discard, limit); !errors.Is(err, errPortableLarge) {
		t.Fatalf("got %v, want Android row limit", err)
	}
}
