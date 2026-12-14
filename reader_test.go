package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-rod/rod"
	"github.com/stretchr/testify/require"
)

type fakeReaderBrowser struct {
	starts, pages, closed int
	broken                bool
}

func (f *fakeReaderBrowser) NewReadPage(ctx context.Context) (*rod.Page, error) {
	if f.broken {
		f.broken = false
		return nil, errors.New("lost browser")
	}
	f.pages++
	return nil, nil
}
func (f *fakeReaderBrowser) Close() { f.closed++ }
func setupReader(t *testing.T) (*reader, *fakeReaderBrowser) {
	t.Helper()
	t.Setenv("COOKIES_PATH", filepath.Join(t.TempDir(), "session"))
	f := &fakeReaderBrowser{}
	r := newReader()
	r.launch = func() readBrowser { f.starts++; return f }
	return r, f
}
func fetchTest(_ *rod.Page) (*FeedsListResponse, error) { return &FeedsListResponse{Count: 1}, nil }
func TestReaderCache(t *testing.T) {
	r, f := setupReader(t)
	synctest.Test(t, func(t *testing.T) {
		defer r.shutdown()
		read := func(key any, ttl time.Duration) {
			_, e := readPage(t.Context(), r, key, ttl, fetchTest)
			require.NoError(t, e)
		}
		a := searchKey{"过早", "最新"}
		read(a, searchTTL)
		read(a, searchTTL)
		require.Equal(t, 1, f.pages)
		read(searchKey{"过早", "综合"}, searchTTL)
		require.Equal(t, 2, f.pages)
		time.Sleep(searchTTL)
		read(a, searchTTL)
		require.Equal(t, 3, f.pages)
		require.Equal(t, 1, f.starts)
		d := detailKey{ID: "a"}
		read(d, detailTTL)
		time.Sleep(readerIdle + time.Second)
		synctest.Wait()
		require.Equal(t, 1, f.closed)
		read(d, detailTTL)
		require.Equal(t, 1, f.starts)
		time.Sleep(detailTTL)
		synctest.Wait()
		require.Empty(t, r.cache)
		read(d, detailTTL)
		require.Equal(t, 2, f.starts)
	})
}
func TestReaderSession(t *testing.T) {
	r, f := setupReader(t)
	defer r.shutdown()
	ctx := t.Context()
	key := searchKey{"早餐", ""}
	_, err := readPage(ctx, r, key, searchTTL, fetchTest)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(os.Getenv("COOKIES_PATH"), []byte("test"), 0600))
	_, err = readPage(ctx, r, key, searchTTL, fetchTest)
	require.NoError(t, err)
	require.Equal(t, 2, f.starts)
	f.broken = true
	_, err = readPage(ctx, r, nil, 0, func(*rod.Page) (*LoginStatusResponse, error) { return &LoginStatusResponse{}, nil })
	require.NoError(t, err)
	require.Equal(t, 3, f.starts)
	require.Equal(t, 3, f.closed)
	require.Empty(t, r.cache)
	_, err = readPage(ctx, r, key, searchTTL, func(*rod.Page) (*FeedsListResponse, error) { return nil, errors.New("page not available") })
	require.Error(t, err)
	require.Empty(t, r.cache)
	require.Nil(t, r.browser)
	r.shutdown()
	_, err = readPage(ctx, r, key, searchTTL, fetchTest)
	require.Error(t, err)
}
func TestReaderConcurrent(t *testing.T) {
	r, f := setupReader(t)
	defer r.shutdown()
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			_, e := readPage(t.Context(), r, searchKey{"晚餐", ""}, searchTTL, fetchTest)
			if e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	require.Equal(t, 1, f.pages)
	for i := range 55 {
		_, err := readPage(t.Context(), r, i, searchTTL, fetchTest)
		require.NoError(t, err)
	}
	require.Len(t, r.cache, maxEntries)
}
