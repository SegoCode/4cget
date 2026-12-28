package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const exampleURL = "https://boards.4chan.org/wg/thread/8147559/white-wallpaper-thread-sfw"

// Exercise main in a subprocess so os.Exit, stdout and the working directory
// behave like the real CLI. No request, including the update check, leaves it.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "4cget" {
		os.Args = os.Args[1:]
		http.DefaultTransport = &offlineTransport{}
		main()
		return
	}
	os.Exit(m.Run())
}

type offlineTransport struct{ polls int }

func (tr *offlineTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	status, body := 200, ""
	switch r.URL.String() {
	case "https://api.github.com/repos/SegoCode/4cget/releases/latest":
		if os.Args[1] == "--mcp" {
			return nil, fmt.Errorf("unexpected update check")
		}
		body = `{"tag_name":"99.0"}`
	case exampleURL:
		tr.polls++
		if tr.polls == 2 && os.Args[1] == "--monitor" {
			status = 429 // End the monitor loop after one pass.
		}
		body = `<a href="//i.4cdn.org/wg/1.jpg"><a href="//i.4cdn.org/wg/1.jpg"><a href="//i.4cdn.org/wg/2.png">`
	case "https://boards.4chan.org/wg/thread/2":
		body = `<a href="//i.4cdn.org/wg/1.jpg"><a href="//i.4cdn.org/wg/3.png">`
	case "https://boards.4chan.org/wg/thread/3":
		status = 403
	case "https://boards.4chan.org/wg/thread/4":
		body = `<a href="//i.4cdn.org.example.org/wg/1.jpg">`
	case "https://i.4cdn.org/wg/1.jpg", "https://i.4cdn.org/wg/2.png":
		body = r.URL.Path
	case "https://i.4cdn.org/wg/3.png":
		status = 404
	default:
		return nil, fmt.Errorf("unexpected request: %v", r.URL)
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func invoke(t *testing.T, dir, input string, exit int, args ...string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, append([]string{"4cget"}, args...)...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != exit {
		t.Fatalf("%v: %v, output: %s", args, err, out)
	}
	return string(out)
}

func checkFile(t *testing.T, path, want string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil || string(b) != want {
		t.Fatalf("%s: got %q, %v; want %q", path, b, err, want)
	}
}

func TestCLIDownload(t *testing.T) {
	dir := t.TempDir()
	out := invoke(t, dir, "", 0, exampleURL)
	if !strings.Contains(out, "UPDATE AVAILABLE 99.0") || !strings.Contains(out, "DOWNLOAD COMPLETE, 2 FILES") {
		t.Fatal(out)
	}
	checkFile(t, filepath.Join(dir, "wg/8147559/1.jpg"), "/wg/1.jpg")

	start := time.Now()
	out = invoke(t, dir, "", 0, "--sleep", "1", exampleURL, "--o", "my downloads")
	if time.Since(start) < time.Second || !strings.Contains(out, "File downloaded: 2.png") {
		t.Fatal(out)
	}
	root := filepath.Join(dir, "my downloads")
	first := filepath.Join(root, "wg/8147559/1.jpg")
	checkFile(t, first, "/wg/1.jpg")
	if err := os.WriteFile(first, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	out = invoke(t, dir, "", 1, "--monitor", "1", "--o", root, exampleURL)
	if strings.Contains(out, "File downloaded:") || !strings.Contains(out, "Checking for new files") || !strings.Contains(out, "HTTP 429") {
		t.Fatal(out)
	}
	checkFile(t, first, "keep")
	invoke(t, dir, "", 0, "--o="+root, exampleURL)
	checkFile(t, first, "/wg/1.jpg")
}

func TestMCPListAndDownload(t *testing.T) {
	dir := t.TempDir()
	input := `{"jsonrpc":"2.0","id":"init","method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_thread_media","arguments":{"url":"` + exampleURL + `"}}}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"download_thread","arguments":{"url":"` + exampleURL + `","output":"my downloads","sleep":1}}}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"download_thread","arguments":{"url":"` + exampleURL + `","output":"my downloads"}}}`
	out := invoke(t, dir, input, 0, "--mcp")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 4 || !strings.Contains(lines[0], `"protocolVersion":"2025-06-18"`) {
		t.Fatal(out)
	}
	for i, line := range lines[1:] {
		var reply struct {
			ID     int
			Result struct {
				IsError           bool
				StructuredContent struct {
					Board, Thread, OutputDir        string
					TotalFound, Downloaded, Skipped int
					URLs                            []string
				}
			}
		}
		if err := json.Unmarshal([]byte(line), &reply); err != nil {
			t.Fatal(err)
		}
		got := reply.Result.StructuredContent
		if reply.ID != i+1 || reply.Result.IsError || got.Board != "wg" || got.Thread != "8147559" || got.TotalFound != 2 {
			t.Fatal(line)
		}
		switch reply.ID {
		case 1:
			if strings.Join(got.URLs, ",") != "https://i.4cdn.org/wg/1.jpg,https://i.4cdn.org/wg/2.png" {
				t.Fatal(line)
			}
		case 2:
			if got.Downloaded != 2 || got.Skipped != 0 || !filepath.IsAbs(got.OutputDir) {
				t.Fatal(line)
			}
		case 3:
			if got.Downloaded != 0 || got.Skipped != 2 {
				t.Fatal(line)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "wg")); !os.IsNotExist(err) {
		t.Fatal("listing media created a directory")
	}
	checkFile(t, filepath.Join(dir, "my downloads/wg/8147559/2.png"), "/wg/2.png")
}

func TestMCPFailureRecovery(t *testing.T) {
	dir := t.TempDir()
	input := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"download_thread","arguments":{"url":"https://boards.4chan.org/wg/thread/2"}}}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_thread_media","arguments":{"url":"https://boards.4chan.org/wg/thread/3"}}}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"download_thread","arguments":{"url":"https://boards.4chan.org/wg/thread/4"}}}
{"jsonrpc":"2.0","id":4,"method":"ping"}`
	out := invoke(t, dir, input, 0, "--mcp")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 4 || !strings.Contains(lines[0], `"downloaded":1`) || !strings.Contains(lines[0], "HTTP 404") ||
		!strings.Contains(lines[1], "HTTP 403") || !strings.Contains(lines[2], "unexpected media URL") ||
		strings.Count(out, `"isError":true`) != 3 || !strings.Contains(lines[3], `"result":{}`) {
		t.Fatal(out)
	}
	checkFile(t, filepath.Join(dir, "wg/2/1.jpg"), "/wg/1.jpg")
}
