package base64_decode

import "AgentSmith-HUB/local_plugin/encoding/base64_codec"

// Eval decodes a Base64 string with optional format and charset arguments.
func Eval(args ...interface{}) (interface{}, bool, error) {
	return base64_codec.Decode(args...)
}
