package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

var errAssistPause = errors.New("任务已暂停")

type assistGuard struct {
	screen          [32]byte
	haveScreen      bool
	observation     [32]byte
	calls, failures int
	history         [][32]byte
	key             [32]byte
	warn, stuck     bool
}

func (g *assistGuard) before(ctx context.Context, name, args string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := g.limit(); err != nil {
		return err
	}
	g.calls++
	var v any
	if json.Unmarshal([]byte(args), &v) == nil {
		args = string(encoded(v))
	}
	g.key = sha256.Sum256([]byte(name + "\x00" + args))
	return nil
}

func (g *assistGuard) record(out aiToolOutput) {
	if out.OK {
		g.failures = 0
	} else {
		g.failures++
	}
	// Compare observations as well as the requested action. A changing page is progress.
	h := sha256.New()
	h.Write(g.key[:])
	h.Write([]byte(out.TextForLLM))
	h.Write([]byte(out.ImageBase64))
	var key [32]byte
	copy(key[:], h.Sum(nil))
	g.history = append(g.history, key)
	if len(g.history) > 25 {
		g.history = g.history[1:]
	}
	g.warn = cycle(g.history, 3)
	g.stuck = cycle(g.history, 5)
}

func cycle[T comparable](keys []T, repeats int) bool {
	for period := 1; period <= 5 && period*repeats <= len(keys); period++ {
		matched := true
		for j := len(keys) - period*repeats; j < len(keys)-period; j++ {
			if keys[j] != keys[j+period] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

// Only compare complete prose lines, not generated code, tables or structured data.
type streamGuard struct {
	tail   string
	fenced bool
	lines  []string
}

func (g *streamGuard) add(chunk string) bool {
	g.tail += chunk
	for {
		line, rest, found := strings.Cut(g.tail, "\n")
		if !found {
			break
		}
		g.tail = rest
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			g.fenced = !g.fenced
			g.lines = nil
			continue
		}
		if line == "" {
			continue
		}
		if g.fenced || strings.ContainsAny(line, "|{}[]") || utf8.RuneCountInString(line) < 6 {
			g.lines = nil
			continue
		}
		g.lines = append(g.lines, line)
		if len(g.lines) > 50 {
			g.lines = g.lines[1:]
		}
		if cycle(g.lines, 10) {
			return true
		}
	}
	// Some providers stream a repeated sentence without any newline.
	if !g.fenced && len(g.tail) >= 120 && !strings.ContainsAny(g.tail, "|{}[]") {
		runes := []rune(g.tail)
		for k := 6; k <= min(96, len(runes)/10); k++ {
			n := len(runes)
			equal := true
			for j := n - 1; j >= n-9*k; j-- {
				if runes[j] != runes[j-k] {
					equal = false
					break
				}
			}
			if equal && len(strings.TrimSpace(string(runes[n-k:]))) > 4 {
				return true
			}
		}
	}
	if len(g.tail) > 8192 {
		g.tail = g.tail[len(g.tail)-8192:]
	}
	return false
}

func (g *assistGuard) observe(data []byte) {
	state := sha256.Sum256(data)
	if state != g.observation {
		g.observation = state
		g.history = nil
		g.stuck = false
		g.warn = false
	}
}

// Once identical swipe acknowledgements recur, look for page movement.
// The first observation establishes a baseline, not proof of progress.
func (g *assistGuard) checkSwipe(ctx context.Context, e *agentExecutor, call aiToolCall) {
	if !g.warn || call.Tool != "device_action" || !strings.EqualFold(call.Action, "swipe") || e.deviceCtx == nil || e.deviceCtx.ExecuteTool == nil {
		return
	}
	if _, ok := e.reg["capture_widgets"]; !ok {
		return
	}
	page := e.execute(ctx, aiToolCall{Tool: "capture_widgets"})
	if !page.OK {
		return
	}
	now := sha256.Sum256([]byte(page.TextForLLM + "\x00" + page.ImageBase64))
	if g.haveScreen && now != g.screen {
		g.history = nil
		g.warn = false
		g.stuck = false
	}
	g.screen = now
	g.haveScreen = true
}

func (g *assistGuard) limit() error {
	switch {
	case g.stuck:
		return fmt.Errorf("%w：工具序列重复五次且未观察到进展", errAssistPause)
	case g.failures >= 4:
		return fmt.Errorf("%w：连续四次工具调用失败", errAssistPause)
	case g.calls >= 120:
		return fmt.Errorf("%w：已达到 120 次工具调用上限", errAssistPause)
	}
	return nil
}
