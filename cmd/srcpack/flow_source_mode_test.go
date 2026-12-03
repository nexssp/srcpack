package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	sourceModeFixtureRepo = "nexssp/srcpack-source-mode-fixture"
	sourceModeFixtureFile = "source.go"
	sourceModeFixtureBody = "SOURCE_MODE_LOCAL_FIXTURE_SENTINEL"
)

func TestRunEntrypointConfigOnlyLocalSourceMode(t *testing.T) {
	root, checkout, selector := sourceModeWorkspace(t, "local")
	t.Chdir(root)

	handled, err := runEntrypoint(t.Context(), []string{
		"pack", "--target", selector, "--profile", "source", "--json", "--output", "local.json", "--no-copy", "--quiet",
	})
	if !handled {
		t.Fatal("pack must run through the CLI/NFlow entrypoint")
	}
	if err != nil {
		t.Fatalf("pack with config-only source_mode=local: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(root, "local.json"))
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Content       string `json:"content"`
		RemoteSources []struct {
			SourceMode    string `json:"source_mode"`
			RequestedMode string `json:"requested_mode"`
			LocalPath     string `json:"local_path"`
		} `json:"remote_sources"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("decode CLI JSON output: %v\n%s", err, data)
	}
	if !strings.Contains(result.Content, sourceModeFixtureBody) {
		t.Fatalf("local checkout content missing from output: %s", result.Content)
	}
	if len(result.RemoteSources) != 1 {
		t.Fatalf("remote_sources = %#v, want one source", result.RemoteSources)
	}
	source := result.RemoteSources[0]
	if source.SourceMode != "local" || source.RequestedMode != "local" {
		t.Fatalf("source provenance = %+v, want actual and requested mode local", source)
	}
	if source.LocalPath != checkout {
		t.Fatalf("local_path = %q, want checkout %q", source.LocalPath, checkout)
	}
}

func TestRunEntrypointConfigOnlyRemoteSourceModeDoesNotUseMatchingCheckout(t *testing.T) {
	root, _, selector := sourceModeWorkspace(t, "remote")
	t.Chdir(root)
	proxyURL, requests := startRejectingHTTPSProxy(t)
	t.Setenv("HTTPS_PROXY", proxyURL)
	t.Setenv("https_proxy", proxyURL)
	t.Setenv("HTTP_PROXY", proxyURL)
	t.Setenv("http_proxy", proxyURL)
	t.Setenv("ALL_PROXY", "")
	t.Setenv("all_proxy", "")
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")

	handled, err := runEntrypoint(t.Context(), []string{
		"pack", "--target", selector, "--profile", "source", "--output", "remote.md", "--no-copy", "--quiet",
	})
	if !handled {
		t.Fatal("pack must run through the CLI/NFlow entrypoint")
	}
	if err == nil {
		t.Fatal("config-only source_mode=remote unexpectedly used the matching local checkout")
	}
	if !strings.Contains(err.Error(), "fetch remote source") {
		t.Fatalf("error = %v, want remote fetch failure from the rejecting proxy", err)
	}

	select {
	case request := <-requests:
		if !strings.HasPrefix(request, "CONNECT github.com:443 ") {
			t.Fatalf("proxy request = %q, want GitHub HTTPS CONNECT", request)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("remote source mode did not attempt a GitHub HTTPS request through the local proxy")
	}
	if _, statErr := os.Stat(filepath.Join(root, "remote.md")); !os.IsNotExist(statErr) {
		t.Fatalf("remote output stat error = %v, want no output after rejected fetch", statErr)
	}
}

func TestRunEntrypointRejectsExplicitEmptySourceMode(t *testing.T) {
	root, _, selector := sourceModeWorkspace(t, "local")
	t.Chdir(root)

	handled, err := runEntrypoint(t.Context(), []string{
		"pack", "--target", selector, "--source-mode=", "--no-copy", "--quiet",
	})
	if !handled {
		t.Fatal("pack must run through the CLI/NFlow entrypoint")
	}
	if err == nil || (!strings.Contains(err.Error(), "source_mode must be auto, local, or remote") && !strings.Contains(err.Error(), "source-mode")) {
		t.Fatalf("explicit empty source mode was not rejected: %v", err)
	}
}

func sourceModeWorkspace(t *testing.T, mode string) (root, checkout, selector string) {
	t.Helper()
	root = t.TempDir()
	checkout = filepath.Join(root, "srcpack-source-mode-fixture")
	if err := os.Mkdir(checkout, 0o700); err != nil {
		t.Fatal(err)
	}
	config := fmt.Sprintf("source_mode: %s\n", mode)
	if err := os.WriteFile(filepath.Join(root, "nexss.srcpack.yml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(checkout, sourceModeFixtureFile), []byte("package fixture\n\nconst SourceModeFixture = \""+sourceModeFixtureBody+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sourceModeGit(t, checkout, "init", "-q")
	sourceModeGit(t, checkout, "config", "user.name", "srcpack test")
	sourceModeGit(t, checkout, "config", "user.email", "srcpack@example.invalid")
	sourceModeGit(t, checkout, "remote", "add", "origin", "https://github.com/"+sourceModeFixtureRepo+".git")
	sourceModeGit(t, checkout, "add", sourceModeFixtureFile)
	sourceModeGit(t, checkout, "commit", "-q", "-m", "source mode fixture")
	return root, checkout, "github:" + sourceModeFixtureRepo + "//" + sourceModeFixtureFile
}

func sourceModeGit(t *testing.T, root string, args ...string) {
	t.Helper()
	commandArgs := append([]string{"-C", root}, args...)
	output, err := exec.CommandContext(t.Context(), "git", commandArgs...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, output)
	}
}

func startRejectingHTTPSProxy(t *testing.T) (string, <-chan string) {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan string, 8)
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			connection, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
				reader := bufio.NewReader(conn)
				request, readErr := reader.ReadString('\n')
				if readErr != nil {
					return
				}
				select {
				case requests <- strings.TrimSpace(request):
				default:
				}
				for {
					line, headerErr := reader.ReadString('\n')
					if headerErr != nil || line == "\r\n" || line == "\n" {
						break
					}
				}
				_, _ = io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			}(connection)
		}
	}()
	return "http://" + listener.Addr().String(), requests
}
