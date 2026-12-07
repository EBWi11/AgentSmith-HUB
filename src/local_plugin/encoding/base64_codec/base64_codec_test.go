package base64_codec

import (
	"encoding/base64"
	"fmt"
	"testing"
)

func TestEncodeDecodeFormats(t *testing.T) {
	const input = "\xfb\xff"
	for _, tc := range []struct {
		format, want string
	}{
		{"std", "+/8="},
		{"rawstd", "+/8"},
		{"url", "-_8="},
		{"rawurl", "-_8"},
	} {
		t.Run(tc.format, func(t *testing.T) {
			if got, ok, err := Encode(input, tc.format); err != nil || !ok || got != tc.want {
				t.Fatalf("Encode: got %q, %t, %v; want %q", got, ok, err, tc.want)
			}
			if got, ok, err := Decode(tc.want, tc.format); err != nil || !ok || got != input {
				t.Fatalf("Decode: got %q, %t, %v; want %q", got, ok, err, input)
			}
		})
	}
	if got, ok, err := Encode(input); err != nil || !ok || got != "+/8=" {
		t.Fatalf("default Encode: got %q, %t, %v", got, ok, err)
	}
	if got, ok, err := Decode("+/8="); err != nil || !ok || got != input {
		t.Fatalf("default Decode: got %q, %t, %v", got, ok, err)
	}
}

func TestEncodeDecodeUTF16(t *testing.T) {
	const input = "A🙂"
	for _, tc := range []struct {
		charset, want string
	}{
		{"utf16le", "QQA92ELe"},
		{"wide", "QQA92ELe"},
		{"utf16be", "AEHYPd5C"},
		{"utf16", "//5BAD3YQt4="},
	} {
		t.Run(tc.charset, func(t *testing.T) {
			if got, ok, err := Encode(input, nil, tc.charset); err != nil || !ok || got != tc.want {
				t.Fatalf("Encode: got %q, %t, %v; want %q", got, ok, err, tc.want)
			}
			if got, ok, err := Decode(tc.want, nil, tc.charset); err != nil || !ok || got != input {
				t.Fatalf("Decode: got %q, %t, %v; want %q", got, ok, err, input)
			}
		})
	}
	if got, ok, err := Decode("/v8AQdg93kI=", "std", "utf16"); err != nil || !ok || got != input {
		t.Fatalf("Decode UTF-16 with a big-endian BOM: got %q, %t, %v", got, ok, err)
	}
}

func TestOffsetContainsAcrossAlignments(t *testing.T) {
	for _, tc := range []struct {
		name, needle, format, charset string
		bytes                         []byte
		encoding                      *base64.Encoding
	}{
		{"length divisible by three", "marker", "std", "utf8", []byte("marker"), base64.StdEncoding},
		{"one byte in last group", "mark", "std", "utf8", []byte("mark"), base64.StdEncoding},
		{"two bytes in last group", "marks", "rawstd", "utf8", []byte("marks"), base64.RawStdEncoding},
		{"URL alphabet", "\xfb\xffmarker", "url", "utf8", []byte("\xfb\xffmarker"), base64.URLEncoding},
		{"UTF-16LE", "A🙂", "rawurl", "wide", []byte{0x41, 0x00, 0x3d, 0xd8, 0x42, 0xde}, base64.RawURLEncoding},
		{"UTF-16BE", "A🙂", "std", "utf16be", []byte{0x00, 0x41, 0xd8, 0x3d, 0xde, 0x42}, base64.StdEncoding},
		{"UTF-16 with BOM", "A🙂", "std", "utf16", []byte{0xff, 0xfe, 0x41, 0x00, 0x3d, 0xd8, 0x42, 0xde}, base64.StdEncoding},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, prefix := range []string{"", "x", "xy"} {
				for _, suffix := range []string{"", "z", "zw"} {
					data := append([]byte(prefix), tc.bytes...)
					data = append(data, suffix...)
					wrapped := fmt.Sprintf("payload=%s;", tc.encoding.EncodeToString(data))
					if matched, err := OffsetContains(wrapped, tc.needle, tc.format, tc.charset); err != nil || !matched {
						t.Errorf("prefix %q suffix %q: got %t, %v; want match", prefix, suffix, matched, err)
					}
				}
			}
		})
	}
	for _, input := range []string{"", "unrelated", "BWFYa2Vy"} {
		if matched, err := OffsetContains(input, "marker"); err != nil || matched {
			t.Errorf("case-sensitive search for marker in %q: got %t, %v; want no match", input, matched, err)
		}
	}
}

func TestRejectsInvalidArgumentsAndEncodedValues(t *testing.T) {
	for _, args := range [][]interface{}{
		{}, {42}, {"value", 42}, {"value", "auto"}, {"value", "std", "latin1"}, {"value", "std", "utf8", "extra"}, {"\xff", "std", "wide"},
	} {
		if got, ok, err := Encode(args...); err == nil || ok || got != nil {
			t.Errorf("Encode(%v): got %v, %t, %v; want error", args, got, ok, err)
		}
	}
	for _, args := range [][]interface{}{
		{"-_8="}, {"+/8"}, {"-"},
		{"QQ==", "std", "wide"}, {"QQA=", "std", "utf16"},
		{"Pdg=", "std", "wide"}, {"PdhBAA==", "std", "wide"},
	} {
		if got, ok, err := Decode(args...); err == nil || ok || got != nil {
			t.Errorf("Decode(%v): got %v, %t, %v; want error", args, got, ok, err)
		}
	}
	for _, args := range [][]interface{}{
		{"payload"}, {"payload", 42}, {"payload", ""}, {"payload", "a"},
	} {
		if matched, err := OffsetContains(args...); err == nil || matched {
			t.Errorf("OffsetContains(%v): got %t, %v; want error", args, matched, err)
		}
	}
}
