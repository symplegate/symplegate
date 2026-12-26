package render

import (
	buffer "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/buffer/v3"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func buildBuffer(in input) message {
	config := decode[struct{ MaxRequestBytes uint32 }](in.config)
	return &buffer.Buffer{MaxRequestBytes: wrapperspb.UInt32(config.MaxRequestBytes)}
}
