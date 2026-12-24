package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/p3rtang/org-mcp/orgmcp/sqlite"
)

type FuncOptions struct {
	DefaultPath string
	Workspace   string
	Logger      *slog.Logger
}

// ResolvePath maps a tool's path argument to the client workspace.
// Empty input keeps the configured default; absolute paths are left
// untouched; relative paths are joined to the workspace when known.
// An empty workspace preserves the historical cwd-relative behavior for
// direct callback use/tests.
func (o FuncOptions) ResolvePath(path string) string {
	if path == "" {
		if o.Workspace != "" && o.DefaultPath != "" && !filepath.IsAbs(o.DefaultPath) {
			return filepath.Join(o.Workspace, o.DefaultPath)
		}
		return o.DefaultPath
	}
	if o.Workspace == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(o.Workspace, path)
}

type ToolFunc func(map[string]any, FuncOptions) ([]any, error)

// Server handles MCP protocol communication over stdio
type Server struct {
	reader    *bufio.Reader
	sender    *MessageSender
	log       *slog.Logger
	state     ServerState
	workspace string

	tools map[string]McpTool
}

// handleSetLoggingLevel handles the setting of logging levels
func (s *Server) handleSetLoggingLevel(id any, params json.RawMessage) {
	var logParams struct {
		Level string `json:"level"`
	}

	if err := json.Unmarshal(params, &logParams); err != nil {
		s.sender.SendError(id, -32602, "Invalid parameters")
		return
	}

	switch logParams.Level {
	case "debug", "info", "warn", "error":
		s.log.Debug(fmt.Sprintf("Logging level set to %s", logParams.Level))
		// Note: Actual logger level adjustment would be implemented here
		s.sender.SendResponse(id, map[string]any{"status": "success"})
	default:
		s.sender.SendError(id, -32602, "Invalid logging level")
	}
}

// ServerState tracks the server state
type ServerState struct {
	Initialized bool
}

// Handler is a function that handles a method request
type Handler func(params json.RawMessage) (any, error)

// NewServer creates a new MCP server rooted at "." (the process
// cwd). Use NewServerWithWorkspace to pin the workspace root —
// the directory relative paths and the default .tasks.org
// resolve against.
func NewServer(reader io.Reader, sender *MessageSender, logger *slog.Logger) *Server {
	return NewServerWithWorkspace(reader, sender, logger, "")
}

// NewServerWithWorkspace creates a new MCP server rooted at the
// given workspace path ("" or "." = process cwd; an initialize-
// reported client workspace overrides "." — see handleInitialize).
func NewServerWithWorkspace(reader io.Reader, sender *MessageSender, logger *slog.Logger, workspace string) *Server {
	if workspace == "" {
		workspace = "."
	}

	return &Server{
		reader: bufio.NewReader(reader),
		sender: sender,
		log:    logger,
		state: ServerState{
			Initialized: false,
		},
		workspace: workspace,
		tools:     map[string]McpTool{},
	}
}

// Run starts the server and begins listening for messages
func (s *Server) Run(ctx context.Context) error {
	for {
		line, err := s.reader.ReadString('\n')

		if err != nil {
			if err == io.EOF {
				s.log.Info("Connection closed")
				return nil
			}
			s.log.Error(fmt.Sprintf("Error reading message: %v\n", err))
			continue
		}

		if len(line) == 0 {
			continue
		}

		s.log.Info(strings.TrimSpace(line))

		var msg JSONRPCMessage
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			s.log.Error(fmt.Sprintf("Error parsing JSON: %v\n", err))
			continue
		}

		s.handleMessage(ctx, msg)
	}
}

func (s *Server) AddTool(tool McpTool) {
	s.tools[tool.GetName()] = tool
}

// handleMessage processes a single message
func (s *Server) handleMessage(ctx context.Context, msg JSONRPCMessage) {
	switch msg.Method {
	case "initialize":
		s.handleInitialize(msg.ID, msg.Params)
	case "initialized":
		s.handleInitialized()
	case "tools/list":
		s.handleListTools(msg.ID, msg.Params)
	case "tools/call":
		s.handleToolCall(ctx, msg.ID, msg.Params)
	case "logging/setLevel":
		s.handleSetLoggingLevel(msg.ID, msg.Params)
	case "ping":
		s.handlePing(msg.ID)
	default:
		if msg.ID != nil {
			s.sender.SendError(msg.ID, -32601, "Method not found")
		}
	}
}

