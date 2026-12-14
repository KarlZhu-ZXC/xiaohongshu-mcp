//go:build integration

package main

import (
	"context"
	"github.com/go-rod/rod"
	"github.com/stretchr/testify/require"
	"github.com/xpzouying/xiaohongshu-mcp/configs"
	"path/filepath"
	"testing"
	"time"
)

func TestReadBrowserLifecycle(t *testing.T) {
	t.Setenv("COOKIES_PATH", filepath.Join(t.TempDir(), "fresh.json"))
	configs.InitHeadless(true)
	r := newReader()
	r.idle = 2 * time.Second
	defer r.shutdown()
	var launches int
	r.launch = func() readBrowser { launches++; return newBrowser() }
	ids := map[string]bool{}
	var first *rod.Browser
	for i := range 2 {
		_, err := readPage(t.Context(), r, nil, 0, func(p *rod.Page) (*int, error) {
			if first == nil {
				first = p.Browser().Context(context.Background())
			}
			ids[string(p.TargetID)] = true
			return &i, p.Navigate("data:text/plain,local-read-test")
		})
		require.NoError(t, err)
	}
	require.NotNil(t, r.browser)
	require.Equal(t, 1, launches)
	require.Len(t, ids, 2)
	pages, err := first.Timeout(time.Second).Pages()
	require.NoError(t, err)
	for _, p := range pages {
		require.False(t, ids[string(p.TargetID)])
	}
	require.Eventually(t, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.browser == nil
	}, 6*time.Second, 100*time.Millisecond)
	require.Eventually(t, func() bool { _, e := first.Timeout(time.Second).Version(); return e != nil }, 3*time.Second, 100*time.Millisecond)
}
