package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type unreadableFileSystem struct {
	FileSystem
	name string
}

func (f unreadableFileSystem) ReadFile(path string) ([]byte, error) {
	if filepath.Base(path) == f.name {
		if _, err := os.Stat(path); err == nil {
			return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrPermission}
		}
	}
	return f.FileSystem.ReadFile(path)
}

// Both files are replaced by the next save, whether or not they could be loaded.
func TestDamagedOrUnreadableAIHistoryIsKept(t *testing.T) {
	files := map[string]struct {
		load, save, readOnly func(*ConfigPersistence) error
	}{
		"ai_usage_history.json": {
			load:     func(c *ConfigPersistence) error { _, err := c.LoadAIUsageHistory(); return err },
			save:     func(c *ConfigPersistence) error { return c.SaveAIUsageHistory(nil) },
			readOnly: func(c *ConfigPersistence) error { _, err := c.LoadAIUsageHistoryReadOnly(); return err },
		},
		"ai_patrol_runs.json": {
			load:     func(c *ConfigPersistence) error { _, err := c.LoadPatrolRunHistory(); return err },
			save:     func(c *ConfigPersistence) error { return c.SavePatrolRunHistory(nil) },
			readOnly: func(c *ConfigPersistence) error { _, err := c.LoadPatrolRunHistoryReadOnly(); return err },
		},
	}
	for name, file := range files {
		for _, unreadable := range []bool{false, true} {
			label := name + " damaged"
			if unreadable {
				label = name + " unreadable"
			}
			t.Run(label, func(t *testing.T) {
				dir := t.TempDir()
				c := NewConfigPersistence(dir)
				if err := c.EnsureConfigDir(); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(dir, name)
				const content = `{"version":1,"events":[{"provider":"cut off`
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
				if unreadable {
					c.SetFileSystem(unreadableFileSystem{FileSystem: c.FileSystemForTest(), name: name})
				}

				_ = file.readOnly(c)
				if kept, _ := filepath.Glob(path + ".corrupt-*"); len(kept) != 0 {
					t.Fatalf("a read-only load moved the file: %v", kept)
				}
				if err := file.load(c); unreadable == (err == nil) {
					t.Fatalf("load error = %v", err)
				}
				if err := file.save(c); err != nil {
					t.Fatal(err)
				}
				kept, _ := filepath.Glob(path + ".corrupt-*")
				if len(kept) != 1 {
					t.Fatalf("file was not kept: %v", kept)
				}
				if data, err := os.ReadFile(kept[0]); err != nil || !strings.Contains(string(data), "cut off") {
					t.Fatalf("kept file = %q, %v", data, err)
				}
			})
		}
	}
}

func TestUnreadableAIFindingsAreKept(t *testing.T) {
	dir := t.TempDir()
	c := NewConfigPersistence(dir)
	if err := c.EnsureConfigDir(); err != nil {
		t.Fatal(err)
	}
	if err := c.SaveAIFindingsWithSuppression(nil, map[string]*AISuppressionRuleRecord{"rule": {ID: "rule"}}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "ai_findings.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	working := c.FileSystemForTest()
	c.SetFileSystem(unreadableFileSystem{FileSystem: working, name: "ai_findings.json"})
	if _, err := c.LoadAIFindings(); err == nil {
		t.Fatal("unreadable findings loaded without an error")
	}
	// The store now starts empty and saves its own, empty set of rules.
	if err := c.SaveAIFindingsWithSuppression(nil, map[string]*AISuppressionRuleRecord{}); err != nil {
		t.Fatal(err)
	}
	kept, _ := filepath.Glob(path + ".corrupt-*")
	if len(kept) != 1 {
		t.Fatalf("findings were not kept: %v", kept)
	}
	if after, err := os.ReadFile(kept[0]); err != nil || string(after) != string(before) {
		t.Fatalf("kept findings differ: %v", err)
	}
}
