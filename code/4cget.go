package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SegoCode/4cget/internal/mcp"
)

var version = "0.0"

var cloudflareHintOnce sync.Once

// SiteInfo holds the URL pattern, regex for image extraction, and an ID.
type SiteInfo struct {
	ID    string
	URL   string
	ImgRE *regexp.Regexp
}

// Initialize the site info map with URL patterns and corresponding regex.
var siteInfoMap = map[string]SiteInfo{
	"4chan": {
		ID:    "4chan",
		URL:   "https://boards.4chan.org",
		ImgRE: regexp.MustCompile(`<a[^>]+href="(//i\.4cdn\.org[^"]+)"`),
	},
}

type thread struct {
	url, board, id, siteID string
}

func parseThread(raw string) (thread, error) {
	u, err := url.ParseRequestURI(raw)
	if err != nil {
		return thread{}, fmt.Errorf("URL NOT VALID (Example: https://boards.4channel.org/w/thread/.../...)")
	}
	for _, site := range siteInfoMap {
		base, err := url.Parse(site.URL)
		if err != nil || u.Host != base.Host {
			continue
		}
		parts := strings.SplitN(raw, "/", 7)
		if len(parts) < 6 || parts[3] == "" || parts[5] == "" {
			return thread{}, fmt.Errorf("expected /<board>/thread/<id>")
		}
		return thread{raw, parts[3], parts[5], site.ID}, nil
	}
	return thread{}, fmt.Errorf("Unsupported site")
}

func (t thread) createFolder(output string) (root, dir string, err error) {
	root, err = filepath.Abs(output)
	if err != nil {
		return "", "", fmt.Errorf("Invalid output folder: %w", err)
	}
	dir = filepath.Join(root, t.board, t.id)
	if err := os.MkdirAll(dir, os.ModePerm); err != nil {
		return "", "", fmt.Errorf("Error creating output folder: %w", err)
	}
	return root, dir, nil
}

type httpError struct {
	status int
	url    string
}

func (e httpError) Error() string {
	message := fmt.Sprintf("Received HTTP %d for %s", e.status, e.url)
	if e.status == 403 || e.status == 429 {
		return message + " (possible Cloudflare challenge or rate limit)"
	}
	return message
}

func printCLIError(err error) {
	if e, ok := err.(httpError); ok && (e.status == 403 || e.status == 429) {
		printCloudflareHint(e.status)
		return
	}
	fmt.Println("[!]", err)
}

func (t thread) listMedia(client *http.Client, requireOK bool) ([]string, error) {
	resp, err := client.Get(t.url)
	if err != nil {
		return nil, fmt.Errorf("Error fetching URL: %w", err)
	}
	defer resp.Body.Close()
	// The CLI historically scans non-200 pages except for access challenges.
	if resp.StatusCode == 403 || resp.StatusCode == 429 || (requireOK && resp.StatusCode != 200) {
		return nil, httpError{resp.StatusCode, t.url}
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("Error reading thread: %w", err)
	}
	return findImages(string(body), t.siteID), nil
}

func findImages(html, siteID string) []string {
	matches := siteInfoMap[siteID].ImgRE.FindAllStringSubmatch(html, -1)
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		out = append(out, "https:"+match[1])
	}
	return unique(out)
}

// unique removes duplicate strings from a slice.
func unique(input []string) []string {
	u := make(map[string]bool)
	uniqueList := input[:0]
	for _, val := range input {
		if _, ok := u[val]; !ok {
			u[val] = true
			uniqueList = append(uniqueList, val)
		}
	}
	return uniqueList
}

func printCloudflareHint(status int) {
	cloudflareHintOnce.Do(func() {
		fmt.Printf("[!] HTTP %d — Cloudflare is blocking this IP (low trust score).\n", status)
		fmt.Println("[!] It is requiring a browser challenge. Open the thread in your browser,")
		fmt.Println("[!] generate some traffic, then retry so the IP score can recover.")
		if status == 429 {
			fmt.Println("[!] Consider using the --sleep flag to add delays between downloads.")
		}
	})
}

