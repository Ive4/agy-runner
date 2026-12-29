package procman

import (
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	ringMaxLines = 80
	ringMaxBytes = 16 * 1024
)

type ringBuffer struct {
	mu       sync.Mutex
	maxLines int
	maxBytes int
	text     string
}

func newRingBuffer(maxLines, maxBytes int) *ringBuffer {
	if maxLines <= 0 {
		maxLines = ringMaxLines
	}
	if maxBytes <= 0 {
		maxBytes = ringMaxBytes
	}
	return &ringBuffer{
		maxLines: maxLines,
		maxBytes: maxBytes,
	}
}

func (b *ringBuffer) Append(chunk string) {
	if chunk == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	text := b.text + chunk
	lines := splitLinesCRLF(text)
	if len(lines) > b.maxLines {
		text = strings.Join(lines[len(lines)-b.maxLines:], "\n")
	}
	if len(text) > b.maxBytes {
		start := len(text) - b.maxBytes
		for start < len(text) && !utf8.RuneStart(text[start]) {
			start++
		}
		text = text[start:]
	}
	b.text = text
}

func (b *ringBuffer) Read() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text
}

func (b *ringBuffer) Clear() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.text = ""
}

func splitLinesCRLF(s string) []string {
	normalized := strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Split(normalized, "\n")
}

func tailLines(raw string, maxLines int) string {
	if raw == "" {
		return ""
	}
	if maxLines <= 0 {
		maxLines = 30
	}
	lines := splitLinesCRLF(raw)
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n")
}

type outputWriter struct {
	mu      sync.Mutex
	onChunk func(string)
}

func (w *outputWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	chunk := string(p)
	w.mu.Lock()
	fn := w.onChunk
	w.mu.Unlock()
	if fn != nil {
		fn(chunk)
	}
	return len(p), nil
}
