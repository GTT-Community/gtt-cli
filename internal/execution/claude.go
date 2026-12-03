package execution

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/GTT-Community/gtt-cli/internal/ports"
)

// Claude runs turns of the claude command in its non-interactive mode (`claude -p` with stream-json output). It is the
// same claude as in the terminal: it loads the project's instructions, settings and hooks, so what governs
// the agent there governs it here.
//
// One thing is not the same, and it is why this adapter checks the hooks twice: with a settings file that is not
// valid, `claude -p` runs with NO hooks and says nothing (seen with 2.1.333). So a turn is refused before it starts
// when the project's settings do not parse or declare no hooks, and it is stopped when the session opens without
// having run the project's SessionStart hook.
//
// It never passes --bare (which skips hooks) nor any flag that bypasses permissions.
type Claude struct {
	// Path is the claude executable; empty looks it up on PATH.
	Path string
	// Grace is how long a stopped turn has to end by itself before it is killed; zero means five seconds.
	Grace time.Duration
}

var _ ports.AgentRunner = Claude{}

var (
	claudeSession = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	claudeMCPTool = regexp.MustCompile(`^mcp__[A-Za-z0-9_-]+__[A-Za-z0-9_-]+$`)
)

// claudeHooks are the events a governed project hooks. All of them must be declared for a turn to start.
var claudeHooks = []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse"}

// agentEnvDropped are the variables the agent never inherits: GTT's own (one of them marks a human act in progress),
// and what ties a process to a claude session that may be the parent of this one. What configures the person's
// account and provider stays, so the agent uses the same account as in the terminal.
var agentEnvDropped = []string{"GTT_", "CLAUDECODE=", "CLAUDE_PROJECT_DIR=", "CLAUDE_CODE_ENTRYPOINT=", "CLAUDE_CODE_SESSION",
	"CLAUDE_CODE_SSE_PORT=", "CLAUDE_CODE_MESSAGING", "CLAUDE_CODE_CHILD", "CLAUDE_CODE_SIMPLE=", "CLAUDE_PID="}

// AgentEnv is the environment the agent gets: the given one without what it must not see.
func AgentEnv(env []string) []string {
	out := make([]string, 0, len(env))
next:
	for _, kv := range env {
		upper := strings.ToUpper(kv) // variable names do not tell case apart on Windows
		for _, p := range agentEnvDropped {
			if strings.HasPrefix(upper, p) {
				continue next
			}
		}
		out = append(out, kv)
	}
	return out
}

// checkClaudeSettings refuses a project whose hooks would not run.
func checkClaudeSettings(dir string) error {
	shared := filepath.Join(dir, ".claude", "settings.json")
	var doc struct {
		Hooks   map[string][]json.RawMessage `json:"hooks"`
		Disable bool                         `json:"disableAllHooks"`
	}
	data, err := os.ReadFile(shared)
	if err != nil {
		return fmt.Errorf("the agent was not started: %s cannot be read, so the project's hooks would not run: %w", shared, err)
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("the agent was not started: %s is not valid JSON, and claude would run with no hooks without saying so: %w", shared, err)
	}
	for _, name := range claudeHooks {
		if len(doc.Hooks[name]) == 0 {
			return fmt.Errorf("the agent was not started: %s declares no %s hook (run `gtt update` or `gtt doctor`)", shared, name)
		}
	}
	local := filepath.Join(dir, ".claude", "settings.local.json")
	if data, err := os.ReadFile(local); err == nil {
		var over struct {
			Disable bool `json:"disableAllHooks"`
		}
		if err := json.Unmarshal(data, &over); err != nil {
			return fmt.Errorf("the agent was not started: %s is not valid JSON: %w", local, err)
		}
		doc.Disable = doc.Disable || over.Disable
	}
	if doc.Disable {
		return errors.New("the agent was not started: the project's settings disable all hooks")
	}
	return nil
}

// claudeArgs is the command line of a turn. The prompt is not in it: it goes on stdin, so it is not seen in the
// process list and a message that starts with a dash is not read as a flag.
var claudeAllow = regexp.MustCompile(`^[A-Za-z0-9_*:.()-]+$`)

// Ready says why a turn could not be run in dir: the command is not on PATH, or the project's hooks would not run.
func (k Claude) Ready(dir string) error {
	if k.Path == "" {
		if _, err := exec.LookPath("claude"); err != nil {
			return errors.New("claude is not on PATH")
		}
	}
	return checkClaudeSettings(dir)
}

