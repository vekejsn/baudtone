package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestConcurrentPostsSurviveRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "posts.json")
	b, err := openBoard(path)
	if err != nil {
		t.Fatal(err)
	}
	var writers sync.WaitGroup
	for _, name := range []string{"Alice", "Bob"} {
		writers.Add(1)
		go func() {
			defer writers.Done()
			for i := range 51 {
				if _, err := b.publish(name, fmt.Sprintf("Message %d", i)); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	writers.Wait()
	reopened, err := openBoard(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.read("2"); !strings.Contains(got, "3 to 102") {
		t.Fatalf("expired post: %s", got)
	}
	for i := 3; i <= 102; i++ {
		n := fmt.Sprint(i)
		got := reopened.read(n)
		if !strings.HasPrefix(got, "#"+n+" ") || got != b.read(n) {
			t.Fatalf("missing or changed post %d: %s", i, got)
		}
	}
	if id, err := reopened.publish("Chris", "Back online"); err != nil || id != 103 {
		t.Fatalf("post after restart: %d, %v", id, err)
	}
}

func TestFailedSaveDoesNotPublish(t *testing.T) {
	b, err := openBoard(filepath.Join(t.TempDir(), "missing", "board.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.publish("Alice", "not saved"); err == nil || len(b.posts) != 0 {
		t.Fatalf("save: %v, visible posts: %v", err, b.posts)
	}
}

func TestRejectInvalidHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.json")
	for _, contents := range []string{
		`[{"ID":1,"Author":"Alice","Text":"bad\u001b[0m"}]`,
		`[{"ID":1,"Author":"Alice","Text":"one"},{"ID":9,"Author":"Bob","Text":"gap"}]`,
	} {
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := openBoard(path); err == nil {
			t.Fatalf("accepted invalid history: %s", contents)
		}
	}
}

func TestTerminalInput(t *testing.T) {
	// Malformed lines must not turn a trailing command into a new request.
	r := bufio.NewReaderSize(strings.NewReader("Alix\bce\r\np Hello!\x7f\n"+
		strings.Repeat("x", 257)+"post suffix\rp bad\x1b[2J\rwho\r"), 16)
	for _, want := range []string{"Alice", "p Hello", "", "", "who"} {
		if got, err := input(r); err != nil || got != want {
			t.Fatalf("got %q, %v; want %q", got, err, want)
		}
	}
}
