package policylog

// Request is what the frame knows about a request, not what it contains.
type Request struct {
	Route, Direction string
	ClientID, Plan   string // empty if no policy has identified the client
	RequestID        string
	// CorrelationID and Traceparent are headers as the client sent them. A
	// line holds only what has the form of an ID.
	CorrelationID, Traceparent string
}
