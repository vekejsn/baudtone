package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const history = 100

var (
	validName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,16}$`)
	validText = regexp.MustCompile(`^[ -~]{1,240}$`)
)

type post struct {
	ID     int
	Author string
	Text   string
}

// Share only board state. Never hold the lock while waiting for a modem.
type board struct {
	mu     sync.Mutex
	online map[string]string
	posts  []post
	file   string
}

func openBoard(path string) (*board, error) {
	b := &board{file: path, online: make(map[string]string)}
	if path == "" {
		return b, nil
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return b, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// A full board fits even if JSON escapes every character as \uXXXX.
	const maxSize = 256 << 10
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSize || json.Unmarshal(data, &b.posts) != nil || b.posts == nil || len(b.posts) > history {
		return nil, fmt.Errorf("invalid board file %q", path)
	}
	for i, p := range b.posts {
		if p.ID <= 0 || (i > 0 && p.ID != b.posts[i-1].ID+1) ||
			!validName.MatchString(p.Author) || !validText.MatchString(p.Text) {
			return nil, fmt.Errorf("invalid post in %q", path)
		}
	}
	return b, nil
}

func (b *board) join(name string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	key := strings.ToLower(name)
	if !validName.MatchString(name) || b.online[key] != "" {
		return false
	}
	b.online[key] = name
	return true
}

func (b *board) leave(name string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.online, strings.ToLower(name))
}

func (b *board) who() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	names := make([]string, 0, len(b.online))
	for _, name := range b.online {
		names = append(names, name)
	}
	sort.Strings(names)
	return "Online: " + strings.Join(names, ", ")
}

func (b *board) publish(author, text string) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	id := 1
	if n := len(b.posts); n > 0 {
		id = b.posts[n-1].ID + 1
	}
	if id <= 0 {
		return 0, errors.New("post numbers exhausted")
	}
	next := append(b.posts, post{id, author, text})
	next = next[max(0, len(next)-history):]
	if b.file != "" {
		// Serialize writers and replace the old snapshot only after a full write.
		f, err := os.CreateTemp(filepath.Dir(b.file), ".bbs-*")
		if err != nil {
			return 0, err
		}
		defer os.Remove(f.Name())
		err = json.NewEncoder(f).Encode(next)
		if err := errors.Join(err, f.Close()); err != nil {
			return 0, err
		}
		if err := os.Rename(f.Name(), b.file); err != nil {
			return 0, err
		}
	}
	b.posts = next
	return id, nil
}

func (b *board) read(number string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.posts) == 0 {
		return "No posts yet. Try: post Hello!"
	}
	posts := b.posts[max(0, len(b.posts)-5):]
	if number != "" {
		id, err := strconv.Atoi(number)
		first, last := b.posts[0].ID, b.posts[len(b.posts)-1].ID
		if err != nil || id < first || id > last {
			return fmt.Sprintf("Choose a post number from %d to %d.", first, last)
		}
		posts = b.posts[id-first : id-first+1]
	}
	var out strings.Builder
	for _, p := range posts {
		fmt.Fprintf(&out, "#%d %s: %s\r\n", p.ID, p.Author, p.Text)
	}
	return strings.TrimSuffix(out.String(), "\r\n")
}
