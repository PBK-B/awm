package workspace

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLockEntryLocalSourcePathIsOptional(t *testing.T) {
	entry := LockEntry{URL: "git@example.com:org/xxx.git", Path: ".agents/workspace/xxx"}
	b, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "local_source_path") {
		t.Fatalf("empty local_source_path should be omitted: %s", b)
	}

	entry.LocalSourcePath = "/abs/xxx"
	b, err = json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"local_source_path":"/abs/xxx"`) {
		t.Fatalf("local_source_path missing: %s", b)
	}
}