func claudeArgs(turn ports.AgentTurn) ([]string, error) {
	args := []string{"-p", "--output-format", "stream-json", "--verbose", "--permission-mode", "manual"}
	if turn.Resume != "" {
		if !claudeSession.MatchString(turn.Resume) {
			return nil, fmt.Errorf("%q is not a claude session id", turn.Resume)
		}
		args = append(args, "--resume", turn.Resume)
	}
	if turn.MCPConfig != "" {
		if !filepath.IsAbs(turn.MCPConfig) {
			return nil, errors.New("the MCP configuration must be an absolute path")
		}
		args = append(args, "--mcp-config", turn.MCPConfig)
	}
	if len(turn.Allow) > 0 {
		for _, tool := range turn.Allow {
			if !claudeAllow.MatchString(tool) {
				return nil, fmt.Errorf("%q is not a tool name", tool)
			}
		}
		args = append(args, "--allowedTools", strings.Join(turn.Allow, ","))
	}
	if turn.Notice != "" { // renewed on every turn, never kept as part of the conversation
		args = append(args, "--system-prompt-snapshot", "off", "--append-system-prompt", "SONAR NOTICE: "+strings.Join(strings.Fields(turn.Notice), " "))
	}
	if turn.PermissionTool == "" {
		return append(args, "--permission-prompts", "none"), nil
	}
	if !claudeMCPTool.MatchString(turn.PermissionTool) {
		return nil, fmt.Errorf("%q is not an MCP tool name", turn.PermissionTool)
	}
	return append(args, "--permission-prompt-tool", turn.PermissionTool), nil
}

// claudeLine is one line of the stream. Only what is used is read.
type claudeLine struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	SessionID string `json:"session_id"`
	HookEvent string `json:"hook_event"`
	HookName  string `json:"hook_name"`
	Parent    string `json:"parent_tool_use_id"`
	IsError   bool   `json:"is_error"`
	Result    string `json:"result"`
	Message   struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Denials []struct {
		Tool  string         `json:"tool_name"`
		Input map[string]any `json:"tool_input"`
	} `json:"permission_denials"`
}

// toolView is one line that says what a tool was asked to do.
func toolView(input map[string]any) string {
	for _, k := range []string{"command", "file_path", "notebook_path", "pattern", "path", "ref", "url", "description"} {
		if s, _ := input[k].(string); s != "" {
			s = strings.Join(strings.Fields(s), " ")
			if r := []rune(s); len(r) > 160 {
				s = string(r[:160]) + "…"
			}
			return s
		}
	}
	return ""
}

var claudeEditors = map[string]bool{"Write": true, "Edit": true, "MultiEdit": true, "NotebookEdit": true}

// claudeStream turns the lines of one turn into events. It reports an error when the session opens without the
// project's SessionStart hook having run: the caller then stops the agent.
type claudeStream struct {
	emit    func(ports.AgentEvent)
	session string
	hooked  bool
	ended   bool
}

var errNoHooks = errors.New("the agent was stopped: its session opened without running the project's SessionStart hook, so GTT's hooks are not active")

func (c *claudeStream) line(raw []byte) error {
	var l claudeLine
	if json.Unmarshal(raw, &l) != nil {
		return nil // a line that is not JSON is not an event
	}
	switch l.Type {
	case "system":
		if strings.HasPrefix(l.Subtype, "hook_") && (l.HookEvent == "SessionStart" || strings.HasPrefix(l.HookName, "SessionStart")) {
			c.hooked = true
		}
		if l.Subtype == "init" {
			c.session = l.SessionID
			if !c.hooked {
				return errNoHooks
			}
			c.emit(ports.AgentEvent{Kind: ports.AgentStarted, Session: c.session})
		}
	case "assistant":
		if !c.hooked {
			return errNoHooks
		}
		var blocks []struct {
			Type  string         `json:"type"`
			Text  string         `json:"text"`
			Name  string         `json:"name"`
			Input map[string]any `json:"input"`
		}
		if json.Unmarshal(l.Message.Content, &blocks) != nil {
			return nil
		}
		for _, b := range blocks {
			switch b.Type {
			case "text":
				if l.Parent == "" && strings.TrimSpace(b.Text) != "" { // what a subagent says is not said to the person
					c.emit(ports.AgentEvent{Kind: ports.AgentMessage, Text: b.Text})
				}
			case "tool_use":
				c.emit(ports.AgentEvent{Kind: ports.AgentTool, Tool: b.Name, Text: toolView(b.Input)})
				if claudeEditors[b.Name] {
					path, _ := b.Input["file_path"].(string)
					if path == "" {
						path, _ = b.Input["notebook_path"].(string)
					}
					if path != "" {
						c.emit(ports.AgentEvent{Kind: ports.AgentFile, Tool: b.Name, Path: path})
					}
				}
			}
		}
	case "result":
		c.ended = true
		if l.SessionID != "" {
			c.session = l.SessionID
		}
		for _, d := range l.Denials {
			c.emit(ports.AgentEvent{Kind: ports.AgentPermission, Tool: d.Tool, Text: toolView(d.Input)})
		}
		if l.IsError || (l.Subtype != "" && l.Subtype != "success") {
			text := l.Result
			if text == "" {
				text = l.Subtype
			}
			c.emit(ports.AgentEvent{Kind: ports.AgentError, Session: c.session, Text: text})
			return nil
		}
		c.emit(ports.AgentEvent{Kind: ports.AgentEnd, Session: c.session})
	}
	return nil
}

