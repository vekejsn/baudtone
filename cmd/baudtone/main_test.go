package main

import (
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func TestLineCodecs(t *testing.T) {
	for _, args := range [][]string{
		{"--standard", "v32bis", "--codec", "g726-40", "--bytes", "8192"},
		{"--standard", "v22bis", "--codec", "g726"},
		{"--standard", "v22bis", "--codec", "g722-48"},
		{"--standard", "v22bis", "--codec", "g722", "--rate", "16000"},
	} {
		if err := run(append([]string{"loopback"}, args...)); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	for _, args := range [][]string{
		{"--codec", "g726-48"},
		{"--codec", "g726-32", "--rate", "16000"},
		{"--codec", "g722-64", "--rate", "48000"},
	} {
		if err := run(append([]string{"loopback"}, args...)); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestWAV(t *testing.T) {
	for _, s := range []string{"v23", "v22", "bell212a", "v22bis"} {
		t.Run(s, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "src.bin")
			dst := filepath.Join(dir, "out.bin")
			audio := filepath.Join(dir, "call.wav")
			data := make([]byte, 9090)
			rand.New(rand.NewSource(42)).Read(data)
			if err := os.WriteFile(src, data, 0600); err != nil {
				t.Fatal(err)
			}
			if err := run([]string{"encode", "--standard", s, "--role", "answer", src, audio}); err != nil {
				t.Fatal(err)
			}
			if err := run([]string{"decode", "--standard", s, "--role", "answer", audio, dst}); err != nil {
				t.Fatal(err)
			}
			out, err := os.ReadFile(dst)
			if err != nil || !bytes.Equal(data, out) {
				t.Fatalf("round trip: %v, %d bytes", err, len(out))
			}
		})
	}
}
