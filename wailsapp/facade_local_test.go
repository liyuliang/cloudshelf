package main

import (
	"os"
	"path/filepath"
	"testing"

	"cloudshelf/internal/store"
)

func TestOpenLocalMarkdownAndTextIO(t *testing.T) {
	home := tempHome(t)
	s, err := store.Initialize(testMaster)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	app := NewApp()
	app.setStore(s)

	dir := filepath.Join(home, "notes")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	md := filepath.Join(dir, "demo.md")
	content := "# 标题\n\n- 项目一\n- 项目二\n"
	if err := os.WriteFile(md, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	acc, err := app.OpenLocalFile(md)
	if err != nil {
		t.Fatal(err)
	}
	if acc.Provider != "local" || acc.Name != "local/demo.md" || acc.LocalPath != md {
		t.Fatalf("unexpected account: %+v", acc)
	}

	again, err := app.OpenLocalFile(md)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != acc.ID {
		t.Fatalf("same path should return existing account: %d vs %d", again.ID, acc.ID)
	}

	got, err := app.ReadLocalText(acc)
	if err != nil {
		t.Fatal(err)
	}
	if got != content {
		t.Fatalf("read mismatch: %q", got)
	}

	updated := content + "\n## 新章节\n"
	if err := app.WriteLocalText(acc, updated); err != nil {
		t.Fatal(err)
	}
	onDisk, err := os.ReadFile(md)
	if err != nil {
		t.Fatal(err)
	}
	if string(onDisk) != updated {
		t.Fatalf("write mismatch: %q", string(onDisk))
	}

	if _, err := app.OpenLocalFile(filepath.Join(dir, "bad.txt")); err == nil {
		t.Fatal("unsupported extension should be rejected")
	}

	csvPath := filepath.Join(dir, "data.csv")
	if err := os.WriteFile(csvPath, []byte("a,b\n1,2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	csvAcc, err := app.OpenLocalFile(csvPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.ReadLocalText(csvAcc); err == nil {
		t.Fatal("ReadLocalText should reject non-markdown local accounts")
	}
	if err := app.RemoveLocalFile(acc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(md); err != nil {
		t.Fatalf("RemoveLocalFile must not delete the file on disk: %v", err)
	}
}
