package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Framing identifies the wire framing used by an MCP stdio message.
type Framing string

const (
	FramingNDJSON        Framing = "ndjson"
	FramingContentLength Framing = "content-length"
)

var (
	headerStartRe       = regexp.MustCompile(`(?i)^(content-length|content-type)\s*:`)
	contentLengthLineRe = regexp.MustCompile(`(?im)^content-length\s*:\s*(\d+)\s*$`)
	alphaDashRe         = regexp.MustCompile(`(?i)^[a-z-]+$`)
)

// EncodeMessage encodes payload in either Content-Length framing or NDJSON framing.
func EncodeMessage(payload any, framing Framing) ([]byte, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if framing == FramingContentLength {
		header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(data))
		out := make([]byte, len(header)+len(data))
		copy(out, header)
		copy(out[len(header):], data)
		return out, nil
	}
	out := make([]byte, len(data)+1)
	copy(out, data)
	out[len(data)] = '\n'
	return out, nil
}

// FrameParser is a byte-safe incremental parser supporting both Content-Length and NDJSON frames.
type FrameParser struct {
	buf       []byte
	onMessage func(raw []byte, framing Framing)
}

// NewFrameParser constructs a FrameParser invoking onMessage for each complete message.
func NewFrameParser(onMessage func(raw []byte, framing Framing)) *FrameParser {
	return &FrameParser{onMessage: onMessage}
}

// Push feeds incoming bytes into the parser and emits all complete frames.
func (p *FrameParser) Push(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	p.buf = append(p.buf, chunk...)

	for len(p.buf) > 0 {
		// Skip stray blank CR/LF bytes between frames.
		if p.buf[0] == '\r' || p.buf[0] == '\n' {
			p.buf = p.buf[1:]
			continue
		}

		previewLen := len(p.buf)
		if previewLen > 32 {
			previewLen = 32
		}
		preview := string(p.buf[:previewLen])

		if headerStartRe.MatchString(preview) {
			idx, sepLen, ok := findHeaderTerminator(p.buf)
			if !ok {
				break
			}
			headerText := string(p.buf[:idx])
			match := contentLengthLineRe.FindStringSubmatch(headerText)
			if len(match) < 2 {
				// Malformed header block: skip past terminator to recover stream.
				p.buf = p.buf[idx+sepLen:]
				continue
			}
			contentLen, err := strconv.Atoi(match[1])
			if err != nil || contentLen < 0 {
				p.buf = p.buf[idx+sepLen:]
				continue
			}
			bodyStart := idx + sepLen
			if len(p.buf) < bodyStart+contentLen {
				break
			}
			body := make([]byte, contentLen)
			copy(body, p.buf[bodyStart:bodyStart+contentLen])
			p.buf = p.buf[bodyStart+contentLen:]
			if p.onMessage != nil {
				p.onMessage(body, FramingContentLength)
			}
			continue
		}

		nlIdx := bytes.IndexByte(p.buf, '\n')
		if nlIdx == -1 {
			lower := strings.ToLower(preview)
			if len(preview) < 16 && alphaDashRe.MatchString(preview) &&
				(strings.HasPrefix("content-length:", lower) || strings.HasPrefix("content-type:", lower)) {
				break
			}
			break
		}

		line := bytes.TrimSpace(bytes.TrimSuffix(p.buf[:nlIdx], []byte{'\r'}))
		p.buf = p.buf[nlIdx+1:]
		if len(line) == 0 {
			continue
		}
		cp := make([]byte, len(line))
		copy(cp, line)
		if p.onMessage != nil {
			p.onMessage(cp, FramingNDJSON)
		}
	}
}

func findHeaderTerminator(buf []byte) (idx int, sepLen int, ok bool) {
	if i := bytes.Index(buf, []byte("\r\n\r\n")); i != -1 {
		return i, 4, true
	}
	if i := bytes.Index(buf, []byte("\n\n")); i != -1 {
		return i, 2, true
	}
	return -1, 0, false
}
