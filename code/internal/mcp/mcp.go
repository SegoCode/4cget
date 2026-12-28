// Package mcp implements the stdio tools exposed by 4cget.
package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

const protocolVersion = "2025-11-25"

// Call is a validated request for one pass over a thread.
type Call struct {
	Name, URL, Output string
	Sleep             int
}

type object map[string]any

func listTools() object {
	url := object{"type": "string", "description": "HTTPS thread URL on boards.4chan.org"}
	schema := func(properties object) object {
		return object{"type": "object", "properties": properties, "required": []string{"url"}, "additionalProperties": false}
	}
	return object{"tools": []object{
		{
			"name":        "list_thread_media",
			"description": "List unique media URLs in a 4chan thread without downloading files.",
			"inputSchema": schema(object{"url": url}),
			"annotations": object{"readOnlyHint": true},
		},
		{
			"name":        "download_thread",
			"description": "Download a 4chan thread once into output/board/thread. Skip existing files.",
			"inputSchema": schema(object{
				"url":    url,
				"output": object{"type": "string", "minLength": 1, "default": ".", "description": "Local output root, relative to the server or absolute"},
				"sleep":  object{"type": "integer", "minimum": 0, "maximum": 3600, "default": 0, "description": "Seconds between downloads; 0 downloads concurrently"},
			}),
		},
	}}
}

func parseCall(name string, args map[string]json.RawMessage) (Call, error) {
	call := Call{Name: name, Output: "."}
	for key, value := range args {
		switch {
		case key == "url":
			if json.Unmarshal(value, &call.URL) != nil {
				return call, fmt.Errorf("url must be a string")
			}
		case name == "download_thread" && key == "output":
			if value[0] != '"' || json.Unmarshal(value, &call.Output) != nil || call.Output == "" {
				return call, fmt.Errorf("output must be a non-empty string")
			}
		case name == "download_thread" && key == "sleep":
			if value[0] == 'n' || json.Unmarshal(value, &call.Sleep) != nil || call.Sleep < 0 || call.Sleep > 3600 {
				return call, fmt.Errorf("sleep must be an integer between 0 and 3600 seconds")
			}
		default:
			return call, fmt.Errorf("unexpected argument: %s", key)
		}
	}
	if call.URL == "" {
		return call, fmt.Errorf("url is required")
	}
	return call, nil
}

func toolResult(data any, err error) object {
	result := object{"isError": err != nil}
	var text string
	if data != nil {
		b, marshalErr := json.Marshal(data)
		if marshalErr != nil {
			return toolResult(nil, marshalErr)
		}
		text = string(b)
		result["structuredContent"] = json.RawMessage(b)
	} else {
		text = err.Error()
	}
	result["content"] = []object{{"type": "text", "text": text}}
	return result
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

func rpcError(id json.RawMessage, code int, message string) object {
	return object{"jsonrpc": "2.0", "id": id, "error": object{"code": code, "message": message}}
}

func respond(line []byte, version string, run func(Call) (any, error)) object {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		if _, syntax := err.(*json.SyntaxError); syntax {
			return rpcError(nil, -32700, "Parse error")
		}
		return rpcError(nil, -32600, "Invalid request")
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return rpcError(nil, -32600, "Invalid request")
	}
	if req.ID == nil {
		// Notifications, including notifications/initialized, never have a reply.
		return nil
	}
	if req.ID[0] != '"' && req.ID[0] != '-' && (req.ID[0] < '0' || req.ID[0] > '9') {
		return rpcError(nil, -32600, "Invalid request ID")
	}

	var result object
	switch req.Method {
	case "initialize":
		var params struct{ ProtocolVersion string }
		if json.Unmarshal(req.Params, &params) != nil || params.ProtocolVersion == "" {
			return rpcError(req.ID, -32602, "Expected protocolVersion")
		}
		switch params.ProtocolVersion {
		case "2024-11-05", "2025-03-26", "2025-06-18", protocolVersion:
		default:
			params.ProtocolVersion = protocolVersion
		}
		result = object{
			"protocolVersion": params.ProtocolVersion,
			"capabilities":    object{"tools": object{}},
			"serverInfo":      object{"name": "4cget", "version": version},
		}
	case "ping":
		result = object{}
	case "tools/list":
		result = listTools()
	case "tools/call":
		var params struct {
			Name      string
			Arguments map[string]json.RawMessage
		}
		if json.Unmarshal(req.Params, &params) != nil || params.Name == "" {
			return rpcError(req.ID, -32602, "Invalid tool call")
		}
		if params.Name != "list_thread_media" && params.Name != "download_thread" {
			return rpcError(req.ID, -32602, "Unknown tool: "+params.Name)
		}
		call, err := parseCall(params.Name, params.Arguments)
		if err != nil {
			result = toolResult(nil, err)
		} else {
			result = toolResult(run(call))
		}
	default:
		return rpcError(req.ID, -32601, "Method not found")
	}
	return object{"jsonrpc": "2.0", "id": req.ID, "result": result}
}

// Serve reads one JSON-RPC message per line and stops when the client closes stdin.
func Serve(in io.Reader, out io.Writer, version string, run func(Call) (any, error)) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(nil, 1024*1024)
	enc := json.NewEncoder(out)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		if reply := respond(line, version, run); reply != nil {
			if err := enc.Encode(reply); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}
