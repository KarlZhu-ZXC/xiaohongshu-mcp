package main

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/xpzouying/xiaohongshu-mcp/cookies"
	"github.com/xpzouying/xiaohongshu-mcp/xiaohongshu"
)

const (
	readerIdle = 90 * time.Second
	searchTTL  = time.Minute
	detailTTL  = 3 * time.Minute
	maxEntries = 32
)

type readBrowser interface {
	NewReadPage(context.Context) (*rod.Page, error)
	Close()
}

type cachedRead struct {
	value    any
	deadline time.Time
}

type fileStamp struct {
	modified time.Time
	size     int64
}

func sessionStamp() fileStamp {
	info, err := os.Stat(cookies.GetCookiesFilePath())
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{info.ModTime(), info.Size()}
}

// 串行使用独立标签页。登录二维码的浏览器由原生登录流程单独管理。
type reader struct {
	mu      sync.Mutex
	browser readBrowser
	launch  func() readBrowser
	idle    time.Duration
	timer   *time.Timer
	stamp   fileStamp
	cache   map[any]cachedRead
	closed  bool
}

func newReader() *reader {
	return &reader{launch: func() readBrowser { return newBrowser() }, idle: readerIdle, cache: make(map[any]cachedRead)}
}

func (r *reader) release() {
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	if r.browser != nil {
		b := r.browser
		r.browser = nil
		b.Close()
	}
}

func (r *reader) reset() {
	clear(r.cache)
	r.release()
}

func (r *reader) shutdown() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	r.reset()
}

func (r *reader) expire() {
	if r.timer != nil {
		r.timer.Stop()
	}
	delay := r.idle
	if r.browser == nil {
		delay = detailTTL
		for _, v := range r.cache {
			delay = min(delay, time.Until(v.deadline))
		}
		if len(r.cache) == 0 {
			r.timer = nil
			return
		}
	}
	// 定时器回调可能已被调度，过期的回调不能释放新会话。
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.timer != timer {
			return
		}
		r.release()
		r.prune()
		r.expire()
	})
	r.timer = timer
}

func (r *reader) prune() {
	now := time.Now()
	for k, v := range r.cache {
		if !now.Before(v.deadline) {
			delete(r.cache, k)
		}
	}
}

func (r *reader) remember(key, value any, ttl time.Duration) {
	if len(r.cache) >= maxEntries {
		var oldest any
		var first time.Time
		for k, v := range r.cache {
			if oldest == nil || v.deadline.Before(first) {
				oldest, first = k, v.deadline
			}
		}
		delete(r.cache, oldest)
	}
	r.cache[key] = cachedRead{value, time.Now().Add(ttl)}
}

type searchKey struct{ Keyword, Filters string }
type detailKey struct {
	ID, Token string
	All       bool
	Options   xiaohongshu.CommentLoadConfig
}

func readPage[T any](ctx context.Context, r *reader, key any, ttl time.Duration, run func(*rod.Page) (*T, error)) (out *T, err error) {
	ctx, cancel := context.WithTimeout(ctx, 95*time.Second)
	defer cancel()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, errors.New("reader closed")
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if stamp := sessionStamp(); stamp != r.stamp {
		r.reset()
		r.stamp = stamp
	}
	r.prune()
	if hit, ok := r.cache[key]; ok && key != nil {
		return hit.value.(*T), nil
	}
	defer func() {
		if cause := recover(); cause != nil {
			r.reset()
			panic(cause)
		}
		if err != nil {
			r.reset()
			return
		}
		r.expire()
	}()
	// 仅在创建空白标签页失败时重启一次，绝不自动重放站内请求。
	var page *rod.Page
	for attempt := 0; attempt < 2; attempt++ {
		if r.browser == nil {
			r.browser = r.launch()
		}
		page, err = r.browser.NewReadPage(ctx)
		if err == nil {
			break
		}
		r.release()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if err != nil {
		return nil, err
	}
	out, err = run(page)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if page != nil {
		// 标签页销毁时 Rod 会取消自身的上下文，关闭操作另设截止时间。
		closing := page.Context(context.Background()).Timeout(2 * time.Second)
		if e := closing.Close(); e != nil || closing.GetContext().Err() != nil {
			r.release()
		}
		closing.CancelTimeout()
	}
	if status, ok := any(out).(*LoginStatusResponse); ok && !status.IsLoggedIn {
		r.reset()
	} else if key != nil && out != nil && ttl > 0 {
		r.remember(key, out, ttl)
	}
	return out, nil
}
