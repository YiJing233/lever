package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func agentCLIRouteForCall(name string, args object) (method, path string, hasBody bool, ok bool) {
	switch name {
	case "find_chat_context":
		return http.MethodPost, "/context/find", true, true
	case "read_chat_context":
		return http.MethodPost, "/context/read", true, true
	case "read_reference":
		return http.MethodPost, "/context/reference", true, true
	case "memory_read":
		return http.MethodGet, "/memory", false, true
	case "memory_write":
		return http.MethodPost, "/memory/write", true, true
	case "memory_review_utterances":
		return http.MethodPost, "/memory/review/utterances", true, true
	case "memory_suggest":
		return http.MethodPost, "/memory/review/suggest", true, true
	case "work_item_create":
		return http.MethodPost, "/issues/propose", true, true
	case "complete_current_task":
		return http.MethodPost, "/task/complete", false, true
	case "agent_create":
		return http.MethodPost, "/agents", true, true
	case "file_transfer":
		if strings.EqualFold(strings.TrimSpace(str(args["action"])), "list") {
			return http.MethodGet, "/transfer/nodes", false, true
		}
		return http.MethodPost, "/transfer", true, true
	default:
		return "", "", false, false
	}
}

func invokeAgentCLI(ctx context.Context, method, path string, args object, hasBody bool) (string, bool, error) {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("LEVER_AGENT_URL")), "/")
	token := strings.TrimSpace(os.Getenv("LEVER_EXECUTION_TOKEN"))
	if base == "" || token == "" {
		return "", false, errors.New("missing LEVER_AGENT_URL or LEVER_EXECUTION_TOKEN")
	}
	var body io.Reader
	if hasBody {
		payload := args
		if payload == nil {
			payload = object{}
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return "", false, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, body)
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if hasBody {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", false, err
	}
	text := strings.TrimSpace(string(raw))
	if resp.StatusCode >= 400 {
		var errBody struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &errBody) == nil && errBody.Error != "" {
			return errBody.Error, true, nil
		}
		if text == "" {
			text = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return text, true, nil
	}
	return text, false, nil
}

func chatContextReceipt(transport mcp.Transport, input, script string) (string, error) {
	var calls []struct {
		Name      string `json:"name"`
		Arguments object `json:"arguments"`
		Continue  bool   `json:"continue"`
	}
	// References may add tool instructions after the scripted calls.
	if err := json.NewDecoder(strings.NewReader(script)).Decode(&calls); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	names := []string{}
	var toolSchemas []*mcp.Tool
	var session *mcp.ClientSession
	if transport != nil {
		var err error
		session, err = connectFixtureMCP(ctx, transport)
		if err != nil {
			return "", err
		}
		defer session.Close()
		list, err := session.ListTools(ctx, nil)
		if err != nil {
			return "", err
		}
		toolSchemas = list.Tools
		for _, tool := range list.Tools {
			names = append(names, tool.Name)
		}
	}
	results := []object{}
	var cursor any
	for _, call := range calls {
		if call.Continue {
			if call.Arguments == nil {
				call.Arguments = object{}
			}
			call.Arguments["cursor"] = cursor
		}
		var text string
		var isErr bool
		if method, path, hasBody, ok := agentCLIRouteForCall(call.Name, call.Arguments); ok {
			var err error
			text, isErr, err = invokeAgentCLI(ctx, method, path, call.Arguments, hasBody)
			if err != nil {
				return "", err
			}
		} else {
			if session == nil {
				return "", errors.New("missing Lever MCP server")
			}
			result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: call.Name, Arguments: call.Arguments})
			if err != nil {
				return "", err
			}
			text = result.Content[0].(*mcp.TextContent).Text
			isErr = result.IsError
		}
		if isErr {
			results = append(results, object{"error": text})
			continue
		}
		var page object
		if err := json.Unmarshal([]byte(text), &page); err != nil {
			return "", err
		}
		cursor = page["nextCursor"]
		results = append(results, object{"body": json.RawMessage(text), "bytes": len(text)})
	}
	raw, err := json.Marshal(object{"input": input, "tools": names, "toolSchemas": toolSchemas, "results": results})
	return "context:" + string(raw), err
}
