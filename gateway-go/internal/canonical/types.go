// Package canonical is the provider-neutral model at the heart of failover
// correctness (D2, D24): every client request is decoded into these types, and
// every upstream is encoded from them, so switching providers mid-conversation
// can't corrupt tool-call or message semantics. It imports nothing else in the
// gateway (docs/03-LLD.md §3.1 dependency rule).
package canonical

import "encoding/json"

// WireFormat identifies a provider's on-the-wire shape.
type WireFormat string

const (
	WireOpenAI    WireFormat = "openai"
	WireAnthropic WireFormat = "anthropic"
	WireGemini    WireFormat = "gemini"
)

// Role is a message author. Mirrors the roles both OpenAI and Anthropic accept.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// PartType tags the kind of content in a Part.
type PartType string

const (
	PartText       PartType = "text"
	PartToolCall   PartType = "tool_call"
	PartToolResult PartType = "tool_result"
)

// ToolCall is a model's request to call a tool. ID is normalized to the target
// provider's format; OrigID preserves what the client sent so we can map back.
type ToolCall struct {
	ID        string
	OrigID    string
	Name      string
	Arguments json.RawMessage // a JSON object
	// Extra is an OPAQUE, provider-scoped passthrough carried verbatim on this tool
	// call: the OpenAI-format `extra_content` object (e.g. Gemini 3's
	// {"google":{"thought_signature":"..."}}, which Gemini REQUIRES echoed on the
	// follow-up turn or it returns a 4xx — ai.google.dev/gemini-api/docs/openai +
	// /thought-signatures). The gateway never parses it: it decodes it off the
	// response and re-emits it unchanged on the next request, so a signature
	// survives a deref/search round-trip. nil when the provider sends none.
	Extra json.RawMessage
}

// ToolResult is the output of a tool call. After offloading, Content may be a
// projection and RefID the content-addressed ref (D12).
type ToolResult struct {
	CallID  string
	Content string
	IsError bool
	RefID   string
}

// Part is one piece of a message: text, a tool call, or a tool result.
type Part struct {
	Type       PartType
	Text       string
	ToolCall   *ToolCall
	ToolResult *ToolResult
}

// Message is one turn by one author.
type Message struct {
	Role  Role
	Parts []Part
}

// Tool is a tool schema offered to the model.
type Tool struct {
	Name        string
	Description string
	InputSchema json.RawMessage // JSON Schema object
	Source      string          // "mcp:<server>" | "synthetic" | "flux"
}

// Request is a provider-neutral chat request. It intentionally carries no model
// name: model aliasing is a routing concern (config), not conversation state,
// so canonical state stays the same no matter which provider serves it (D24).
type Request struct {
	SessionID, TaskID string
	System            string
	Tools             []Tool
	Messages          []Message
	MaxTokens         int
	Temperature       *float64
	Stream            bool
	ToolChoice        *ToolChoice // nil = provider default
	ClientFormat      WireFormat  // the format the request arrived in
}

// ToolChoiceMode is the provider-neutral tool-choice policy. The two formats
// name the "must call some tool" case differently (OpenAI "required", Anthropic
// "any"); canonical picks one name (Any) and each transpiler maps it.
type ToolChoiceMode string

const (
	ToolChoiceAuto ToolChoiceMode = "auto" // model decides
	ToolChoiceAny  ToolChoiceMode = "any"  // must call some tool (OpenAI "required")
	ToolChoiceNone ToolChoiceMode = "none" // must not call a tool
	ToolChoiceTool ToolChoiceMode = "tool" // must call the tool named in Name
)

// ToolChoice is how the request constrains tool use.
type ToolChoice struct {
	Mode ToolChoiceMode
	Name string // only for ToolChoiceTool
}

// EventType tags a streamed Event.
type EventType string

const (
	EventTextDelta EventType = "text_delta"
	EventToolCall  EventType = "tool_call"
	EventUsage     EventType = "usage"
	EventDone      EventType = "done"
	EventError     EventType = "error"
)

// Event is one item in a provider-neutral response stream.
type Event struct {
	Type     EventType
	Text     string
	ToolCall *ToolCall
	Usage    *Usage
	Err      error
}

// Usage is token accounting. CachedInputTokens is 0 when a provider doesn't
// report it.
type Usage struct {
	InputTokens       int
	OutputTokens      int
	CachedInputTokens int
	// ThinkingDropped counts upstream thinking/reasoning blocks the transpiler
	// discarded (no canonical equivalent) — part of the failover tax (§3.11).
	ThinkingDropped int
	Provider        string
	Model           string
}

// Text returns the concatenated text of a message's text parts. Non-text parts
// are ignored. Handy for the text-only paths in this step.
func (m Message) Text() string {
	var s string
	for _, p := range m.Parts {
		if p.Type == PartText {
			s += p.Text
		}
	}
	return s
}

// Clone returns a deep copy of the request, so the compiler, offloader and
// router can rewrite a per-attempt copy without mutating the caller's value
// (important once failover retries the same request against another provider).
func (r *Request) Clone() *Request {
	if r == nil {
		return nil
	}
	cp := *r // copies scalars, strings, and the ClientFormat

	if r.Temperature != nil {
		t := *r.Temperature
		cp.Temperature = &t
	}

	if r.ToolChoice != nil {
		tc := *r.ToolChoice
		cp.ToolChoice = &tc
	}

	if r.Tools != nil {
		cp.Tools = make([]Tool, len(r.Tools))
		for i, t := range r.Tools {
			t.InputSchema = cloneRaw(t.InputSchema)
			cp.Tools[i] = t
		}
	}

	if r.Messages != nil {
		cp.Messages = make([]Message, len(r.Messages))
		for i, m := range r.Messages {
			nm := Message{Role: m.Role}
			if m.Parts != nil {
				nm.Parts = make([]Part, len(m.Parts))
				for j, p := range m.Parts {
					np := p // copies Type and Text
					if p.ToolCall != nil {
						tc := *p.ToolCall
						tc.Arguments = cloneRaw(p.ToolCall.Arguments)
						tc.Extra = cloneRaw(p.ToolCall.Extra)
						np.ToolCall = &tc
					}
					if p.ToolResult != nil {
						tr := *p.ToolResult
						np.ToolResult = &tr
					}
					nm.Parts[j] = np
				}
			}
			cp.Messages[i] = nm
		}
	}
	return &cp
}

func cloneRaw(b json.RawMessage) json.RawMessage {
	if b == nil {
		return nil
	}
	out := make(json.RawMessage, len(b))
	copy(out, b)
	return out
}
