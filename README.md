# 4cget

<img  src="https://raw.githubusercontent.com/SegoCode/4cget/main/media/demo1.3.gif">

<p align="center">
  <a href="#about">About</a> •
  <a href="#features">Features</a> •
  <a href="#quick-start--information">Quick Start & Information</a> •
  <a href="#mcp">MCP</a> •
  <a href="#download">Download</a> 
</p>

## About
[![Top language](https://img.shields.io/github/languages/top/SegoCode/4cget?style=flat-square)](https://github.com/SegoCode/4cget)
[![Repository size](https://img.shields.io/github/repo-size/SegoCode/4cget?style=flat-square&label=repo%20size)](https://github.com/SegoCode/4cget)
[![Commit activity per year](https://img.shields.io/github/commit-activity/y/SegoCode/4cget?style=flat-square&label=commits)](https://github.com/SegoCode/4cget/graphs/commit-activity)
[![GitHub downloads](https://img.shields.io/github/downloads/SegoCode/4cget/total?style=flat-square&label=downloads)](https://github.com/SegoCode/4cget/releases)
[![AI: Lightly Assisted](https://img.shields.io/badge/AI-Lightly%20Assisted-007ec6?style=flat-square)](https://github.com/SegoCode/4cget)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue?style=flat-square)](https://github.com/SegoCode/4cget/blob/main/LICENSE)
[![Bitcoin BTC](https://img.shields.io/badge/buy_me_a_coffee-BTC-F7931A?style=flat-square&logo=bitcoin&logoColor=white)](https://github.com/SegoCode/SegoCode/discussions/2)

Easy to use, simply and fast 4chan thread media downloader. Simple, easy and functional.

## Features

- Portable, single executable
- Customizable monitor mode and intervals
- Configurable output root
- Optional local MCP server for AI agents
- Standard library only

## Quick Start & Information

4cget organizes downloaded files by board and thread. By default, it creates this structure in the current directory:

```shell
current-directory/
└── board/
    └── thread/
        └── files
```

run from source code (Golang installation required).

```shell
git clone https://github.com/SegoCode/4cget
cd 4cget\code
go run 4cget.go https://boards.4channel.org/w/thread/...
```
Or better [donwload a binary](https://github.com/SegoCode/4cget/releases).

### Available Parameters

`4cget` provides various parameters to customize its behavior. Below are detailed examples and explanations for each available option:

#### Basic Usage

Download all images from a thread:

```shell
4cget https://boards.4channel.org/w/thread/...
```

#### Enable Monitor Mode

Use the `--monitor` flag to enable monitor mode, which checks for new files every specified number of seconds:

```shell
4cget https://boards.4channel.org/w/thread/... --monitor 10
```

*In this example, `4cget` will check every 10 seconds for new images.*

####  Add Delay Between Downloads

Use the `--sleep` flag to add a delay between downloads (useful to avoid rate-limiting):

```shell
4cget https://boards.4channel.org/w/thread/... --sleep 2
```

*This adds a 2-second delay between each download.*

#### Select the Output Folder

Use `--o <folder>` to set the root of the download structure. 4cget accepts relative and absolute paths, creates missing directories, and keeps the `board/thread` hierarchy below the selected root.

```shell
4cget https://boards.4chan.org/w/thread/... --o ./downloads
4cget --o /media/4chan https://boards.4chan.org/w/thread/...
```

`--o` can appear before or after the thread URL and can be combined with `--sleep` or `--monitor`:

```shell
4cget --sleep 2 https://boards.4chan.org/w/thread/... --o ./downloads
4cget --o ./downloads --monitor 60 https://boards.4chan.org/w/thread/...
```

The first command creates:

```shell
downloads/
└── w/
    └── thread-id/
        └── files
```

#### Display Help Message

Use the `--help` flag to display the help message with all available options:

```shell
4cget --help
```

#### Display Version

Use `--version` to print the installed version without making network requests:

```shell
4cget --version
```

Release binaries print their release tag, for example `4cget 1.7`. Local builds use `4cget 0.0` unless the build injects a version through Go linker flags.

> [!NOTE]
> All flags use the `--` prefix. For example, use `--o` instead of `-o`. `--monitor` and `--sleep` cannot be combined.


## MCP

Run `4cget --mcp` **instead of** passing a thread URL to let an MCP client start the same binary over stdio. No background service, port or API key is needed. The server does not check for updates. Without `--mcp`, the CLI works as usual.

### Install with your AI agent

Copy this into an agent that can install local tools and configure MCP:

```text
Install 4cget as a local stdio MCP server for this agent.

1. Detect my OS and CPU. Find the latest stable release at
   https://github.com/SegoCode/4cget/releases/latest and select its matching
   asset: 4cget-<os>-<arch> (.exe on Windows). macOS is darwin, x86_64 is
   amd64 and Apple Silicon/aarch64 is arm64. Stop if there is no match.
2. Download only that release asset from SegoCode/4cget to a temporary folder.
   Verify its SHA-256 against the release digest when available. Stop on mismatch.
   Make it executable on macOS/Linux. Run --version and --help. If the version
   does not match the tag or --help does not list --mcp, stop and tell me.
3. Install it as 4cget (4cget.exe on Windows) in a persistent user-owned bin
   directory without elevated privileges. Use this agent's native MCP settings
   to add or update only the server named "4cget". Use stdio, the absolute
   executable path as command, and ["--mcp"] as args. Preserve other settings.
4. Reload MCP if supported, or tell me how to restart. Verify tools/list exposes
   list_thread_media and download_thread. Report the version and installed path.
   Do not download any thread media during setup.
```

### Manual configuration

For clients that use `mcpServers`, merge this entry into your configuration. Replace the example path with the absolute path to your [downloaded binary](#download).

```json
{
  "mcpServers": {
    "4cget": {
      "command": "/absolute/path/to/4cget",
      "args": ["--mcp"]
    }
  }
}
```

### Tools

- `list_thread_media` takes `url` and returns `board`, `thread`, `totalFound` and the unique media `urls`. It does not write files.
- `download_thread` takes `url`, optional `output` (like `--o`, defaults to the server's working directory) and optional `sleep` (0–3600 whole seconds between files, 0 for parallel downloads). It runs once, skips existing files and reports `outputDir`, `totalFound`, `downloaded`, `skipped` and `errors`. A partial failure returns the counts with `isError: true`. Continuous monitoring stays in the CLI.

Example prompt:

```text
List the media in https://boards.4chan.org/wg/thread/8147559/white-wallpaper-thread-sfw
with 4cget. Tell me how many files you found and ask before downloading them.
If I approve, use download_thread with my Downloads folder as output and sleep set to 1.
```

## Download

Latest binaries:

- Windows x64 https://github.com/SegoCode/4cget/releases/latest/download/4cget-windows-amd64.exe
- macOS Apple Silicon https://github.com/SegoCode/4cget/releases/latest/download/4cget-darwin-arm64
- Linux x64 https://github.com/SegoCode/4cget/releases/latest/download/4cget-linux-amd64

All platforms: https://github.com/SegoCode/4cget/releases/latest

---
<p align="center"><a href="https://github.com/SegoCode/4cget/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=SegoCode/4cget" />
</a></p>
