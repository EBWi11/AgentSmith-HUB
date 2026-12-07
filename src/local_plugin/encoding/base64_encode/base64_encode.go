package base64_encode

import "AgentSmith-HUB/local_plugin/encoding/base64_codec"

// Eval encodes a string with optional Base64 format and charset arguments.
func Eval(args ...interface{}) (interface{}, bool, error) {
	return base64_codec.Encode(args...)
}