// tail keeps the last bytes written to it: enough of stderr to say why the agent failed.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 2000 {
		t.b = t.b[len(t.b)-2000:]
	}
	return len(p), nil
}

// Run runs one turn. See ports.AgentRunner.
func (k Claude) Run(ctx context.Context, turn ports.AgentTurn, emit func(ports.AgentEvent)) (string, error) {
	if strings.TrimSpace(turn.Prompt) == "" {
		return turn.Resume, errors.New("the message is empty")
	}
	args, err := claudeArgs(turn)
	if err != nil {
		return turn.Resume, err
	}
	if err := checkClaudeSettings(turn.Dir); err != nil {
		return turn.Resume, err
	}
	path := k.Path
	if path == "" {
		if path, err = exec.LookPath("claude"); err != nil {
			return turn.Resume, errors.New("claude is not on PATH")
		}
	}
	grace := k.Grace
	if grace == 0 {
		grace = 5 * time.Second
	}
	stream := &claudeStream{emit: emit}
	if ctx.Err() != nil {
		return turn.Resume, ctx.Err()
	}
	cmd := exec.Command(path, args...)
	cmd.Dir = turn.Dir
	cmd.Env = AgentEnv(os.Environ())
	prompt := turn.Prompt
	if turn.Machine { // the hook that keeps what the person said does not keep a message of the agent's tools
		prompt = "<agent-message source=\"sonar\">\n" + prompt + "\n</agent-message>"
	}
	cmd.Stdin = strings.NewReader(prompt)
	stderr := &tail{}
	cmd.Stderr = stderr
	cmd.WaitDelay = grace // a grandchild that keeps the pipes open does not hold the turn
	ownGroup(cmd)
	// An os.Pipe and not StdoutPipe: the reader must see every line before Wait, and Wait must not close it first.
	read, write, err := os.Pipe()
	if err != nil {
		return turn.Resume, err
	}
	defer read.Close()
	cmd.Stdout = write
	if err := cmd.Start(); err != nil {
		write.Close()
		return turn.Resume, fmt.Errorf("claude could not be started: %w", err)
	}
	write.Close()

	done := make(chan struct{})
	watched := make(chan struct{})
	go func() { // stopping: ask the turn to end, then end the whole group
		defer close(watched)
		select {
		case <-done:
			return
		case <-ctx.Done():
		}
		interrupt(cmd)
		select {
		case <-done:
		case <-time.After(grace):
			killGroup(cmd)
			read.Close()
		}
	}()

	var refused error
	lines := bufio.NewReader(read)
	for {
		raw, rerr := lines.ReadBytes('\n') // a line can be as large as what a tool returned
		if len(bytes.TrimSpace(raw)) > 0 && refused == nil {
			if refused = stream.line(raw); refused != nil {
				killGroup(cmd)
			}
		}
		if rerr != nil {
			if !errors.Is(rerr, io.EOF) && !errors.Is(rerr, os.ErrClosed) && refused == nil {
				refused = rerr
				killGroup(cmd)
			}
			break
		}
	}
	werr := cmd.Wait()
	close(done)
	<-watched
	if ctx.Err() != nil {
		killGroup(cmd) // nothing the stopped turn started keeps running
	}

	session := stream.session
	if session == "" {
		session = turn.Resume
	}
	switch {
	case refused != nil:
		emit(ports.AgentEvent{Kind: ports.AgentError, Text: refused.Error()})
		return turn.Resume, refused
	case ctx.Err() != nil:
		emit(ports.AgentEvent{Kind: ports.AgentEnd, Session: session, Stopped: true})
		return session, nil
	case stream.ended:
		return session, nil // the result line already said how it ended
	}
	msg := strings.TrimSpace(string(stderr.b))
	if msg == "" && werr != nil {
		msg = werr.Error()
	}
	if msg == "" {
		msg = "it ended without a result"
	}
	err = fmt.Errorf("claude failed: %s", msg)
	emit(ports.AgentEvent{Kind: ports.AgentError, Session: session, Text: err.Error()})
	return session, err
}
