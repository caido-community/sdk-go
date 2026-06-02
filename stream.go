package caido

import (
	"context"

	gen "github.com/caido-community/sdk-go/graphql"
)

// StreamSDK provides read access to WebSocket and SSE streams (the Streams
// tab in Caido) and their frames.
type StreamSDK struct {
	client *Client
}

// ListStreamsOptions configures the List query.
type ListStreamsOptions struct {
	First    *int
	Last     *int
	After    *string
	Before   *string
	Protocol gen.StreamProtocol // WS or SSE; defaults to WS when empty
	Order    *gen.StreamOrderInput
	ScopeID  *string
}

// List returns paginated streams (connections) for the given protocol.
// When Protocol is empty it defaults to WS.
func (s *StreamSDK) List(
	ctx context.Context, opts *ListStreamsOptions,
) (*gen.ListStreamsResponse, error) {
	var o ListStreamsOptions
	if opts != nil {
		o = *opts
	}
	protocol := o.Protocol
	if protocol == "" {
		protocol = gen.StreamProtocolWs
	}
	return gen.ListStreams(
		ctx, s.client.GraphQL,
		o.First, o.Last, o.After, o.Before,
		protocol, o.Order, o.ScopeID,
	)
}

// Get returns a single stream by ID.
func (s *StreamSDK) Get(
	ctx context.Context, id string,
) (*gen.GetStreamResponse, error) {
	return gen.GetStream(ctx, s.client.GraphQL, id)
}

// ListWsMessagesOptions configures the WebSocket frame query.
type ListWsMessagesOptions struct {
	First  *int
	Last   *int
	After  *string
	Before *string
	Order  *gen.StreamWsMessageOrderInput
}

// ListWsMessages returns paginated WebSocket frames for a stream. Frame
// content (direction, format, length, raw Blob) lives on each message's
// head field.
func (s *StreamSDK) ListWsMessages(
	ctx context.Context, streamID string, opts *ListWsMessagesOptions,
) (*gen.ListStreamWsMessagesResponse, error) {
	var o ListWsMessagesOptions
	if opts != nil {
		o = *opts
	}
	return gen.ListStreamWsMessages(
		ctx, s.client.GraphQL,
		streamID, o.First, o.Last, o.After, o.Before, o.Order,
	)
}
