package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func buildBinary(t *testing.T) string {
	t.Helper()
	name := "jobboss2-mcp"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binary := filepath.Join(t.TempDir(), name)
	build := exec.Command("go", "build", "-o", binary, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, output)
	}
	return binary
}

func TestServesToolsOverStdio(t *testing.T) {
	binary := buildBinary(t)
	command := exec.Command(binary)
	command.Env = append(os.Environ(), "JOBBOSS2_ACCESS_TOKEN=test-token", "JOBBOSS2_ENABLE_UNDOCUMENTED=true")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "smoke-test", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: command}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()

	initialize := session.InitializeResult()
	if initialize.ServerInfo.Name != "jobboss2-mcp" || !strings.Contains(initialize.Instructions, "me/capabilities") {
		t.Errorf("initialize result = %+v", initialize)
	}
	if initialize.Capabilities.Tools == nil {
		t.Error("server does not advertise tools")
	}
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 16 {
		t.Errorf("tools = %d, want 16", len(tools.Tools))
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "jobboss2_describe_resource",
		Arguments: map[string]any{"resource": "customers", "operation": "get"},
	})
	if err != nil || result.IsError {
		t.Fatalf("describe = %+v, %v", result, err)
	}
}

func TestReportsConfigurationErrors(t *testing.T) {
	binary := buildBinary(t)
	command := exec.Command(binary)
	command.Env = []string{"JOBBOSS2_CLIENT_ID=id"}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	err := command.Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("exit = %v, want status 1", err)
	}
	if got := stderr.String(); got != "jobboss2-mcp: JOBBOSS2_CLIENT_ID and JOBBOSS2_CLIENT_SECRET must be set together\n" {
		t.Errorf("stderr = %q", got)
	}
}