type downloadJob struct {
	client       *http.Client
	dir          string
	delay        time.Duration
	skipExisting bool
	verbose      bool
}

func (job downloadJob) downloadFile(src, path string) (int64, error) {
	resp, err := job.client.Get(src)
	if err != nil {
		return 0, fmt.Errorf("Error downloading file: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, httpError{resp.StatusCode, src}
	}

	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if job.skipExisting {
		flags = os.O_WRONLY | os.O_CREATE | os.O_EXCL
	}
	img, err := os.OpenFile(path, flags, 0666)
	if err != nil {
		if job.skipExisting && os.IsExist(err) {
			return 0, os.ErrExist
		}
		return 0, fmt.Errorf("Error creating file: %w", err)
	}
	n, err := io.Copy(img, resp.Body)
	if closeErr := img.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		if job.skipExisting {
			os.Remove(path) // A partial file must not be skipped on the next pass.
		}
		return 0, fmt.Errorf("Error copying response body: %w", err)
	}
	return n, nil
}

func printDownloaded(name string, n int64) {
	size := float64(n)
	units := [...]string{"B", "KB", "MB", "GB", "TB"}
	i := 0
	for size >= 1024 && i < len(units)-1 {
		size /= 1024
		i++
	}
	fmt.Printf("File downloaded: %s - Size: %.2f %s\n", name, size, units[i])
}

func (job downloadJob) download(urls []string) (downloaded, skipped int, failures []string) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	failures = []string{}
	save := func(src, path string) {
		defer wg.Done()
		name := filepath.Base(path)
		n, err := job.downloadFile(src, path)
		mu.Lock()
		defer mu.Unlock()
		switch err {
		case os.ErrExist:
			skipped++
		case nil:
			downloaded++
			if job.verbose {
				printDownloaded(name, n)
			}
		default:
			if job.verbose {
				printCLIError(err)
			} else {
				failures = append(failures, name+": "+err.Error())
			}
		}
	}

	started := 0
	for _, src := range urls {
		path := filepath.Join(job.dir, filepath.Base(src))
		if job.skipExisting {
			if _, err := os.Stat(path); err == nil {
				continue
			}
		}
		wg.Add(1)
		if job.delay > 0 {
			if started > 0 {
				time.Sleep(job.delay)
			}
			save(src, path)
		} else {
			go save(src, path)
		}
		started++
	}
	wg.Wait()
	return downloaded, skipped + len(urls) - started, failures
}

// checkForUpdates checks the latest release from GitHub and compares it with the current version.
func checkForUpdates() (latestVersion string, updateAvailable bool) {
	fail := func() (string, bool) {
		fmt.Println("[!] Error checking for updates: check manually at https://github.com/SegoCode/4cget/releases/latest")
		return "", false
	}

	apiURL := "https://api.github.com/repos/SegoCode/4cget/releases/latest"
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(apiURL)
	if err != nil {
		return fail()
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return fail()
	}

	var release struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return fail()
	}

	latestVersion = strings.TrimPrefix(release.TagName, "v")
	latestParts := strings.Split(latestVersion, ".")
	currentParts := strings.Split(version, ".")
	for i := 0; i < len(latestParts) || i < len(currentParts); i++ {
		var latestPart, currentPart int
		var err error
		if i < len(latestParts) {
			latestPart, err = strconv.Atoi(latestParts[i])
			if err != nil {
				return fail()
			}
		}
		if i < len(currentParts) {
			currentPart, err = strconv.Atoi(currentParts[i])
			if err != nil {
				return fail()
			}
		}
		if latestPart != currentPart {
			return latestVersion, latestPart > currentPart
		}
	}
	return latestVersion, false
}

