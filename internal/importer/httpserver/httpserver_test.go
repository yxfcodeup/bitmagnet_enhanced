package httpserver

import (
	"errors"
	"strings"
	"testing"

	"github.com/bitmagnet-io/bitmagnet/internal/importer"
	"github.com/bitmagnet-io/bitmagnet/internal/protocol"
)

const (
	hashA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hashB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func TestScanItems(t *testing.T) {
	t.Run("parses each JSONL line", func(t *testing.T) {
		input := `{"infoHash":"` + hashA + `","name":"one"}
{"infoHash":"` + hashB + `","name":"two"}`
		var items []importer.Item
		if err := scanItems(strings.NewReader(input), func(item importer.Item) error {
			items = append(items, item)
			return nil
		}); err != nil {
			t.Fatalf("scanItems: %v", err)
		}
		if len(items) != 2 || items[0].Name != "one" || items[1].Name != "two" {
			t.Fatalf("unexpected items: %+v", items)
		}
	})

	t.Run("strips CRLF line endings", func(t *testing.T) {
		input := "{\"infoHash\":\"" + hashA + "\",\"name\":\"one\"}\r\n{\"infoHash\":\"" + hashB + "\",\"name\":\"two\"}\r\n"
		var items []importer.Item
		if err := scanItems(strings.NewReader(input), func(item importer.Item) error {
			items = append(items, item)
			return nil
		}); err != nil {
			t.Fatalf("scanItems: %v", err)
		}
		if len(items) != 2 || items[1].Name != "two" || items[1].InfoHash != protocol.MustParseID(hashB) {
			t.Fatalf("CRLF leaked into JSON: %+v", items)
		}
	})

	t.Run("processes final line without newline", func(t *testing.T) {
		input := "{\"infoHash\":\"" + hashA + "\",\"name\":\"one\"}\n{\"infoHash\":\"" + hashB + "\",\"name\":\"two\"}"
		var items []importer.Item
		if err := scanItems(strings.NewReader(input), func(item importer.Item) error {
			items = append(items, item)
			return nil
		}); err != nil {
			t.Fatalf("scanItems: %v", err)
		}
		if len(items) != 2 {
			t.Fatalf("expected 2 items, got %d", len(items))
		}
	})

	t.Run("skips blank lines", func(t *testing.T) {
		input := "\n{\"infoHash\":\"" + hashA + "\",\"name\":\"one\"}\n\n\n{\"infoHash\":\"" + hashB + "\",\"name\":\"two\"}\n"
		var items []importer.Item
		if err := scanItems(strings.NewReader(input), func(item importer.Item) error {
			items = append(items, item)
			return nil
		}); err != nil {
			t.Fatalf("scanItems: %v", err)
		}
		if len(items) != 2 {
			t.Fatalf("expected 2 items, got %d", len(items))
		}
	})

	t.Run("parses a line larger than 64 KiB", func(t *testing.T) {
		input := `{"infoHash":"` + hashA + `","name":"` + strings.Repeat("x", 100*1024) + `"}` + "\n"
		var items []importer.Item
		if err := scanItems(strings.NewReader(input), func(item importer.Item) error {
			items = append(items, item)
			return nil
		}); err != nil {
			t.Fatalf("scanItems: %v", err)
		}
		if len(items) != 1 || len(items[0].Name) != 100*1024 {
			t.Fatalf("large line not parsed correctly")
		}
	})

	t.Run("stops on invalid JSON without persisting later lines", func(t *testing.T) {
		input := "{\"infoHash\":\"" + hashA + "\",\"name\":\"one\"}\nnot-json\n{\"infoHash\":\"" + hashB + "\",\"name\":\"two\"}\n"
		var items []importer.Item
		err := scanItems(strings.NewReader(input), func(item importer.Item) error {
			items = append(items, item)
			return nil
		})
		if err == nil {
			t.Fatal("expected error for invalid JSON")
		}
		if len(items) != 1 {
			t.Fatalf("expected only the first valid item, got %d", len(items))
		}
	})

	t.Run("propagates handler errors", func(t *testing.T) {
		input := "{\"infoHash\":\"" + hashA + "\",\"name\":\"one\"}\n"
		sentinel := errors.New("sentinel")
		err := scanItems(strings.NewReader(input), func(importer.Item) error {
			return sentinel
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("expected sentinel error, got %v", err)
		}
	})
}

// BenchmarkScanItems is evidence only (no cross-machine threshold): throughput
// of the line-based JSONL parser over 10k small items.
func BenchmarkScanItems(b *testing.B) {
	var sb strings.Builder
	line := "{\"infoHash\":\"" + hashA + "\",\"name\":\"some-torrent-name\"}\n"
	for k := 0; k < 10_000; k++ {
		sb.WriteString(line)
	}
	input := sb.String()

	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		if err := scanItems(strings.NewReader(input), func(importer.Item) error { return nil }); err != nil {
			b.Fatal(err)
		}
	}
}
