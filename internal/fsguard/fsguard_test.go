package fsguard

import (
	"testing"
)

func TestGuardSandboxRules(t *testing.T) {
	dir := t.TempDir()
	g := New(dir)

	badNames := []string{
		"",
		".",
		"..",
		"../secret.json",
		"sub/file.json",
		`sub\file.json`,
		"C:file.json",
		"bad.exe",
		"bad.txt",
		"null\x00.json",
	}
	for _, name := range badNames {
		if err := g.Write(name, "{}"); err == nil {
			t.Errorf("expected Write(%q) to fail", name)
		}
		if _, err := g.Read(name); err == nil {
			t.Errorf("expected Read(%q) to fail", name)
		}
	}

	if err := g.Write("hunt-1.json", `{"ok":true}`); err != nil {
		t.Fatalf("Write json failed: %v", err)
	}
	if err := g.Write("hunt-1.csv", "a,b\n1,2\n"); err != nil {
		t.Fatalf("Write csv failed: %v", err)
	}
	got, err := g.Read("hunt-1.json")
	if err != nil || got != `{"ok":true}` {
		t.Fatalf("Read failed: got=%q err=%v", got, err)
	}
	files, err := g.List()
	if err != nil || len(files) != 2 {
		t.Fatalf("List failed: files=%+v err=%v", files, err)
	}
	if err := g.Delete("hunt-1.csv"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	files, _ = g.List()
	if len(files) != 1 {
		t.Fatalf("expected 1 file after delete, got %d", len(files))
	}
}