// displayHelp shows the help message with explanations and examples.
func displayHelp() {
	fmt.Print(`
4cget - A tool to download images from 4chan threads.

Usage:
  4cget [options] <thread_url>
  4cget --mcp

Options:
  --help                 Display this help message.
  --version              Display the installed version.
  --mcp                  Run the local MCP server over stdin/stdout (use alone).
  --monitor <seconds>    Enable monitor mode with interval in seconds.
                         The program will check for new images every specified interval.
  --sleep <seconds>      Sleep duration in seconds between downloads.
                         Useful to avoid getting rate-limited by the server.
                         Cannot be combined with --monitor.
  --o <folder>           Root folder for the board/thread download structure.

Examples:

  Basic usage:
    4cget https://boards.4chan.org/w/thread/123456

  Enable monitor mode with a 60-second interval:
    4cget --monitor 60 https://boards.4chan.org/w/thread/123456

  Add delay between downloads to prevent rate-limiting:
    4cget --sleep 2 https://boards.4chan.org/w/thread/123456

  Select the output root:
    4cget https://boards.4chan.org/w/thread/123456 --o ./downloads

  Combine output with monitor mode:
    4cget --o ./downloads --monitor 60 https://boards.4chan.org/w/thread/123456

Note:
  - Ensure that all flags are prefixed with '--'.
  - Flags can appear before or after the thread URL.
  - The thread URL must be a valid URL from a supported site.
  - Use '--sleep' to add delays between downloads to avoid getting rate-limited (HTTP 429 errors).
`)
}

var mediaURL = regexp.MustCompile(`^https://i\.4cdn\.org/[a-z0-9]+/[0-9]+\.[a-zA-Z0-9]+$`)
var threadURL = regexp.MustCompile(`^https://boards\.4chan\.org/[a-z0-9]+/thread/[0-9]+(/[^/?#]*)?/?$`)