// handleToolCall processes tool call requests
func (s *Server) handleToolCall(ctx context.Context, id any, params json.RawMessage) {
	var toolCall struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}

	if err := json.Unmarshal(params, &toolCall); err != nil {
		s.sender.SendError(id, -32602, fmt.Sprintf("Invalid parameters: %v", err))
		return
	}

	s.log.Debug("Tool call: %s with arguments %v", toolCall.Name, toolCall.Arguments)

	workspace := s.workspace
	if abs, err := filepath.Abs(workspace); err == nil {
		workspace = abs
	}
	default_path := filepath.Join(workspace, ".tasks.org")
	if _, err := os.Stat(default_path); os.IsNotExist(err) {
		markdownPath := filepath.Join(workspace, ".tasks.md")
		if _, mdErr := os.Stat(markdownPath); mdErr == nil {
			default_path = markdownPath
		}
	}

	if tool := s.tools[toolCall.Name]; tool != nil {
		startTime := time.Now()

		resp, error := tool.Execute(ctx, toolCall.Arguments, FuncOptions{DefaultPath: default_path, Workspace: workspace, Logger: s.log})

		if error != nil {
			s.log.Warn(fmt.Sprintf("Tool error: %v", error))
		}

		s.log.Info(fmt.Sprintf("Tool executed in %v, response: %v", time.Since(startTime), resp))

		if error != nil {
			s.sender.SendError(id, -32000, fmt.Sprintf("Tool error: %v", error))
		} else {
			s.sender.SendMcpContent(id, resp)
		}

		return
	}

	s.log.Warn(fmt.Sprintf("Unknown tool: %s", toolCall.Name))
	s.sender.SendError(id, -32601, fmt.Sprintf("Unknown tool: %s", toolCall.Name))
}

// handleInitialize handles the initialize request
func (s *Server) handleInitialize(id any, params json.RawMessage) {
	s.state.Initialized = true

	var req struct {
		ClientInfo struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"clientInfo"`
	}
	// a client that sends no clientInfo gets only the base instructions
	json.Unmarshal(params, &req)

	// Workspace resolution: an explicit -workspace flag wins; else
	// the client's reported workspace (VS Code launches servers
	// with cwd = install dir, so cwd is unreliable there). The
	// resolved root also drives the index project label.
	if ws := workspaceFromInitializeParams(params); ws != "" && (s.workspace == "" || s.workspace == ".") {
		s.workspace = ws
	}
	if abs, err := filepath.Abs(s.workspace); err == nil {
		sqlite.SetWorkspaceRootOverride(abs)
		sqlite.SetProjectNameOverride(filepath.Base(abs))
		// Workspace .env (VS Code launches the server with cwd =
		// install dir, so the startup load may have missed it).
		// Existing environment variables win.
		LoadDotEnvFile(abs)
	}
	s.autoRefreshEmbeddings()

	encodedTools := map[string]EncodeTool{}
	for name, tool := range s.tools {
		encodedTools[name] = tool.ToEncode()
	}

	result := InitializeResult{
		ProtocolVersion: "2024-11-05",
		Capabilities: ServerCapabilities{
			Tools: encodedTools,
		},
		ServerInfo: ServerInfo{
			Name:    "org-mcp",
			Version: "0.2.0",
		},
		Instructions: buildInstructions(baseInstructions, req.ClientInfo.Name),
	}

	if err := s.sender.SendResponse(id, result); err != nil {
		s.log.Error(fmt.Sprintf("Error sending initialize response: %v\n", err))
	}
	s.log.Info("Initialize completed successfully")
}

// handleInitialized handles the initialized notification
func (s *Server) handleInitialized() {
	s.log.Info("Client confirmed initialization")
}

// handleListTools handles the tools/list request
func (s *Server) handleListTools(id any, _ json.RawMessage) {
	encodedTools := map[string]EncodeTool{}
	for name, tool := range s.tools {
		encodedTools[name] = tool.ToEncode()
	}

	response := map[string]any{
		"tools": slices.Collect(maps.Values(encodedTools)),
	}

	if err := s.sender.SendResponse(id, response); err != nil {
		s.log.Error(fmt.Sprintf("Error sending tools list response: %v\n", err))
	}
}

func (s *Server) handlePing(id any) {
	if err := s.sender.SendResponse(id, map[string]any{}); err != nil {
		s.log.Error(fmt.Sprintf("Error sending ping response: %v\n", err))
	}
}
