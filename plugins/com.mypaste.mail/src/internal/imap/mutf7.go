package imap

import (
	"encoding/base64"
	"strings"
	"unicode/utf16"
)

// DecodeMailbox turns a mailbox name from LIST into the text to show. IMAP
// spells names in modified UTF-7 (RFC 3501 §5.1.3): ASCII passes through,
// "&-" is a literal "&", and "&…-" carries UTF-16BE in base64 with "," in
// place of "/". A sequence that does not decode is kept as it came, so a
// server's odd name still reaches the person instead of disappearing.
func DecodeMailbox(name string) string {
	if !strings.Contains(name, "&") {
		return name
	}
	var out strings.Builder
	for index := 0; index < len(name); {
		if name[index] != '&' {
			out.WriteByte(name[index])
			index++
			continue
		}
		end := strings.IndexByte(name[index:], '-')
		if end < 0 {
			out.WriteString(name[index:])
			break
		}
		chunk := name[index+1 : index+end]
		if chunk == "" {
			out.WriteByte('&')
		} else if decoded, ok := decodeUTF7(chunk); ok {
			out.WriteString(decoded)
		} else {
			out.WriteString(name[index : index+end+1])
		}
		index += end + 1
	}
	return out.String()
}

func decodeUTF7(chunk string) (string, bool) {
	raw := strings.ReplaceAll(chunk, ",", "/")
	if rest := len(raw) % 4; rest != 0 {
		raw += strings.Repeat("=", 4-rest)
	}
	bytes, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(bytes) == 0 || len(bytes)%2 != 0 {
		return "", false
	}
	units := make([]uint16, len(bytes)/2)
	for index := range units {
		units[index] = uint16(bytes[2*index])<<8 | uint16(bytes[2*index+1])
	}
	return string(utf16.Decode(units)), true
}