func callTool(call mcp.Call) (any, error) {
	raw, _, _ := strings.Cut(call.URL, "#")
	raw, _, _ = strings.Cut(raw, "?")
	if !threadURL.MatchString(raw) {
		return nil, fmt.Errorf("expected https://boards.4chan.org/<board>/thread/<id>[/slug]")
	}
	t, err := parseThread(raw)
	if err != nil {
		return nil, err
	}

	client := &http.Client{
		Timeout: 60 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	urls, err := t.listMedia(client, true)
	if err != nil {
		return nil, err
	}
	for _, src := range urls {
		if !mediaURL.MatchString(src) {
			return nil, fmt.Errorf("unexpected media URL in thread")
		}
	}

	result := map[string]any{"board": t.board, "thread": t.id, "totalFound": len(urls)}
	if call.Name == "list_thread_media" {
		result["urls"] = urls
		return result, nil
	}

	_, dir, err := t.createFolder(call.Output)
	if err != nil {
		return nil, err
	}
	job := downloadJob{client: client, dir: dir, delay: time.Duration(call.Sleep) * time.Second, skipExisting: true}
	downloaded, skipped, failures := job.download(urls)
	result["outputDir"] = dir
	result["downloaded"] = downloaded
	result["skipped"] = skipped
	result["errors"] = failures
	if len(failures) > 0 {
		return result, fmt.Errorf("%d downloads failed", len(failures))
	}
	return result, nil
}

func main() {
	for _, arg := range os.Args[1:] {
		if arg == "--version" || arg == "--version=true" {
			fmt.Printf("4cget %s\n", version)
			return
		}
	}

	// Define command-line flags
	fs := flag.NewFlagSet(os.Args[0], flag.ExitOnError)
	helpFlag := fs.Bool("help", false, "Display this help message")
	versionFlag := fs.Bool("version", false, "Display the installed version")
	mcpFlag := fs.Bool("mcp", false, "Run the local MCP server over stdio")
	monitorIntervalFlag := fs.Int("monitor", 0, "Enable monitor mode with interval in seconds")
	sleepFlag := fs.Int("sleep", 0, "Sleep duration in seconds between downloads")
	outputFlag := fs.String("o", ".", "Root output folder")

	// Collect flags separately so they can appear before or after the thread URL.
	var flagArgs []string
	var args []string
	for i := 1; i < len(os.Args); i++ {
		arg := os.Args[i]
		if arg == "--" {
			args = append(args, os.Args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "--") {
			flagArgs = append(flagArgs, arg)
			if arg != "--help" && arg != "--version" && arg != "--mcp" && !strings.Contains(arg, "=") {
				if i+1 >= len(os.Args) {
					fmt.Printf("Flag %s requires a value.\n", arg)
					os.Exit(1)
				}
				i++
				flagArgs = append(flagArgs, os.Args[i])
			}
			continue
		}
		if strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") {
			fmt.Printf("Invalid flag: %s. Flags must start with '--'.\n", arg)
			os.Exit(1)
		}
		args = append(args, arg)
	}
	fs.Parse(flagArgs)
	if *versionFlag {
		fmt.Printf("4cget %s\n", version)
		return
	}

	// If --help is provided, display help message and exit
	if *helpFlag {
		displayHelp()
		return
	}

	if *mcpFlag {
		if len(os.Args) != 2 {
			fmt.Fprintln(os.Stderr, "--mcp must be used alone.")
			os.Exit(1)
		}
		if err := mcp.Serve(os.Stdin, os.Stdout, version, callTool); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	// Input URL validation
	if len(args) < 1 {
		fmt.Println("[!] USAGE: 4cget [options] <thread_url>")
		fmt.Println("Use '--help' to see available options.")
		os.Exit(1)
	}
	inputUrl := args[0]

	monitorMode := *monitorIntervalFlag > 0
	secondsIteration := *monitorIntervalFlag
	sleepDuration := *sleepFlag
	if monitorMode && sleepDuration > 0 {
		fmt.Println("[!] --monitor and --sleep cannot be used together.")
		os.Exit(1)
	}

	t, err := parseThread(inputUrl)
	if err != nil {
		printCLIError(err)
		os.Exit(1)
	}

	fmt.Print(`
░░██╗██╗░█████╗░░██████╗░███████╗████████╗
░██╔╝██║██╔══██╗██╔════╝░██╔════╝╚══██╔══╝
██╔╝░██║██║░░╚═╝██║░░██╗░█████╗░░░░░██║░░░
███████║██║░░██╗██║░░╚██╗██╔══╝░░░░░██║░░░
╚════██║╚█████╔╝╚██████╔╝███████╗░░░██║░░░
░░░░░╚═╝░╚════╝░░╚═════╝░╚══════╝░░░╚═╝░░░
                    [ github.com/SegoCode ]` + "\n\n")

	// Check for updates before starting the download
	latestVersion, updateAvailable := checkForUpdates()
	if updateAvailable {
		fmt.Printf("[*] UPDATE AVAILABLE %s [*]\n\n", latestVersion)
	}

	fmt.Println("[*] DOWNLOAD STARTED (" + inputUrl + ") [*]\n")
	if monitorMode {
		fmt.Print("[*] MONITOR MODE ENABLED [*]\n\n")
	}

	start := time.Now()
	files := 0

	root, dir, err := t.createFolder(*outputFlag)
	if err != nil {
		printCLIError(err)
		os.Exit(1)
	}
	fmt.Printf("Folder created : %s...\n\n", root)

	job := downloadJob{
		client:       &http.Client{},
		dir:          dir,
		delay:        time.Duration(sleepDuration) * time.Second,
		skipExisting: monitorMode,
		verbose:      true,
	}
	for {
		urls, err := t.listMedia(job.client, false)
		if err != nil {
			printCLIError(err)
			os.Exit(1)
		}
		_, skipped, _ := job.download(urls)
		files += len(urls) - skipped
		if !monitorMode {
			break // Exit main loop
		} else {
			for i := secondsIteration; i > 0; i-- {
				fmt.Printf("Press Ctrl+C to close 4cget\n")
				fmt.Printf("Checking for new files in %v seconds....\n", i)
				time.Sleep(1 * time.Second)
				print("\033[F\033[F")
			}
		}
	}

	fmt.Printf("\n✓ DOWNLOAD COMPLETE, %v FILES IN %v\n", files, time.Since(start))
}
