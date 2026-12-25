// Package ingest serves the DJ port of a stream with the protocol
// tonveil.live.v1, described in docs/dj-protocol.md.
package ingest

// Subprotocol is the WebSocket subprotocol a client has to offer.
const Subprotocol = "tonveil.live.v1"

// Path is where the DJ port accepts connections.
const Path = "/live"

// Message types.
const (
	TypeHello   = "hello"   // client: log in
	TypeTitle   = "title"   // client: current title
	TypeBye     = "bye"     // client: sign off
	TypeWelcome = "welcome" // server: logged in, on air
	TypeBuffer  = "buffer"  // server: buffer level
	TypeState   = "state"   // server: the state changed
	TypeError   = "error"   // server: reason before closing
)

// Hello is the first message of a client.
type Hello struct {
	Type     string `json:"type"`
	Username string `json:"username"`
	Password string `json:"password"`
	// Format of the binary messages: mp3, aac, ogg_opus or pcm.
	Format string `json:"format"`
}

// ClientMessage is any later text message of a client.
type ClientMessage struct {
	Type  string `json:"type"`
	Title string `json:"title,omitempty"`
}

// ServerMessage is any message of the server.
type ServerMessage struct {
	Type         string `json:"type"`
	Stream       string `json:"stream,omitempty"`
	DisplayName  string `json:"display_name,omitempty"`
	State        string `json:"state,omitempty"`
	BufferMS     int    `json:"buffer_ms,omitempty"`
	GraceSeconds int    `json:"grace_seconds,omitempty"`
	FillMS       *int   `json:"fill_ms,omitempty"`
	// OnAirInMS is how long a waiting DJ probably still waits.
	OnAirInMS *int   `json:"on_air_in_ms,omitempty"`
	Code      string `json:"code,omitempty"`
	Message   string `json:"message,omitempty"`
}
