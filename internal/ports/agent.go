package ports

import "context"

// The agent runner: one turn of a coding agent, run without a terminal, in a project. It is neutral on purpose:
// an adapter per ADE turns what its ADE prints into these events. A runner decides nothing and approves nothing.

// AgentEventKind is what happened in a turn.
type AgentEventKind string

const (
	AgentStarted    AgentEventKind = "start"      // Session is the id that resumes this conversation
	AgentMessage    AgentEventKind = "message"    // Text is what the agent said
	AgentTool       AgentEventKind = "tool"       // Tool is the tool it called, Text a one-line view of what it asked for
	AgentFile       AgentEventKind = "file"       // Path is a file one of its editing tools is writing
	AgentPermission AgentEventKind = "permission" // Tool was not allowed to run
	AgentEnd        AgentEventKind = "end"        // the turn is over; Stopped says the person stopped it
	AgentError      AgentEventKind = "error"      // Text says what failed
)

// AgentEvent is one normalised event. Only the fields its kind names are set.
type AgentEvent struct {
	Kind    AgentEventKind `json:"kind"`
	Session string         `json:"session,omitempty"`
	Text    string         `json:"text,omitempty"`
	Tool    string         `json:"tool,omitempty"`
	Path    string         `json:"path,omitempty"`
	Stopped bool           `json:"stopped,omitempty"`
}

// AgentTurn is one message of the person to the agent.
type AgentTurn struct {
	Dir    string // the project the agent works in
	Prompt string // what the person wrote
	Resume string // the session to continue; empty starts one
	// MCPConfig is the file that connects the agent to MCP servers; empty connects none beyond the project's own.
	MCPConfig string
	// Notice is what Sonar tells the agent about what the person did since their last message ("answered ASK-12 with option 1").
	// It reaches the agent every turn but never inside the message: a person's words are only what they typed, and the hook that
	// keeps their quotes must not keep this. Empty says nothing.
	Notice string
	// Machine says the text was written by Sonar and the person sent it without changing a word (a "ask claude" text left as it
	// was): it travels marked, so that it is not kept as something the person said.
	Machine bool
	// Allow are the tools the agent may use without asking (the tools of GTT's own MCP server, so that each call does not ask the person).
	Allow []string
	// PermissionTool is the MCP tool (mcp__server__tool) that asks the person when the agent needs a permission.
	// Empty: nobody can answer, so whatever the project does not already allow is denied.
	PermissionTool string
}

// AgentRunner runs turns of one ADE's agent.
type AgentRunner interface {
	// Ready says why a turn could not be run in dir (the command is not installed, the project's hooks would not run), or nil.
	Ready(dir string) error
	// Run runs one turn and hands each event to emit, in order, from one goroutine. Cancelling ctx stops the
	// agent. It returns the session id that resumes the conversation, also when the turn was stopped.
	Run(ctx context.Context, turn AgentTurn, emit func(AgentEvent)) (session string, err error)
}
