package server

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// omixor-mcp(本機用戶端工具,不進 server 映像)要編得過:cd server && go build ./cmd/omixor-mcp
func TestOmixorMCPBuilds(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	out, err := exec.Command("go", "build", "-o", filepath.Join(t.TempDir(), "omixor-mcp"), "./cmd/omixor-mcp").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
