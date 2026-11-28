package server

import (
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/xiaobaowan1988/zadig-fake/backend/internal/httpx"
)

// logBuf 保存运行中任务的日志，并把新行推给订阅者（SSE）。
type logBuf struct {
	mu    sync.Mutex
	lines []string
	done  bool
	subs  map[chan string]struct{}
}

func (b *logBuf) add(line string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lines = append(b.lines, line)
	for ch := range b.subs {
		select {
		case ch <- line:
		default: // 订阅者太慢就丢掉，不拖住执行
		}
	}
}

func (b *logBuf) snapshot() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.lines...)
}

type eventHub struct {
	mu   sync.Mutex
	bufs map[string]*logBuf
}

func newEventHub() *eventHub { return &eventHub{bufs: map[string]*logBuf{}} }

func hubKey(wf string, id int64, job string) string { return fmt.Sprintf("%s#%d#%s", wf, id, job) }

func (h *eventHub) open(wf string, id int64, job string) *logBuf {
	h.mu.Lock()
	defer h.mu.Unlock()
	b := &logBuf{subs: map[chan string]struct{}{}}
	h.bufs[hubKey(wf, id, job)] = b
	return b
}

func (h *eventHub) get(wf string, id int64, job string) *logBuf {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.bufs[hubKey(wf, id, job)]
}

// close 标记结束并从 hub 里移除（之后的读取走保存的日志）。
func (h *eventHub) close(wf string, id int64, job string) {
	h.mu.Lock()
	b := h.bufs[hubKey(wf, id, job)]
	delete(h.bufs, hubKey(wf, id, job))
	h.mu.Unlock()
	if b == nil {
		return
	}
	b.mu.Lock()
	b.done = true
	for ch := range b.subs {
		close(ch)
	}
	b.subs = map[chan string]struct{}{}
	b.mu.Unlock()
}

// streamBuf 先发已有的最后 tails 行，再持续推送，直到任务结束或客户端断开。
func streamBuf(c *httpx.Ctx, b *logBuf, tails int) error {
	ch := make(chan string, 512)
	b.mu.Lock()
	existing := append([]string(nil), b.lines...)
	if b.done {
		b.mu.Unlock()
		return streamLines(c, strings.NewReader(tailLines(strings.Join(existing, "\n"), tails)))
	}
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	defer func() { b.mu.Lock(); delete(b.subs, ch); b.mu.Unlock() }()

	h := c.W.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	c.W.WriteHeader(200)
	fl, _ := c.W.(http.Flusher)
	write := func(l string) {
		fmt.Fprintf(c.W, "event:message\ndata:%s\n\n", l)
		if fl != nil {
			fl.Flush()
		}
	}
	if tails > 0 && len(existing) > tails {
		existing = existing[len(existing)-tails:]
	}
	for _, l := range existing {
		write(l)
	}
	for {
		select {
		case l, ok := <-ch:
			if !ok {
				return nil
			}
			write(l)
		case <-c.R.Context().Done():
			return nil
		}
	}
}
