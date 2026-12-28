package store

import (
	"path/filepath"
	"testing"
)

func TestFindDownloadByInfoHashIsCaseInsensitive(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if _, ok, _ := s.FindDownloadByInfoHash("ABCDEF"); ok {
		t.Fatal("expected no match on empty table")
	}
	if _, err := s.CreateDownload("q", "title", "magnet:?xt=urn:btih:abcdef", "abcdef", "idx", 7); err != nil {
		t.Fatal(err)
	}
	d, ok, err := s.FindDownloadByInfoHash("ABCDEF")
	if err != nil || !ok || d.TransmissionID != 7 {
		t.Fatalf("expected match, got %v %v %v", d, ok, err)
	}
	if _, ok, _ := s.FindDownloadByInfoHash(""); ok {
		t.Fatal("empty hash must not match")
	}
}
