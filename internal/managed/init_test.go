package managed

import (
	"os"
	"testing"
)

func TestRollback(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	policy := dir + "/config"
	if err := os.WriteFile(policy, []byte(`version: 3
cloud:
  token: {env: UNUSED}
mcp:
  token: {file: missing}
  servers:
    docs: {address: 127.0.0.1:8101, tools: [lookup]}
`), 0600); err != nil {
		t.Fatal(err)
	}
	if Init(t.Context(), policy, false, "") == nil {
		t.Fatal("missing explicit override accepted")
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatal("partial state left behind")
	}
	other := t.TempDir()
	if err = os.Symlink(other, dir+"/agent-proxy"); err != nil {
		t.Fatal(err)
	}
	if Init(t.Context(), policy, false, "") == nil {
		t.Fatal("accepted symlink")
	}
	files, err = os.ReadDir(other)
	if err != nil || len(files) != 0 {
		t.Fatal("modified unrelated state")
	}
}
