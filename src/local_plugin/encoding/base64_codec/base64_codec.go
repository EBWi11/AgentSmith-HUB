package base64_codec

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

type options struct {
	format  *base64.Encoding
	charset string
}

// Encode converts text to the requested character encoding before Base64 encoding.
func Encode(args ...interface{}) (interface{}, bool, error) {
	input, opts, err := parseCodecInput(args)
	if err != nil {
		return nil, false, err
	}
	data, err := opts.encodeText(input)
	if err != nil {
		return nil, false, err
	}
	return opts.format.EncodeToString(data), true, nil
}

// Decode decodes a complete Base64 value and applies the requested character decoding.
func Decode(args ...interface{}) (interface{}, bool, error) {
	input, opts, err := parseCodecInput(args)
	if err != nil {
		return nil, false, err
	}
	data, err := opts.format.DecodeString(input)
	if err != nil {
		return nil, false, err
	}
	output, err := opts.decodeText(data)
	if err != nil {
		return nil, false, err
	}
	return output, true, nil
}

// OffsetContains searches text for the stable Base64 fragments of a plaintext value.
func OffsetContains(args ...interface{}) (bool, error) {
	if len(args) < 2 {
		return false, fmt.Errorf("base64OffsetContains requires text and needle strings")
	}
	text, textOK := args[0].(string)
	needle, needleOK := args[1].(string)
	if !textOK || !needleOK {
		return false, fmt.Errorf("text and needle must be strings")
	}
	opts, err := parseOptions(args[2:])
	if err != nil {
		return false, err
	}
	if needle == "" {
		return false, fmt.Errorf("needle cannot be empty")
	}
	data, err := opts.encodeText(needle)
	if err != nil {
		return false, err
	}
	if len(data) < 2 {
		return false, fmt.Errorf("needle must encode to at least two bytes for all three offsets")
	}
	if text == "" {
		return false, nil
	}

	haystack := []byte(text)
	shifted := make([]byte, len(data)+2)
	copy(shifted[2:], data)
	encoded := make([]byte, opts.format.EncodedLen(len(shifted)))
	for offset := range 3 {
		block := shifted[2-offset:]
		opts.format.Encode(encoded, block)
		// Keep only Base64 characters whose six bits belong entirely to the needle.
		start := (offset*8 + 5) / 6
		end := len(block) * 8 / 6
		if bytes.Contains(haystack, encoded[start:end]) {
			return true, nil
		}
	}
	return false, nil
}

func parseCodecInput(args []interface{}) (string, options, error) {
	if len(args) == 0 {
		return "", options{}, fmt.Errorf("base64 input is required")
	}
	input, ok := args[0].(string)
	if !ok {
		return "", options{}, fmt.Errorf("base64 input must be a string")
	}
	opts, err := parseOptions(args[1:])
	return input, opts, err
}

func parseOptions(args []interface{}) (options, error) {
	if len(args) > 2 {
		return options{}, fmt.Errorf("expected at most two options: format and charset")
	}
	format, charset := "std", "utf8"
	for i, arg := range args {
		if arg == nil {
			continue
		}
		value, ok := arg.(string)
		if !ok {
			return options{}, fmt.Errorf("base64 format and charset must be strings")
		}
		if value == "" {
			continue
		}
		if i == 0 {
			format = value
		} else {
			charset = value
		}
	}

	var encoding *base64.Encoding
	switch format {
	case "std":
		encoding = base64.StdEncoding
	case "rawstd":
		encoding = base64.RawStdEncoding
	case "url":
		encoding = base64.URLEncoding
	case "rawurl":
		encoding = base64.RawURLEncoding
	default:
		return options{}, fmt.Errorf("unsupported Base64 format %q", format)
	}
	switch charset {
	case "wide":
		charset = "utf16le"
	case "utf8", "utf16le", "utf16be", "utf16":
	default:
		return options{}, fmt.Errorf("unsupported Base64 charset %q", charset)
	}
	return options{format: encoding, charset: charset}, nil
}

func (opts options) encodeText(input string) ([]byte, error) {
	if opts.charset == "utf8" {
		return []byte(input), nil
	}
	if !utf8.ValidString(input) {
		return nil, fmt.Errorf("UTF-16 encoding requires valid UTF-8 input")
	}
	codeUnits := utf16.Encode([]rune(input))
	data := make([]byte, 0, len(codeUnits)*2+2)
	var order binary.AppendByteOrder = binary.LittleEndian
	if opts.charset == "utf16be" {
		order = binary.BigEndian
	}
	if opts.charset == "utf16" {
		data = order.AppendUint16(data, 0xfeff)
	}
	for _, unit := range codeUnits {
		data = order.AppendUint16(data, unit)
	}
	return data, nil
}

func (opts options) decodeText(data []byte) (string, error) {
	if opts.charset == "utf8" {
		return string(data), nil
	}
	var order binary.ByteOrder = binary.LittleEndian
	switch opts.charset {
	case "utf16be":
		order = binary.BigEndian
	case "utf16":
		if len(data) < 2 {
			return "", fmt.Errorf("UTF-16 input requires a byte order mark")
		}
		switch binary.LittleEndian.Uint16(data) {
		case 0xfeff:
		case 0xfffe:
			order = binary.BigEndian
		default:
			return "", fmt.Errorf("UTF-16 input requires a byte order mark")
		}
		data = data[2:]
	}
	if len(data)%2 != 0 {
		return "", fmt.Errorf("UTF-16 input has an incomplete code unit")
	}
	var output strings.Builder
	for i := 0; i < len(data); i += 2 {
		value := rune(order.Uint16(data[i:]))
		if utf16.IsSurrogate(value) {
			if i+4 > len(data) {
				return "", fmt.Errorf("UTF-16 input has an incomplete surrogate pair")
			}
			value = utf16.DecodeRune(value, rune(order.Uint16(data[i+2:])))
			if value == utf8.RuneError {
				return "", fmt.Errorf("UTF-16 input has an invalid surrogate pair")
			}
			i += 2
		}
		output.WriteRune(value)
	}
	return output.String(), nil
}
